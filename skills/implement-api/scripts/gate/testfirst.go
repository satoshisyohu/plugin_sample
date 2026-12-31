package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// redChecks（G2）は、実装の前にテストがそろい、未実装のために失敗することを検証する。
// 合格したときのテストを state に記録し、実装の段階で書き換えられていないかをG3で確かめる。
//
// noBehaviorChange は、リファクタリングのように失敗するテストを先に書けない変更で使う。
// この場合は、すべてのテストが最初から成功していることを求める。
func redChecks(root, logDir string, config *Config, state *State, noBehaviorChange bool) []Check {
	compile := runCommand(root, logDir, "compile", config.Commands.Compile)
	if !compile.Passed {
		return []Check{compile}
	}

	changed, err := changedTestFiles(root, config, state.BaseCommit)
	if err != nil {
		return []Check{compile, newCheck("変更したテスト", err)}
	}
	// 既存の動作を変えないことを確かめる場合は、全テストが要る。
	var filter string
	if !noBehaviorChange {
		filter = testFilter(root, changed)
	}
	unitCommand, unitOnly := narrowed(config.Commands.UnitTest, config.Commands.UnitTestOnly, filter)
	integrationCommand, integrationOnly := narrowed(config.Commands.IntegrationTest, config.Commands.IntegrationTestOnly, filter)

	// テストが失敗するとコマンドも失敗するため、終了コードではなく結果のファイルで判定する。
	unit, err := config.language().runTests(root, logDir, "red", unitCommand, config.TestResults)
	if err != nil && !(unitOnly && unit.noneMatched()) {
		return []Check{compile, {Name: "テスト結果", Detail: err.Error() + "\n" + unit.command.Detail, Log: unit.command.Log}}
	}
	integration, results, log := unit, unit.results, unit.command.Log
	if config.separateIntegration() {
		// UTが未実装のために失敗していても、結合テストは実行する。
		integration, err = config.language().runTests(root, logDir, "red-integration", integrationCommand, config.IntegrationTestResults)
		// 結合テストがまだ1件もないリポジトリでは、コマンドが成功しても結果は出力されない。
		if err != nil && !(errors.Is(err, errNoResults) && integration.command.Passed) && !(integrationOnly && integration.noneMatched()) {
			return []Check{compile, {Name: "テスト結果", Detail: err.Error() + "\n" + integration.command.Detail, Log: integration.command.Log}}
		}
		results = append(results, integration.results...)
		log += ", " + integration.command.Log
	}

	var alreadyPassing []string
	if !noBehaviorChange && !state.RedConfirmed {
		alreadyPassing = newPassingTests(root, state.BaseCommit, results, changed, config.language())
	}

	checks := []Check{compile, checkIntegrationTests(filepath.Dir(logDir), state.TaskID, integration.results)}
	for _, c := range judgeRed(results, changed, alreadyPassing, state.RedConfirmed, noBehaviorChange, config.language()) {
		c.Log = log
		checks = append(checks, c)
	}
	if unitOnly || integrationOnly {
		checks = append(checks, Check{Name: "実行したテスト", Passed: true, Detail: fmt.Sprintf("追加または変更したテストに絞って実行 %d件。既存のテストは、G3で確かめます", len(results))})
	}
	if !allPassed(checks) {
		return checks
	}

	size, err := measureWorkingTree(root, state.BaseCommit, config)
	if err != nil {
		return append(checks, newCheck("ここまでの行数", err))
	}
	checks = append(checks, Check{Name: "ここまでの行数", Passed: true, Detail: size.String(), Lines: size.record()})

	snapshot, err := snapshotTests(root, config)
	if err != nil {
		return append(checks, newCheck("テストの固定", err))
	}
	fixed := Check{Name: "テストの固定", Passed: true}
	if state.TestSnapshot != nil {
		fixed.Detail = "前回の固定からの変更: " + orNone(diffSnapshot(state.TestSnapshot, snapshot))
	}
	state.TestSnapshot = snapshot
	if !noBehaviorChange {
		state.RedConfirmed = true
	}
	return append(checks, fixed)
}

// testsPlaceholder は、範囲を絞って実行するコマンドの中で、テストの指定に置き換える部分。
const testsPlaceholder = "{tests}"

var packageName = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z0-9_.]+)`)

// testFilter は、変更したファイルのテストだけを実行する、Gradleの指定を返す。なければ空にする。
func testFilter(root string, changed []string) string {
	var filters []string
	for _, f := range changed {
		ext := filepath.Ext(f)
		class := strings.TrimSuffix(filepath.Base(f), ext)
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil || !slices.Contains([]string{".java", ".groovy", ".kt"}, ext) || !javaIdentifier.MatchString(class) {
			continue // 削除したファイルや、設定のファイル
		}
		if m := packageName.FindSubmatch(data); m != nil {
			class = string(m[1]) + "." + class
		}
		filters = append(filters, "--tests '"+class+"'")
	}
	return strings.Join(filters, " ")
}

var javaIdentifier = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*$`)

// narrowed は、絞って実行できる場合はそのコマンドを、できない場合は全テストのコマンドを返す。
func narrowed(all, only, filter string) (command string, ok bool) {
	if only == "" || filter == "" {
		return all, false
	}
	return strings.ReplaceAll(only, testsPlaceholder, filter), true
}

// noneMatched は、指定したテストがこのコマンドの対象になかったかどうかを返す。
// UTだけ、またはITだけを変えた場合は、もう一方のコマンドがこの理由で失敗する。
func (r testRun) noneMatched() bool {
	output, err := os.ReadFile(r.command.Log)
	return err == nil && len(r.results) == 0 && strings.Contains(string(output), "No tests found for given includes")
}

func judgeRed(results []testCase, changed, alreadyPassing []string, redConfirmed, noBehaviorChange bool, lang *language) []Check {
	var unexpected, brokenSetup []string
	red := 0
	for _, r := range results {
		if !r.failed() {
			continue
		}
		switch {
		case noBehaviorChange || !r.definedIn(changed):
			unexpected = append(unexpected, r.String())
		case r.setupFailed(lang.setupErrors):
			brokenSetup = append(brokenSetup, r.String())
		default:
			red++
		}
	}

	existing := newCheck("既存のテスト", listError("変更していないテストが失敗しています", unexpected))
	if noBehaviorChange {
		existing = newCheck("動作を変えない変更", listError("すべてのテストが成功している必要があります", unexpected))
	}
	checks := []Check{
		existing,
		newCheck("テストの準備", listError("未実装とは別の原因で失敗しています（"+lang.setupHint+"）", brokenSetup)),
	}
	if noBehaviorChange || redConfirmed {
		return checks
	}
	check := Check{Name: "新しいテストの失敗", Passed: red > 0, Detail: fmt.Sprintf("未実装のため失敗しているテスト %d件", red)}
	if red == 0 {
		check.Detail = "追加または変更したテストが1件も失敗していません。未実装の動作を確かめるテストが必要です"
	}
	if len(alreadyPassing) > 0 {
		// 入力の検証のように、骨組みだけで成功する正当なテストもあるため、不合格にはしない。
		check.Detail += fmt.Sprintf("\n実装前から成功している新しいテスト %d件%s", len(alreadyPassing), orNone(alreadyPassing))
	}
	return append(checks, check)
}

// newPassingTests は、追加されたテストのうち、実装の前から成功しているものを返す。
// 起点のファイルに同じ名前があれば、既存のテストとみなす。名前を持たないパラメーター化テストは、既存のファイルでは区別できないため除く。
func newPassingTests(root, baseCommit string, results []testCase, changed []string, lang *language) []string {
	type versions struct{ old, now string }
	files := map[string]versions{}
	var passing []string
	for _, r := range results {
		file := r.sourceFile(changed)
		if file == "" || r.failed() || r.Skipped != nil {
			continue
		}
		v, ok := files[file]
		if !ok {
			v.old, _ = git(root, "show", baseCommit+":./"+file) // 新しいファイルは起点にないため、空になる
			now, _ := os.ReadFile(filepath.Join(root, file))
			v.now = string(now)
			files[file] = v
		}
		if v.old != "" && lang.existedIn(r, v.old, v.now) {
			continue
		}
		passing = append(passing, r.String())
	}
	sort.Strings(passing)
	return passing
}

func jvmExistedIn(c testCase, old, _ string) bool {
	name := c.Name
	if i := strings.IndexAny(name, "(["); i >= 0 {
		name = strings.TrimSpace(name[:i])
	}
	return strings.Contains(old, name)
}

// checkSnapshot（G3）は、G2の後にテストが書き換えられていないことを確かめる。
func checkSnapshot(root string, config *Config, before map[string]string) error {
	if before == nil {
		return errors.New("G2で固定したテストの記録がありません")
	}
	now, err := snapshotTests(root, config)
	if err != nil {
		return err
	}
	return listError("G2の後にテストが変更されています。テストを直す場合は、テストの担当に戻してG2からやり直してください", diffSnapshot(before, now))
}

// snapshotTests は、テストの置き場所にあるすべてのファイルのハッシュを返す。設定や期待値のファイルも含める。
func snapshotTests(root string, config *Config) (map[string]string, error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, err
	}
	var tests []string
	for _, f := range files {
		if config.isTestFile(f) {
			tests = append(tests, f)
		}
	}
	return hashFiles(root, tests)
}

func hashFiles(root string, files []string) (map[string]string, error) {
	snapshot := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		snapshot[f] = hex.EncodeToString(sum[:])
	}
	return snapshot, nil
}

func diffSnapshot(before, now map[string]string) []string {
	var diff []string
	for f, sum := range now {
		if old, ok := before[f]; !ok {
			diff = append(diff, f+"（追加）")
		} else if old != sum {
			diff = append(diff, f+"（変更）")
		}
	}
	for f := range before {
		if _, ok := now[f]; !ok {
			diff = append(diff, f+"（削除）")
		}
	}
	sort.Strings(diff)
	return diff
}

// changedTestFiles は、起点のコミットから追加または変更されたテストのファイルを返す。
func changedTestFiles(root string, config *Config, baseCommit string) ([]string, error) {
	if baseCommit == "" {
		return nil, errors.New("起点のコミットが記録されていません")
	}
	tracked, err := git(root, "diff", "--name-only", "-z", "--relative", "--no-renames", "--no-ext-diff", baseCommit, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := git(root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range append(splitNUL(tracked), splitNUL(untracked)...) {
		if config.isTestFile(f) {
			files = append(files, f)
		}
	}
	return files, nil
}

// testCase は、JUnit形式のXMLに記録されたテスト1件の結果。
type testCase struct {
	Name     string        `xml:"name,attr"`
	Class    string        `xml:"classname,attr"`
	Failures []testFailure `xml:"failure"`
	Errors   []testFailure `xml:"error"`
	Skipped  *struct{}     `xml:"skipped"`
	File     string        `xml:"-"` // 結果からファイルが分かる言語だけが入れる
}

type testFailure struct {
	Type    string `xml:"type,attr"`
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

type testSuite struct {
	XMLName xml.Name   `xml:"testsuite"`
	Cases   []testCase `xml:"testcase"`
}

func (c testCase) String() string { return c.Class + " > " + c.Name }

func (c testCase) failed() bool { return len(c.Failures)+len(c.Errors) > 0 }

// setupErrors は、テストの側に原因がある失敗の目印。
// Groovyは、存在しないメソッドの呼び出しをコンパイルで検出しないため、実行時の例外で見分ける。
var setupErrors = []string{
	"Failed to load ApplicationContext",
	"ApplicationContext failure threshold",
	"groovy.lang.MissingMethodException",
	"groovy.lang.MissingPropertyException",
}

func (c testCase) setupFailed(marks []string) bool {
	for _, f := range append(append([]testFailure{}, c.Failures...), c.Errors...) {
		for _, mark := range marks {
			if strings.Contains(f.Message+f.Text, mark) {
				return true
			}
		}
	}
	return false
}

func (c testCase) definedIn(files []string) bool { return c.sourceFile(files) != "" }

// sourceFile は、files のうち、テストのクラスを定義しているファイルを返す。なければ空を返す。
func (c testCase) sourceFile(files []string) string {
	if c.File != "" {
		if slices.Contains(files, c.File) {
			return c.File
		}
		return ""
	}
	class, _, _ := strings.Cut(c.Class, "$") // @Nested のクラスは、外側のクラスのファイルにある
	path := "/" + strings.ReplaceAll(class, ".", "/")
	for _, f := range files {
		for _, ext := range jvm.extensions {
			if strings.HasSuffix("/"+f, path+ext) {
				return f
			}
		}
	}
	return ""
}

// testRun は、テストのコマンドを1回実行した結果。
type testRun struct {
	command Check
	results []testCase
}

var errNoResults = errors.New("テストの結果がありません")

// runTests は、前回の結果を消してからテストを実行し、結果のファイルを読む。
// テストの失敗は command に、結果を読めない場合は error に入る。
func runTests(root, logDir, name, command, resultsDir string) (testRun, error) {
	dir := filepath.Join(root, resultsDir)
	if err := removeOldResults(dir); err != nil {
		return testRun{command: newCheck(name, err)}, err
	}
	run := testRun{command: runCommand(root, logDir, name, command)}
	var err error
	run.results, err = readResults(dir)
	return run, err
}

func readResults(dir string) ([]testCase, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil {
		return nil, err
	}
	var cases []testCase
	for _, p := range paths {
		suite, err := readSuite(p)
		if err != nil {
			return nil, err
		}
		cases = append(cases, suite.Cases...)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("%w: %s", errNoResults, dir)
	}
	return cases, nil
}

func readSuite(path string) (*testSuite, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s testSuite
	if err := xml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("JUnit形式のXMLではありません: %s: %w", path, err)
	}
	return &s, nil
}

// removeOldResults は、前回の結果で判定するのを防ぐ。無関係なファイルは消さない。
func removeOldResults(dir string) error {
	paths, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil {
		return err
	}
	for _, p := range paths {
		if _, err := readSuite(p); err != nil {
			return err
		}
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return nil
}

func listError(message string, items []string) error {
	if len(items) == 0 {
		return nil
	}
	return errors.New(message + ":\n- " + strings.Join(items, "\n- "))
}

func sorted(items []string) []string {
	sort.Strings(items)
	return items
}

func orNone(items []string) string {
	if len(items) == 0 {
		return "なし"
	}
	return "\n- " + strings.Join(items, "\n- ")
}
