package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	resultsDir := filepath.Join(root, config.TestResults)
	if err := removeOldResults(resultsDir); err != nil {
		return []Check{compile, newCheck("テスト結果", err)}
	}

	// テストが失敗するとコマンドも失敗するため、終了コードではなく結果のファイルで判定する。
	run := runCommand(root, logDir, "red", config.Commands.UnitTest)
	results, err := readResults(resultsDir)
	if err != nil {
		return []Check{compile, {Name: "テスト結果", Detail: err.Error() + "\n" + run.Detail, Log: run.Log}}
	}
	changed, err := changedTestFiles(root, state.BaseCommit)
	if err != nil {
		return []Check{compile, newCheck("変更したテスト", err)}
	}

	checks := []Check{compile, checkIntegrationTests(filepath.Dir(logDir), state.TaskID, results)}
	for _, c := range judgeRed(results, changed, state.RedConfirmed, noBehaviorChange) {
		c.Log = run.Log
		checks = append(checks, c)
	}
	for _, c := range checks {
		if !c.Passed {
			return checks
		}
	}

	snapshot, err := snapshotTests(root)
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

func judgeRed(results []testCase, changed []string, redConfirmed, noBehaviorChange bool) []Check {
	var unexpected, brokenSetup []string
	red := 0
	for _, r := range results {
		if !r.failed() {
			continue
		}
		switch {
		case noBehaviorChange || !r.definedIn(changed):
			unexpected = append(unexpected, r.String())
		case r.contextFailed():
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
		newCheck("テストの準備", listError("未実装ではなく、Springの起動に失敗しています", brokenSetup)),
	}
	if noBehaviorChange || redConfirmed {
		return checks
	}
	check := Check{Name: "新しいテストの失敗", Passed: red > 0, Detail: fmt.Sprintf("未実装のため失敗しているテスト %d件", red)}
	if red == 0 {
		check.Detail = "追加または変更したテストが1件も失敗していません。未実装の動作を確かめるテストが必要です"
	}
	return append(checks, check)
}

// checkSnapshot（G3）は、G2の後にテストが書き換えられていないことを確かめる。
func checkSnapshot(root string, before map[string]string) error {
	if before == nil {
		return errors.New("G2で固定したテストの記録がありません")
	}
	now, err := snapshotTests(root)
	if err != nil {
		return err
	}
	return listError("G2の後にテストが変更されています。テストを直す場合は、UT担当に戻してG2からやり直してください", diffSnapshot(before, now))
}

// snapshotTests は、src/test にあるすべてのファイルのハッシュを返す。設定や期待値のファイルも含める。
func snapshotTests(root string) (map[string]string, error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, err
	}
	snapshot := map[string]string{}
	for _, f := range files {
		if !inTestDir(f) {
			continue
		}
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
func changedTestFiles(root, baseCommit string) ([]string, error) {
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
		if inTestDir(f) {
			files = append(files, f)
		}
	}
	return files, nil
}

func inTestDir(path string) bool { return strings.Contains("/"+path, "/src/test/") }

// testCase は、JUnit形式のXMLに記録されたテスト1件の結果。
type testCase struct {
	Name     string        `xml:"name,attr"`
	Class    string        `xml:"classname,attr"`
	Failures []testFailure `xml:"failure"`
	Errors   []testFailure `xml:"error"`
	Skipped  *struct{}     `xml:"skipped"`
}

type testFailure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

type testSuite struct {
	XMLName xml.Name   `xml:"testsuite"`
	Cases   []testCase `xml:"testcase"`
}

func (c testCase) String() string { return c.Class + " > " + c.Name }

func (c testCase) failed() bool { return len(c.Failures)+len(c.Errors) > 0 }

func (c testCase) contextFailed() bool {
	for _, f := range append(append([]testFailure{}, c.Failures...), c.Errors...) {
		text := f.Message + f.Text
		if strings.Contains(text, "Failed to load ApplicationContext") || strings.Contains(text, "ApplicationContext failure threshold") {
			return true
		}
	}
	return false
}

// definedIn は、テストのクラスが files のいずれかで定義されているかを返す。
func (c testCase) definedIn(files []string) bool {
	class, _, _ := strings.Cut(c.Class, "$") // @Nested のクラスは、外側のクラスのファイルにある
	path := "/" + strings.ReplaceAll(class, ".", "/")
	for _, f := range files {
		if strings.HasSuffix("/"+f, path+".java") || strings.HasSuffix("/"+f, path+".kt") {
			return true
		}
	}
	return false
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
		return nil, fmt.Errorf("テストの結果がありません: %s", dir)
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

func orNone(items []string) string {
	if len(items) == 0 {
		return "なし"
	}
	return "\n- " + strings.Join(items, "\n- ")
}
