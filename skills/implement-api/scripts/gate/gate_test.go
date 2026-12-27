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
    "unitTest": "test ! -e broken-test && mkdir -p build && cp jacoco-fixture.xml build/jacoco.xml"
  },
  "coverage": {"line": 80, "report": "build/jacoco.xml"},
  "mergeRequest": {"target": "base", "generated": ["gen/**"]}
}`

func jacoco(missed, covered string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd">
<report name="x"><package name="p"><counter type="LINE" missed="99" covered="0"/></package>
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
	gitRun(t, root, "commit", "-q", "-m", "c")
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
	expect(t, root, "g0", exitPass, "RESULT: PASS")
	expect(t, root, "g2", exitPass, "RESULT: PASS")
	expect(t, root, "g3", exitPass, "80/100行")
	write(t, root, "src/main/java/A.java", lines(1))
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
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g3", exitError, "g2 に合格していない")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g3", exitError, "g2 に合格していない")
}

func TestImplementFailures(t *testing.T) {
	for file, want := range map[string]string{
		"broken-compile": "[NG] g2: compile",
		"broken-lint":    "[NG] g2: lint",
		"broken-arch":    "[NG] g2: architecture",
	} {
		t.Run(file, func(t *testing.T) {
			root := newProject(t)
			expect(t, root, "g0", exitPass, "")
			write(t, root, file, "")
			expect(t, root, "g2", exitFail, want)
		})
	}
}

func TestUnitTestFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(t *testing.T, root string)
		want    string
	}{
		"テスト失敗":      {func(t *testing.T, r string) { write(t, r, "broken-test", "") }, "[NG] g3: unitTest"},
		"G2後に本体が壊れた": {func(t *testing.T, r string) { write(t, r, "broken-lint", "") }, "[NG] g3: lint"},
		"カバレッジ不足":    {func(t *testing.T, r string) { write(t, r, "jacoco-fixture.xml", jacoco("201", "799")) }, "79.90%"},
		"対象行なし":      {func(t *testing.T, r string) { write(t, r, "jacoco-fixture.xml", jacoco("0", "0")) }, "計測対象の行がありません"},
		"未追跡で無効化": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/NewTest.java", "@DisabledIf(\"x\") class A {}")
		}, "NewTest.java"},
		"完全修飾名で無効化": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/NewTest.java", "@org.junit.jupiter.api.Disabled class A {}")
		}, "0件→1件"},
		"コミット済みで無効化": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/OldTest.java", "@Disabled @Disabled")
			commit(t, r)
		}, "1件→2件"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			expect(t, root, "g0", exitPass, "")
			expect(t, root, "g2", exitPass, "")
			tc.breakIt(t, root)
			expect(t, root, "g3", exitFail, tc.want)
		})
	}
}

func TestStaleReportIsNotUsed(t *testing.T) {
	root := newProject(t)
	write(t, root, configPath, strings.Replace(validConfig, "&& mkdir -p build && cp jacoco-fixture.xml build/jacoco.xml", "", 1))
	write(t, root, "build/jacoco.xml", jacoco("0", "100"))
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitFail, "カバレッジを読めません")
}

func TestUnrelatedFileIsNotRemoved(t *testing.T) {
	root := newProject(t)
	write(t, root, configPath, strings.Replace(validConfig, `"report": "build/jacoco.xml"`, `"report": "docs/a.md"`, 1))
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitFail, "JaCoCoのXMLレポートではありません")
	if _, err := os.Stat(filepath.Join(root, "docs/a.md")); err != nil {
		t.Fatal(err)
	}
}

func TestBaseCommitSurvivesPreflightRerun(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	write(t, root, "src/test/java/NewTest.java", "@Disabled class A {}")
	commit(t, root)
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitFail, "NewTest.java")
}

func TestStopsAfterRepeatedFailures(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	write(t, root, "broken-lint", "")
	expect(t, root, "g2", exitFail, "")
	expect(t, root, "g2", exitFail, "")
	expect(t, root, "g2", exitStop, "RESULT: STOP")
	remove(t, root, "broken-lint")
	expect(t, root, "g2", exitStop, "停止しています")
	expect(t, root, "g0", exitStop, "停止しています")
	expect(t, root, "reset", exitPass, "")
	expect(t, root, "g2", exitPass, "")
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
