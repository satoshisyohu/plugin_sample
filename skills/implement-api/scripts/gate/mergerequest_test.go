package main

import (
	"strings"
	"testing"
)

func lines(n int) string { return strings.Repeat("x\n", n) }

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
			for _, g := range []string{"g0", "g2", "g3"} {
				expect(t, root, g, exitPass, "")
			}
			for file, n := range tc.files {
				write(t, root, file, lines(n))
			}
			commit(t, root)
			expect(t, root, "g5", tc.code, tc.want)
		})
	}
}

func TestMergeRequestCountsDeletions(t *testing.T) {
	root := newProject(t)
	write(t, root, "A.java", lines(401))
	commit(t, root)
	gitRun(t, root, "branch", "-f", "base")
	for _, g := range []string{"g0", "g2", "g3"} {
		expect(t, root, g, exitPass, "")
	}
	remove(t, root, "A.java")
	commit(t, root)
	expect(t, root, "g5", exitFail, "401行")
}

func TestMergeRequestNeedsCommits(t *testing.T) {
	root := newProject(t)
	for _, g := range []string{"g0", "g2", "g3"} {
		expect(t, root, g, exitPass, "")
	}
	write(t, root, "A.java", lines(10))
	expect(t, root, "g5", exitFail, "コミットがありません")
}
