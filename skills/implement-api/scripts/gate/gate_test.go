package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const validConfig = `{
  "rules": {"design": ["docs/a.md"], "implement": ["docs/a.md"], "unitTest": ["docs/t.md"]},
  "commands": {
    "compile": "test ! -e broken-compile",
    "lint": "test ! -e broken-lint",
    "architecture": "test ! -e broken-arch",
    "unitTest": "sh fake-test.sh"
  },
  "testResults": "build/results",
  "coverage": {"line": 80, "report": "build/jacoco.xml"},
  "mergeRequest": {"target": "base", "generated": ["gen/**"]}
}`

// fakeTest は、用意した結果を出力し、失敗が含まれていればGradleと同じように失敗する。
const fakeTest = `mkdir -p build/results && cp results-fixture/*.xml build/results/
if grep -q "<failure" results-fixture/*.xml; then exit 1; fi
cp jacoco-fixture.xml build/jacoco.xml
`

func jacoco(missed, covered string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd">
<report name="x"><package name="p"><sourcefile name="A.java"/><counter type="LINE" missed="99" covered="0"/></package>
<counter type="INSTRUCTION" missed="50" covered="50"/>
<counter type="LINE" missed="` + missed + `" covered="` + covered + `"/></report>`
}

func newProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, configPath, validConfig)
	write(t, root, "docs/a.md", "rule")
	write(t, root, "docs/t.md", "rule")
	write(t, root, ".gitignore", ".work/\nbuild/\n")
	write(t, root, "jacoco-fixture.xml", jacoco("20", "80"))
	write(t, root, "fake-test.sh", fakeTest)
	write(t, root, ".work/T-1/design.md", validDesign)
	setITCases(t, root, "not_applicable: 画面のない変更のため")
	setResult(t, root, "OldTest", "")
	write(t, root, "src/test/java/ArchitectureTest.java", "import com.tngtech.archunit.core.domain.JavaClasses;")
	write(t, root, "src/test/java/OldTest.java", "@Disabled class OldTest {}")
	gitRun(t, root, "init", "-q")
	commit(t, root)
	gitRun(t, root, "branch", "base")
	return root
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setResult は、テストのクラスの結果を用意する。failure が空なら成功とする。
func setResult(t *testing.T, root, class, failure string) {
	t.Helper()
	body := ""
	if failure != "" {
		body = `<failure message="` + failure + `" type="x">trace</failure>`
	}
	write(t, root, "results-fixture/"+class+".xml",
		`<testsuite name="`+class+`"><testcase name="動く" classname="`+class+`">`+body+`</testcase></testsuite>`)
}

const validDesign = `# 機能

## 目的

取り消せるようにする

## 不具合の原因

なし

## API

| 項目 | 内容 |
|---|---|
| メソッドとパス | POST /a |
| リクエスト | なし |
| 正常時のレスポンス | 200 |
| 既存の呼び出し元への影響 | なし |

## 認可

対象外: 認証のないサンプルのため

## 処理の流れ

更新する

| 項目 | 内容 |
|---|---|
| トランザクションの範囲 | 更新の全体 |
| 外部サービスの呼び出しに失敗した場合 | なし |
| イベントが失われた場合 | なし |
| ファイルの扱い | なし |

## エラー

なし

## 変更するクラス

| クラス | 役割 |
|---|---|
| A | 入口 |

## 適用するルール

| ID | 適用 |
|---|---|
| CM-01、CM-14〜16 | SHA-256で比べる |

## テスト観点

分岐

## MRの分け方

| 見込みの行数 | 本体 | テスト | 合計 |
|---|---|---|---|
| このPR | 100 | 200 | 300 |

| IT-99 |

## 決定事項

なし
`

// start は、設計の承認まで進める。
func start(t *testing.T, root string) {
	t.Helper()
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g1", exitPass, "")
	expect(t, root, "approve", exitPass, "")
}

// setITCases は、結合テストのケース表を用意する。
func setITCases(t *testing.T, root, text string) {
	t.Helper()
	write(t, root, ".work/T-1/"+casesFile, text)
}

// addFailingTest は、未実装のために失敗する新しいテストを加える。
func addFailingTest(t *testing.T, root string) {
	t.Helper()
	write(t, root, "src/test/java/NewTest.java", "class NewTest {}")
	setResult(t, root, "NewTest", "not implemented")
}

// implemented は、テストを固定し、実装が済んだ状態まで進める。
func implemented(t *testing.T, root string) {
	t.Helper()
	addFailingTest(t, root)
	start(t, root)
	expect(t, root, "g2", exitPass, "RESULT: PASS")
	setResult(t, root, "NewTest", "")
}

// reviewed は、指摘のないレビューでG4に合格させる。
func reviewed(t *testing.T, root string) {
	t.Helper()
	setReview(t, root)
	expect(t, root, "g4", exitPass, "")
}

func remove(t *testing.T, root, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
}

func gitRun(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commit(t *testing.T, root string) {
	t.Helper()
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "test: c")
}

// expect はゲートを実行し、終了コードと出力に含まれる文字列を確かめる。
func expect(t *testing.T, root, command string, code int, contains string) {
	t.Helper()
	var out bytes.Buffer
	if got := run([]string{"-project", root, command, "T-1"}, &out); got != code {
		t.Fatalf("%s: 終了コード %d、期待値 %d\n%s", command, got, code, out.String())
	}
	if !strings.Contains(out.String(), contains) {
		t.Fatalf("%s: 出力に %q がありません\n%s", command, contains, out.String())
	}
}

func TestAllGatesPass(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	expect(t, root, "g3", exitPass, "80/100行")
	reviewed(t, root)
	commit(t, root)
	expect(t, root, "g5", exitPass, "RESULT: PASS")
}

func TestPreflightReportsMissing(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(t *testing.T, root string)
		want    string
	}{
		"設定ファイルなし": {func(t *testing.T, r string) { remove(t, r, configPath) }, "設定ファイルを開けません"},
		"項目名の誤り":   {func(t *testing.T, r string) { write(t, r, configPath, `{"rule": {}}`) }, "unknown field"},
		"設定が空":     {func(t *testing.T, r string) { write(t, r, configPath, `{}`) }, "commands.compile が空です"},
		"プロジェクト外": {func(t *testing.T, r string) {
			write(t, r, configPath, strings.Replace(validConfig, "docs/t.md", "../t.md", 1))
		}, "相対パス"},
		"マージ先で作業":    {func(t *testing.T, r string) { gitRun(t, r, "switch", "-q", "base") }, "作業用のブランチに切り替えてください"},
		"マージ先なし":     {func(t *testing.T, r string) { gitRun(t, r, "branch", "-D", "base") }, "mergeRequest.target が見つかりません"},
		"ルールなし":      {func(t *testing.T, r string) { remove(t, r, "docs/a.md") }, "ルールを読めません"},
		"ルールが空":      {func(t *testing.T, r string) { write(t, r, "docs/a.md", " \n") }, "ルールが空です"},
		"ArchUnitなし": {func(t *testing.T, r string) { remove(t, r, "src/test/java/ArchitectureTest.java") }, "ArchUnitを使ったテスト"},
		"設定が除外対象": {func(t *testing.T, r string) {
			write(t, r, ".gitignore", ".work/\n.claude/*\n")
			gitRun(t, r, "rm", "-q", "--cached", configPath)
		}, "gitの除外対象です"},
		"除外設定なし": {func(t *testing.T, r string) { remove(t, r, ".gitignore") }, ".gitignore に .work/"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			tc.breakIt(t, root)
			expect(t, root, "g0", exitFail, tc.want)
		})
	}
}

func TestPreflightOutsideGit(t *testing.T) {
	root := newProject(t)
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	expect(t, root, "g0", exitFail, "[NG] g0: 起点のコミット")
}

func TestOrderIsEnforced(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g2", exitError, "先に g0")
	addFailingTest(t, root)
	start(t, root)
	expect(t, root, "g3", exitError, "g2 に合格していない")
	expect(t, root, "g2", exitPass, "")
	start(t, root)
	expect(t, root, "g3", exitError, "g2 に合格していない")
}

func TestGreenFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(t *testing.T, root string)
		want    string
	}{
		"コンパイル":    {func(t *testing.T, r string) { write(t, r, "broken-compile", "") }, "[NG] g3: compile"},
		"静的解析":     {func(t *testing.T, r string) { write(t, r, "broken-lint", "") }, "[NG] g3: lint"},
		"アーキテクチャ":  {func(t *testing.T, r string) { write(t, r, "broken-arch", "") }, "[NG] g3: architecture"},
		"テスト失敗":    {func(t *testing.T, r string) { setResult(t, r, "NewTest", "expected 1") }, "[NG] g3: unitTest"},
		"カバレッジ不足":  {func(t *testing.T, r string) { write(t, r, "jacoco-fixture.xml", jacoco("201", "799")) }, "79.90%"},
		"対象行なし":    {func(t *testing.T, r string) { write(t, r, "jacoco-fixture.xml", jacoco("0", "0")) }, "計測対象の行がありません"},
		"テストの変更":   {func(t *testing.T, r string) { write(t, r, "src/test/java/NewTest.java", "class X {}") }, "NewTest.java（変更）"},
		"テストの削除":   {func(t *testing.T, r string) { remove(t, r, "src/test/java/NewTest.java") }, "NewTest.java（削除）"},
		"テストの追加":   {func(t *testing.T, r string) { write(t, r, "src/test/java/Z.java", "class Z {}") }, "Z.java（追加）"},
		"テスト設定の変更": {func(t *testing.T, r string) { write(t, r, "src/test/resources/a.yml", "a: 1") }, "a.yml（追加）"},
		"未追跡で無効化":  {func(t *testing.T, r string) { write(t, r, "src/test/java/Z.java", "@DisabledIf(\"x\") class Z {}") }, "Z.java: テストの無効化"},
		"完全修飾名で無効化": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/Z.java", "@org.junit.jupiter.api.Disabled class Z {}")
		}, "0件→1件"},
		"コミット済みで無効化": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/OldTest.java", "@Disabled @Disabled")
			commit(t, r)
		}, "1件→2件"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			implemented(t, root)
			tc.breakIt(t, root)
			expect(t, root, "g3", exitFail, tc.want)
		})
	}
}

func TestStaleReportIsNotUsed(t *testing.T) {
	root := newProject(t)
	write(t, root, "fake-test.sh", strings.Replace(fakeTest, "cp jacoco-fixture.xml build/jacoco.xml", "", 1))
	implemented(t, root)
	write(t, root, "build/jacoco.xml", jacoco("0", "100"))
	expect(t, root, "g3", exitFail, "カバレッジを読めません")
}

func TestUnrelatedFileIsNotRemoved(t *testing.T) {
	root := newProject(t)
	write(t, root, configPath, strings.Replace(validConfig, `"report": "build/jacoco.xml"`, `"report": "docs/a.md"`, 1))
	implemented(t, root)
	expect(t, root, "g3", exitFail, "JaCoCoのXMLレポートではありません")
	if _, err := os.Stat(filepath.Join(root, "docs/a.md")); err != nil {
		t.Fatal(err)
	}
}

func TestBaseCommitSurvivesPreflightRerun(t *testing.T) {
	root := newProject(t)
	start(t, root)
	addFailingTest(t, root)
	write(t, root, "src/test/java/NewTest.java", "@Disabled class A {}")
	commit(t, root)
	start(t, root)
	expect(t, root, "g2", exitPass, "")
	setResult(t, root, "NewTest", "")
	expect(t, root, "g3", exitFail, "NewTest.java: テストの無効化")
}

func TestStopsAfterRepeatedFailures(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	write(t, root, "broken-lint", "")
	expect(t, root, "g3", exitFail, "")
	expect(t, root, "g3", exitFail, "")
	expect(t, root, "g3", exitStop, "RESULT: STOP")
	remove(t, root, "broken-lint")
	expect(t, root, "g3", exitStop, "停止しています")
	expect(t, root, "g0", exitStop, "停止しています")
	expect(t, root, "reset", exitPass, "")
	expect(t, root, "g3", exitPass, "")
}

func TestGateNameIgnoresCase(t *testing.T) {
	expect(t, newProject(t), "G0", exitPass, "[OK] g0")
}

func TestInvalidArguments(t *testing.T) {
	root := newProject(t)
	for _, args := range [][]string{
		{"g0", "T-1"},
		{"-project", root, "g0"},
		{"-project", root, "g9", "T-1"},
		{"-project", root, "g0", "../x"},
		{"-project", filepath.Join(root, "none"), "g0", "T-1"},
	} {
		var out bytes.Buffer
		if got := run(args, &out); got != exitError {
			t.Errorf("%v: 終了コード %d", args, got)
		}
	}
}
