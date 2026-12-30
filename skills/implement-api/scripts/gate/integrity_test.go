package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const protectedConfig = `"protectedFiles": ["config/checkstyle/**"], "testResults"`

// newProtectedProject は、静的解析の設定を守る対象に加えたプロジェクトを、G2まで合格させる。
func newProtectedProject(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	write(t, root, configPath, strings.Replace(validConfig, `"testResults"`, protectedConfig, 1))
	write(t, root, "config/checkstyle/checkstyle.xml", "<module/>")
	commit(t, root)
	implemented(t, root)
	return root
}

func TestLooseningCriteriaIsDetected(t *testing.T) {
	loosen := func(t *testing.T, r string) {
		write(t, r, configPath, strings.Replace(validConfig, `"testResults"`, protectedConfig, 1)+"\n")
	}
	for name, tc := range map[string]struct {
		change func(t *testing.T, root string)
		want   string
	}{
		"設定ファイル":     {loosen, configPath + "（変更）"},
		"コミットした変更":   {func(t *testing.T, r string) { loosen(t, r); commit(t, r) }, configPath + "（変更）"},
		"静的解析の設定":    {func(t *testing.T, r string) { write(t, r, "config/checkstyle/checkstyle.xml", "") }, "checkstyle.xml（変更）"},
		"静的解析の除外の追加": {func(t *testing.T, r string) { write(t, r, "config/checkstyle/suppressions.xml", "") }, "suppressions.xml（追加）"},
		"アーキテクチャのテスト": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/ArchitectureTest.java", "import com.tngtech.archunit.x;")
		}, "ArchitectureTest.java（変更）"},
		"アーキテクチャのテストの削除": {func(t *testing.T, r string) {
			write(t, r, "src/test/java/OtherArch.java", "import com.tngtech.archunit.x;")
			remove(t, r, "src/test/java/ArchitectureTest.java")
		}, "ArchitectureTest.java（削除）"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProtectedProject(t)
			tc.change(t, root)
			expect(t, root, "g3", exitFail, "[NG] g3: 判定の基準\n")
			expect(t, root, "g3", exitFail, tc.want)
			expect(t, root, "g0", exitFail, tc.want) // G0をやり直しても、緩めた内容は基準にならない
		})
	}
}

func TestAddingArchitectureTestIsAllowed(t *testing.T) {
	root := newProtectedProject(t)
	write(t, root, "src/test/java/OtherArch.java", "import com.tngtech.archunit.x;")
	expect(t, root, "g2", exitPass, "[OK] g2: 判定の基準")
}

// 利用者が認めた変更は、resetで受け入れる。古い基準での合格は取り消す。
func TestResetAcceptsCriteriaChange(t *testing.T) {
	root := newProtectedProject(t)
	write(t, root, "config/checkstyle/checkstyle.xml", "<module name='x'/>")
	expect(t, root, "g3", exitFail, "")
	expect(t, root, "reset", exitPass, "checkstyle.xml（変更）")
	expect(t, root, "g3", exitError, "g2 に合格していない")
	expect(t, root, "g0", exitPass, "判定の基準の記録")
	expect(t, root, "g1", exitPass, "")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitPass, "")
}

func TestProtectedFilesAreValidated(t *testing.T) {
	for value, want := range map[string]string{
		`["../x"]`:        "protectedFiles はプロジェクト内",
		`["config/no/*"]`: "protectedFiles に一致するファイルがありません: config/no/*",
	} {
		root := newProject(t)
		write(t, root, configPath, strings.Replace(validConfig, `"testResults"`, `"protectedFiles": `+value+`, "testResults"`, 1))
		expect(t, root, "g0", exitFail, want)
	}
}

func TestOnlyVerifiedContentIsAccepted(t *testing.T) {
	const file = "src/main/java/A.java"
	for name, tc := range map[string]struct {
		change func(t *testing.T, root string)
		code   int
		want   string
	}{
		"そのままコミット": {commit, exitPass, "[OK] g5: G3で確かめた内容との一致"},
		"G3の後の変更":  {func(t *testing.T, r string) { write(t, r, file, "after"); commit(t, r) }, exitFail, "A.java（内容が違う）"},
		"G3の後の追加":  {func(t *testing.T, r string) { write(t, r, "src/main/java/B.java", "x"); commit(t, r) }, exitFail, "B.java（G3の後に追加）"},
		"コミット漏れ": {func(t *testing.T, r string) {
			gitRun(t, r, "add", "src/test", "results-fixture")
			gitRun(t, r, "commit", "-q", "-m", "test: c")
		}, exitFail, "A.java（コミットされていない）"},
		"文書と隠しファイル": {func(t *testing.T, r string) {
			commit(t, r)
			write(t, r, "README.md", "x")
			write(t, r, ".github/workflows/ci.yml", "x")
			commit(t, r)
			write(t, r, ".DS_Store", "x")
		}, exitPass, ""},
		"多すぎる一覧": {func(t *testing.T, r string) {
			for _, c := range "abcdefghijklmnopqrstu" {
				write(t, r, "m/"+string(c), "x")
			}
			commit(t, r)
		}, exitFail, "ほか 1件"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			implemented(t, root)
			write(t, root, file, "before")
			expect(t, root, "g3", exitPass, "")
			reviewed(t, root)
			tc.change(t, root)
			expect(t, root, "g5", tc.code, tc.want)
		})
	}
}

func TestVerifyingKeepsStagedState(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	gitRun(t, root, "add", "src/test/java/NewTest.java")
	status := func() string {
		cmd := exec.Command("git", "status", "--porcelain")
		cmd.Dir = filepath.Clean(root)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := status()
	expect(t, root, "g3", exitPass, "")
	if after := status(); after != before {
		t.Errorf("ステージの状態が変わりました\n前:\n%s後:\n%s", before, after)
	}
}
