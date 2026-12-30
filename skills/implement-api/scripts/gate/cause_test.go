package main

import (
	"strings"
	"testing"
)

const bugCause = "| 項目 | 内容 |\n|---|---|\n| 再現方法 | 0件で呼ぶと500になる |\n| 原因 | 空の一覧の先頭を読む |\n| 原因のコード | `src/main/java/A.java` の `list.get(0)` |\n"

// bugProject は、不具合のあるコードと、その原因を書いた設計書を用意する。
func bugProject(t *testing.T, design, cause string) string {
	t.Helper()
	root := newProject(t)
	write(t, root, "src/main/java/A.java", "class A {\n  Object a() { return list.get(0); }\n}\n")
	commit(t, root)
	write(t, root, designFile, strings.Replace(design, "## 不具合の原因\n\nなし\n", "## 不具合の原因\n\n"+cause, 1))
	return root
}

func TestBugCauseProblems(t *testing.T) {
	const quote = "`src/main/java/A.java` の `list.get(0)`"
	for name, tc := range map[string]struct{ old, new, want string }{
		"再現方法がない":   {"| 再現方法 | 0件で呼ぶと500になる |\n", "", "「再現方法」が書かれていません"},
		"原因が空欄":     {"空の一覧の先頭を読む", "", "「原因」が書かれていません"},
		"コードがない":    {quote, "", "「原因のコード」が書かれていません"},
		"引用の形でない":   {quote, "A.java のあたり", "`行の一部`」の形で書いてください"},
		"ファイルがない":   {"A.java", "B.java", "直す前のコードにファイルがありません: src/main/java/B.java"},
		"行がない":      {"list.get(0)", "list.get(1)", `引用した行が、直す前のファイルにありません: src/main/java/A.java: "list.get(1)"`},
		"プロジェクトの外":  {"src/main/java/A.java", "../A.java", "相対パスで書いてください: ../A.java"},
		"2つ目の引用が誤り": {quote, quote + "、`src/main/java/A.java` の `none`", `A.java: "none"`},
		"表を使わずに書いた": {bugCause, "空の一覧の先頭を読む\n", "「再現方法」が書かれていません"},
		"何も書かれていない": {bugCause, "", "不具合の原因: 内容がありません"},
		"記入欄が残っている": {"空の一覧の先頭を読む", "<なぜ起きるか>", "不具合の原因: ひな形の記入欄"},
		"空の引用は認めない": {"`list.get(0)`", "` `", "引用した行が短すぎます"},
	} {
		t.Run(name, func(t *testing.T) {
			root := bugProject(t, validDesign, strings.Replace(bugCause, tc.old, tc.new, 1))
			expect(t, root, "g0", exitPass, "")
			expect(t, root, "g1", exitFail, tc.want)
		})
	}
}

func TestBugFix(t *testing.T) {
	root := bugProject(t, validDesign, bugCause)
	addFailingTest(t, root)
	start(t, root)
	if code, out := gate(root, "-no-behavior-change", "g2", "T-1"); code != exitFail || !strings.Contains(out, "不具合の修正には -no-behavior-change を使えません") {
		t.Fatalf("%d %s", code, out)
	}
	expect(t, root, "g2", exitPass, "")

	// 直した後は、引用した行がなくなる。直す前のコードと比べるため、設計をやり直しても合格する。
	write(t, root, "src/main/java/A.java", "class A {}\n")
	expect(t, root, "g1", exitPass, "")

	// 原因が違うと分かったら、承認を取り直す。
	write(t, root, designFile, strings.Replace(validDesign, "## 不具合の原因\n\nなし\n", "## 不具合の原因\n\n"+strings.Replace(bugCause, "先頭", "末尾", 1), 1))
	expect(t, root, "g1", exitPass, "")
	expect(t, root, "g2", exitFail, "- 不具合の原因（変更）")
}

func TestSmallBugFix(t *testing.T) {
	root := bugProject(t, smallDesign, strings.Replace(bugCause, "list.get(0)", "none", 1))
	smallGate(t, root, exitPass, "")
	expect(t, root, "g1", exitFail, `src/main/java/A.java: "none"`)
	write(t, root, designFile, strings.Replace(smallDesign, "## 不具合の原因\n\nなし\n", "## 不具合の原因\n\n"+bugCause, 1))
	expect(t, root, "g1", exitPass, "[OK] g1: 不具合の原因")
}

func TestSecondFailureAsksForPremise(t *testing.T) {
	const advice = "次に不合格になると停止します"
	root := newProject(t)
	implemented(t, root)
	write(t, root, "broken-lint", "")
	if _, out := gate(root, "g3", "T-1"); strings.Contains(out, advice) {
		t.Fatalf("1回目から出ています\n%s", out)
	}
	remove(t, root, "broken-lint")
	write(t, root, "broken-arch", "")
	expect(t, root, "g3", exitFail, "前回の不合格: lint\n今回の不合格: architecture\n")
	expect(t, root, "g3", exitStop, "人の判断が必要です")

	// 書き漏らしを直すだけのG1では出さない。
	root = newProject(t)
	write(t, root, designFile, "")
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g1", exitFail, "")
	if _, out := gate(root, "g1", "T-1"); strings.Contains(out, advice) {
		t.Errorf("G1で出ています\n%s", out)
	}
}
