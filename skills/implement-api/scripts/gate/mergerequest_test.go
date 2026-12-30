package main

import (
	"bytes"
	"strings"
	"testing"
)

func lines(n int) string { return strings.Repeat("x\n", n) }

// readyForMergeRequest は、G3まで合格させ、ここまでの変更を行数に含めないようにする。
func readyForMergeRequest(t *testing.T, root string) {
	t.Helper()
	implemented(t, root)
	expect(t, root, "g3", exitPass, "")
	reviewed(t, root)
	commit(t, root)
	gitRun(t, root, "branch", "-f", "base")
}

// verifyAndCommit は、変更をG3まで合格させてからコミットする。
func verifyAndCommit(t *testing.T, root string) {
	t.Helper()
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitPass, "")
	reviewed(t, root)
	commit(t, root)
}

func TestMergeRequestSize(t *testing.T) {
	const mainFile, testFile = "src/main/java/A.java", "src/test/java/ATest.java"
	for name, tc := range map[string]struct {
		files map[string]int
		code  int
		want  string
	}{
		"テストなしの上限":    {map[string]int{mainFile: 400}, exitPass, "400行（テスト以外 400行、テスト 0行）、上限 400行"},
		"テストなしの超過":    {map[string]int{mainFile: 401}, exitFail, "MRを分割してください"},
		"テストありの上限":    {map[string]int{mainFile: 300, testFile: 400}, exitPass, "700行（テスト以外 300行、テスト 400行）、上限 700行"},
		"テストありの超過":    {map[string]int{mainFile: 300, testFile: 401}, exitFail, "701行"},
		"Goのテスト":      {map[string]int{"svc/a.go": 350, "svc/a_test.go": 100}, exitPass, "テスト 100行"},
		"ドキュメントは対象外":  {map[string]int{mainFile: 1, "README.md": 900, "docs/x.txt": 900, "svc/docs/y.json": 900}, exitPass, "1行（"},
		"自動生成コードは対象外": {map[string]int{mainFile: 1, "gen/v1/api.pb.go": 900}, exitPass, "1行（"},
		"似た名前は対象":     {map[string]int{"src/main/java/gen/A.java": 401}, exitFail, "401行"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			readyForMergeRequest(t, root)
			for file, n := range tc.files {
				write(t, root, file, lines(n))
			}
			verifyAndCommit(t, root)
			expect(t, root, "g5", tc.code, tc.want)
		})
	}
}

func TestMergeRequestCountsDeletions(t *testing.T) {
	root := newProject(t)
	write(t, root, "A.java", lines(401))
	readyForMergeRequest(t, root)
	remove(t, root, "A.java")
	verifyAndCommit(t, root)
	expect(t, root, "g5", exitFail, "401行")
}

func TestMergeRequestNeedsCommits(t *testing.T) {
	root := newProject(t)
	readyForMergeRequest(t, root)
	write(t, root, "A.java", lines(10))
	expect(t, root, "g5", exitFail, "コミットがありません")
}

func TestStackedMergeRequest(t *testing.T) {
	root := newProject(t)
	readyForMergeRequest(t, root)
	write(t, root, "A.java", lines(300))
	commit(t, root)
	gitRun(t, root, "branch", "first")
	write(t, root, "B.java", lines(300))
	verifyAndCommit(t, root)

	for target, want := range map[string]struct {
		code     int
		contains string
	}{
		"":       {exitFail, "600行"},
		"first":  {exitPass, "300行"},
		"HEAD~1": {exitFail, "1つ前のPRのブランチを指定してください"},
		"none":   {exitFail, "1つ前のPRのブランチを指定してください"},
		"--all":  {exitFail, "ブランチ名を指定してください"},
	} {
		var out bytes.Buffer
		run([]string{"-project", root, "reset", "T-1"}, &out)
		code := run([]string{"-project", root, "-target=" + target, "g5", "T-1"}, &out)
		if code != want.code || !strings.Contains(out.String(), want.contains) {
			t.Errorf("target=%q: 終了コード %d\n%s", target, code, out.String())
		}
	}
}
