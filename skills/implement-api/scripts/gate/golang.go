package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func newGolang() *language {
	return &language{
		configPath: ".claude/go-dev.json",
		extensions: []string{".go"},
		// files.md と external-calls.md は、言語によらない共通の文書。
		ruleFiles:         []string{"../../../implement-go-api/references/*.md", referencesDir + "/external-calls.md", referencesDir + "/files.md"},
		disabled:          regexp.MustCompile(`\b(?:t|b|tb|f|T\(\))\.Skip(?:f|Now)?\(`), // json.Decoder の Skip などと間違えない
		setupErrors:       []string{"\npanic: ", packageFailure},
		setupHint:         "panic、TestMain、テストの準備。panicは、同じパッケージの残りのテストも止めます",
		isTestFile:        isGoTestFile,
		validate:          validateGo,
		checkArchitecture: checkGoArchitecture,
		runTests:          runGoTests,
		cause:             goCause,
		coverage:          readStatementCoverage,
		unit:              "文",
		missedLines:       goMissedLines,
		existedIn:         goExistedIn,
		nameInDesign:      path.Base, // Goのファイル名は短く、拡張子がないと別の語と区別できない
	}
}

// isGoTestFile は、*_test.go と testdata のほか、testSources に書かれたテスト用の部品のフォルダを、テストとして扱う。
func isGoTestFile(file string, dirs []string) bool {
	return strings.HasSuffix(file, "_test.go") || strings.Contains("/"+file, "/testdata/") ||
		len(dirs) > 0 && inTestSources(file, dirs)
}

func validateGo(c *Config) error {
	var unused []string
	for _, item := range []struct{ name, value string }{
		{"testResults", c.TestResults},
		{"integrationTestResults", c.IntegrationTestResults},
		{"commands.integrationTest", c.Commands.IntegrationTest},
		{"commands.unitTestOnly", c.Commands.UnitTestOnly},
		{"commands.integrationTestOnly", c.Commands.IntegrationTestOnly},
		{"smallChangeApproval", c.SmallChangeApproval},
	} {
		if item.value != "" {
			unused = append(unused, item.name)
		}
	}
	return listError("Goでは使わない項目です（結合テストも commands.unitTest で実行します）", unused)
}

// checkGoArchitecture は、層の依存を検証する設定かテストが、作業中に変えられないようになっているかを確かめる。
// 検証の道具（golangci-lintのdepguard、importを調べるテストなど）は、リポジトリに任せる。
func checkGoArchitecture(_ string, c *Config) error {
	if c != nil && len(c.ProtectedFiles) == 0 {
		return errors.New("層の依存を検証する設定かテストのファイルを、protectedFiles に書いてください")
	}
	return nil
}

// packageFailure は、テストの関数ではなく、パッケージの全体が失敗したときの名前。
const packageFailure = "（パッケージの全体）"

// testEvent は、go test -json の1行。
type testEvent struct {
	Action, Package, ImportPath, Test, Output string
}

// runGoTests は、テストの結果を、コマンドの出力（go test -json）から読む。
// JSONのままでは読みにくいため、ログには元の形の出力を残す。
func runGoTests(root, logDir, name, command, _ string) (testRun, error) {
	module, err := modulePath(root)
	if err != nil {
		return testRun{command: newCheck(name, err)}, err
	}
	run := testRun{command: runCommand(root, logDir, name, command)}
	raw, err := os.ReadFile(run.command.Log)
	if err != nil {
		return run, err
	}
	var plain strings.Builder
	run.results, err = readGoResults(root, module, raw, &plain)
	if writeErr := os.WriteFile(run.command.Log, []byte(plain.String()), 0o644); writeErr != nil {
		return run, writeErr
	}
	if !run.command.Passed {
		run.command.Detail = command + "\n" + tail(plain.String(), 40)
	}
	return run, err
}

func head(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "（続きはログにあります）")
	}
	return strings.Join(lines, "\n")
}

func readGoResults(root, module string, raw []byte, plain *strings.Builder) ([]testCase, error) {
	type key struct{ pkg, test string }
	action, output := map[key]string{}, map[key]*strings.Builder{}
	var order []key
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(nil, len(raw)+1)
	for scanner.Scan() {
		var e testEvent
		if json.Unmarshal(scanner.Bytes(), &e) != nil || e.Action == "" {
			fmt.Fprintln(plain, scanner.Text()) // ビルドの失敗など、JSONではない出力
			continue
		}
		plain.WriteString(e.Output)
		k := key{e.Package, e.Test}
		if e.Package == "" {
			continue
		}
		if output[k] == nil {
			output[k] = &strings.Builder{}
			order = append(order, k)
		}
		output[k].WriteString(e.Output)
		if e.Action == "pass" || e.Action == "fail" || e.Action == "skip" {
			action[k] = e.Action
		}
	}

	files := map[string]string{}
	failedIn := map[string]bool{}
	panics := map[key]string{} // サブテストのpanicは、親のテストの出力に記録される
	var cases []testCase
	for _, k := range order {
		// 途中で止まったテストには、結果の行がないことがある。
		failed := action[k] != "pass" && action[k] != "skip"
		explained := false // 失敗は、サブテストの側で数える
		hasSub := false
		for _, sub := range order {
			if k.test != "" && sub.pkg == k.pkg && strings.HasPrefix(sub.test, k.test+"/") {
				hasSub = true
				explained = explained || action[sub] != "pass" && action[sub] != "skip"
			}
		}
		if k.test == "" || hasSub && (!failed || explained) {
			if text := output[k].String(); k.test != "" && strings.Contains(text, "\npanic: ") {
				panics[k] = text
			}
			continue
		}
		c := testCase{Name: k.test, Class: k.pkg, File: goTestFile(root, module, k.pkg, k.test, files)}
		if failed {
			failedIn[k.pkg] = true
			c.Failures = []testFailure{{Text: output[k].String()}}
		} else if action[k] == "skip" {
			c.Skipped = &struct{}{}
		}
		cases = append(cases, c)
	}
	for k, text := range panics {
		for i := len(cases) - 1; i >= 0; i-- { // panicの後は実行されないため、最後に失敗したサブテストが原因になる
			if c := &cases[i]; c.Class == k.pkg && strings.HasPrefix(c.Name, k.test+"/") && c.failed() {
				c.Failures[0].Text += text
				break
			}
		}
	}
	for _, k := range order {
		if k.test == "" && action[k] == "fail" && !failedIn[k.pkg] {
			cases = append(cases, testCase{Name: packageFailure, Class: k.pkg, File: goTestFile(root, module, k.pkg, "", files),
				Failures: []testFailure{{Message: packageFailure, Text: output[k].String()}}})
		}
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("%w。commands.unitTest の go test に -json を付けてください", errNoResults)
	}
	return cases, nil
}

// goTestFile は、テストの関数が書かれたファイルを返す。test が空なら、パッケージのテストのファイルを1つ返す。
func goTestFile(root, module, pkg, test string, cache map[string]string) string {
	top, _, _ := strings.Cut(test, "/")
	id := pkg + " " + top
	if file, ok := cache[id]; ok {
		return file
	}
	dir := strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")
	names, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(dir), "*_test.go"))
	file := ""
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err == nil && (top == "" || bytes.Contains(data, []byte("func "+top+"("))) {
			file = path.Join(dir, filepath.Base(name))
			break
		}
	}
	cache[id] = file
	return file
}

// goExistedIn は、サブテストの名前の空白が「_」に置き換わることと、重複した名前に番号が付くことを考慮する。
// 変数から組み立てた名前は、今のファイルにもそのままの形ではないため、既存のテストとみなす。
func goExistedIn(c testCase, old, now string) bool {
	top, sub, _ := strings.Cut(c.Name, "/")
	if i := strings.LastIndex(sub, "/"); i >= 0 {
		sub = sub[i+1:]
	}
	sub = regexp.MustCompile(`#\d+$`).ReplaceAllString(sub, "")
	written := func(text string) bool { return strings.Contains(strings.ReplaceAll(text, " ", "_"), sub) }
	return strings.Contains(old, "func "+top+"(") && (written(old) || !written(now))
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)

func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	m := moduleLine.FindSubmatch(data)
	if m == nil {
		return "", errors.New("go.mod に module の行がありません")
	}
	return string(m[1]), nil
}

// coverBlock は、go test -coverprofile の1行が表す範囲。
type coverBlock struct {
	file             string
	start, end, stmt int
	covered          bool
}

var coverLine = regexp.MustCompile(`^(.+):(\d+)\.\d+,(\d+)\.\d+ (\d+) (\d+)$`)

// readCoverProfile は、範囲ごとの結果を返す。-coverpkg を付けると同じ範囲が何度も出るため、1つにまとめる。
func readCoverProfile(reportPath string) ([]*coverBlock, error) {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if !strings.HasPrefix(lines[0], "mode: ") {
		return nil, fmt.Errorf("go test -coverprofile の結果ではありません: %s", reportPath)
	}
	seen := map[string]*coverBlock{}
	var blocks []*coverBlock
	for _, line := range lines[1:] {
		m := coverLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("カバレッジの行を読めません: %q", line)
		}
		id := line[:strings.LastIndex(line, " ")]
		b := seen[id]
		if b == nil {
			b = &coverBlock{file: m[1]}
			b.start, _ = strconv.Atoi(m[2])
			b.end, _ = strconv.Atoi(m[3])
			b.stmt, _ = strconv.Atoi(m[4])
			seen[id] = b
			blocks = append(blocks, b)
		}
		b.covered = b.covered || m[5] != "0"
	}
	return blocks, nil
}

func readStatementCoverage(reportPath string) (covered, total int, err error) {
	blocks, err := readCoverProfile(reportPath)
	for _, b := range blocks {
		total += b.stmt
		if b.covered {
			covered += b.stmt
		}
	}
	return covered, total, err
}

// goMissedLines は、範囲ごとの結果を行に直す。実行された範囲と重なる行（if の条件の行など）は含めない。
func goMissedLines(root, reportPath string, files []string) (map[string][]int, error) {
	module, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	blocks, err := readCoverProfile(reportPath)
	if err != nil {
		return nil, err
	}
	reached := map[string]bool{}
	at := func(file string, n int) string { return file + ":" + strconv.Itoa(n) }
	for _, b := range blocks {
		for n := b.start; b.covered && n <= b.end; n++ {
			reached[at(b.file, n)] = true
		}
	}
	missed := map[string][]int{}
	for _, b := range blocks {
		file := strings.TrimPrefix(b.file, module+"/")
		if !slices.Contains(files, file) {
			continue
		}
		lines := missed[file]
		if lines == nil {
			lines = []int{}
		}
		for n := b.start; !b.covered && n <= b.end; n++ {
			if !reached[at(b.file, n)] && !slices.Contains(lines, n) {
				lines = append(lines, n)
			}
		}
		missed[file] = lines
	}
	return missed, nil
}
