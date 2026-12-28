package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRedFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, root string)
		want    string
	}{
		"コンパイル":       {func(t *testing.T, r string) { addFailingTest(t, r); write(t, r, "broken-compile", "") }, "[NG] g2: compile"},
		"テストを書いていない":  {func(t *testing.T, r string) {}, "1件も失敗していません"},
		"最初から成功する":    {func(t *testing.T, r string) { addFailingTest(t, r); setResult(t, r, "NewTest", "") }, "1件も失敗していません"},
		"既存のテストが失敗":   {func(t *testing.T, r string) { addFailingTest(t, r); setResult(t, r, "OldTest", "x") }, "変更していないテストが失敗しています:\n- OldTest > 動く"},
		"名前が似たクラスの失敗": {func(t *testing.T, r string) { addFailingTest(t, r); setResult(t, r, "wTest", "x") }, "- wTest > 動く"},
		"Springの起動失敗": {func(t *testing.T, r string) {
			addFailingTest(t, r)
			setResult(t, r, "NewTest", "Failed to load ApplicationContext for [x]")
		}, "未実装とは別の原因で失敗しています"},
		"結果が出ない": {func(t *testing.T, r string) {
			addFailingTest(t, r)
			write(t, r, "fake-test.sh", "echo gradle-error; exit 1")
		}, "gradle-error"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			expect(t, root, "g0", exitPass, "")
			tc.prepare(t, root)
			expect(t, root, "g2", exitFail, tc.want)
		})
	}
}

func TestStaleResultsAreNotUsed(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	addFailingTest(t, root)
	write(t, root, "build/results/NewTest.xml", `<testsuite><testcase name="a" classname="NewTest"><failure/></testcase></testsuite>`)
	write(t, root, "fake-test.sh", "exit 1")
	expect(t, root, "g2", exitFail, "テストの結果がありません")
}

func TestNestedClassBelongsToOuterFile(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	addFailingTest(t, root)
	setResult(t, root, "NewTest$Inner", "not implemented")
	expect(t, root, "g2", exitPass, "失敗しているテスト 2件")
}

// 実装後に足したテストは最初から成功する。Redの確認が済んでいれば、固定だけをやり直せる。
func TestTestsCanBeAddedAfterImplementation(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	write(t, root, "src/test/java/MoreTest.java", "class MoreTest {}")
	setResult(t, root, "MoreTest", "")
	expect(t, root, "g3", exitFail, "MoreTest.java（追加）")
	expect(t, root, "g2", exitPass, "前回の固定からの変更: \n- src/test/java/MoreTest.java（追加）")
	expect(t, root, "g3", exitPass, "")
}

func TestNoBehaviorChange(t *testing.T) {
	g2 := func(root string) (int, string) {
		var out bytes.Buffer
		code := run([]string{"-project", root, "-no-behavior-change", "g2", "T-1"}, &out)
		return code, out.String()
	}
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	if code, out := g2(root); code != exitPass {
		t.Fatalf("失敗するテストがなくても合格するはず\n%s", out)
	}
	expect(t, root, "g3", exitPass, "")
	expect(t, root, "g2", exitFail, "1件も失敗していません") // Redを確認したことにはならない

	addFailingTest(t, root)
	if code, out := g2(root); code != exitFail || !strings.Contains(out, "すべてのテストが成功している必要があります") {
		t.Fatalf("失敗するテストがあれば不合格になるはず: %d\n%s", code, out)
	}
}

// 実装前から成功する新しいテストは、不合格にはせず、一覧で知らせる。
func TestAlreadyPassingTestsAreListed(t *testing.T) {
	root := newProject(t)
	write(t, root, "src/test/java/EditedTest.java", "void 前からある() {}")
	commit(t, root)
	expect(t, root, "g0", exitPass, "")
	addFailingTest(t, root)
	setResult(t, root, "NewTest$Validation", "")
	write(t, root, "src/test/java/EditedTest.java", "void 前からある() {}\nvoid 足した() {}")
	write(t, root, "results-fixture/EditedTest.xml", `<testsuite><testcase name="前からある()" classname="EditedTest"/>`+
		`<testcase name="足した()" classname="EditedTest"/><testcase name="[1] 値" classname="EditedTest"/></testsuite>`)

	expect(t, root, "g2", exitPass, "実装前から成功している新しいテスト 2件\n- EditedTest > 足した()\n- NewTest$Validation > 動く\n[OK]")
}

// コミットする前の変更も、ドキュメントと自動生成コードを除いて数える。
func TestSizeIsShownBeforeImplementation(t *testing.T) {
	root := newProject(t)
	write(t, root, "src/main/java/A.java", lines(3))
	commit(t, root)
	expect(t, root, "g0", exitPass, "")
	addFailingTest(t, root) // テスト1行と、テストの結果の用意1行
	write(t, root, "src/main/java/A.java", lines(5))
	write(t, root, "src/main/java/B.java", lines(10))
	write(t, root, "src/test/java/BTest.java", lines(700))
	write(t, root, "gen/G.java", lines(50))
	write(t, root, "docs/x.txt", lines(50))
	expect(t, root, "g2", exitPass, "714行（テスト以外 13行、テスト 701行）、上限 700行")
}
