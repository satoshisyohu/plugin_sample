package main

import (
	"strings"
	"testing"
)

const (
	calcFile = "src/main/java/p/Calc.java"
	calcCode = "package p;\nclass Calc {\n  int a() {\n    return 1;\n  }\n  int b() {\n    return 2;\n  }\n}\n"
	// calcReport では、4行目は実行済み、7行目は未実行。
	calcReport = `<report name="x"><group name="g"><package name="p"><class name="p/Calc" sourcefilename="Calc.java"/><sourcefile name="Calc.java">` +
		`<line nr="4" mi="0" ci="2"/><line nr="7" mi="2" ci="0"/><counter type="LINE" missed="1" covered="1"/></sourcefile></package></group>` +
		`<counter type="LINE" missed="20" covered="80"/></report>`
)

// refactoring は、動作を変えない変更として、G2に合格するまで進める。
func refactoring(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	write(t, root, calcFile, calcCode)
	write(t, root, "jacoco-fixture.xml", calcReport)
	write(t, root, designFile, strings.Replace(validDesign, "| A | 入口 |", "| `Calc` | 計算 |", 1))
	commit(t, root)
	start(t, root)
	expectFlag(t, root, "g2", exitPass, "設計書で変えるコードに、テストが実行していない行があります。その行を変えるなら、先にテストを足してください:\n- "+calcFile+": 7行目")
	return root
}

func expectFlag(t *testing.T, root, command string, code int, want string) {
	t.Helper()
	if got, out := gate(root, "-no-behavior-change", command, "T-1"); got != code || !strings.Contains(out, want) {
		t.Fatalf("終了コード %d、期待値 %d、%q\n%s", got, code, want, out)
	}
}

func TestChangedLinesNeedTestsBeforehand(t *testing.T) {
	const ng = "変更前のテストが実行していない行を変えています（番号は変更前の行）。先にテストを足してください:\n- " + calcFile + ": "
	for name, tc := range map[string]struct {
		file, code string
		exit       int
		want       string
	}{
		"実行済みの行を変える":  {calcFile, strings.Replace(calcCode, "return 1", "return 0 + 1", 1), exitPass, "[OK] g3: 変えた行のテスト"},
		"未実行の行を変える":   {calcFile, strings.Replace(calcCode, "return 2", "return 1 + 1", 1), exitFail, ng + "7行目"},
		"未実行の行を消す":    {calcFile, strings.Replace(calcCode, "  int b() {\n    return 2;\n  }\n", "", 1), exitFail, ng + "7行目"},
		"上に行を足して変える":  {calcFile, "// 追加\n" + strings.Replace(calcCode, "return 2", "return 1 + 1", 1), exitFail, ng + "7行目"},
		"上に行を足すだけ":    {calcFile, "// 追加\n" + calcCode, exitPass, ""},
		"字下げだけを変える":   {calcFile, strings.Replace(calcCode, "    return 2", "\treturn 2", 1), exitPass, ""},
		"見出しに似た行を変える": {calcFile, strings.Replace(calcCode, "return 1;", "return 1;\n-- a/x\n++ b/y\n@@ -7 +7 @@", 1), exitPass, ""},
		"名前だけを変える":    {"src/main/java/p/Sum.java", calcCode, exitPass, ""},
		"ファイルを消す":     {"src/main/java/p/Other.java", "class Other {}\n", exitFail, ng + "7行目"},
	} {
		t.Run(name, func(t *testing.T) {
			root := refactoring(t)
			if tc.file != calcFile {
				remove(t, root, calcFile)
			}
			write(t, root, tc.file, tc.code)
			expect(t, root, "g3", tc.exit, tc.want)
		})
	}
}

func TestBaselineIsTakenBeforeChange(t *testing.T) {
	changed := strings.Replace(calcCode, "return 2", "return 1 + 1", 1)
	covered := strings.Replace(calcReport, `mi="2" ci="0"`, `mi="0" ci="2"`, 1)
	root := refactoring(t)

	// 本体を変えた後にテストを足しても、変更前の動作を確かめたことにはならない。
	write(t, root, calcFile, changed)
	write(t, root, "jacoco-fixture.xml", covered)
	expectFlag(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitFail, "7行目")

	// 変更を退避してG2をやり直せば、確かめられる。
	write(t, root, calcFile, calcCode)
	expectFlag(t, root, "g2", exitPass, "[OK] g2: 変更前のカバレッジ\n")
	write(t, root, calcFile, changed)
	expect(t, root, "g3", exitPass, "")

	// 最初から変わっていた場合は、記録できない。
	root = newProject(t)
	write(t, root, calcFile, calcCode)
	write(t, root, "jacoco-fixture.xml", covered)
	commit(t, root)
	start(t, root)
	write(t, root, calcFile, changed)
	expectFlag(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitFail, calcFile+": G2の前に変わっていたため、確かめられません")
}

func TestUntestedChangeNeedsApproval(t *testing.T) {
	root := refactoring(t)
	write(t, root, calcFile, strings.Replace(calcCode, "return 2", "return 1 + 1", 1))
	design := strings.Replace(validDesign, "| A | 入口 |", "| `Calc` | 計算 |", 1)
	write(t, root, designFile, strings.Replace(design, "## 決定事項\n\nなし", "## 決定事項\n\n- テストなしで変える: 廃止する予定のため", 1))
	expect(t, root, "g3", exitFail, "7行目") // 書いただけでは進めない
	expect(t, root, "approve", exitPass, "テストなしで変える理由: 廃止する予定のため")
	expect(t, root, "g3", exitPass, "利用者の判断で、テストなしで変えます: 廃止する予定のため")
}

func TestBaselineOnlyForNoBehaviorChange(t *testing.T) {
	root := refactoring(t)
	addFailingTest(t, root)
	expect(t, root, "g2", exitPass, "")
	setResult(t, root, "NewTest", "")
	write(t, root, calcFile, strings.Replace(calcCode, "return 2", "return 3", 1))
	if _, out := gate(root, "g3", "T-1"); strings.Contains(out, "変えた行のテスト") {
		t.Errorf("動作を変える変更で確かめています\n%s", out)
	}
}

func TestLineCoverageIsRequired(t *testing.T) {
	root := newProject(t)
	start(t, root)
	write(t, root, "jacoco-fixture.xml", `<report name="x"/>`)
	expectFlag(t, root, "g2", exitFail, "行ごとの結果がありません")
	write(t, root, "fake-test.sh", strings.Replace(fakeTest, "cp jacoco-fixture.xml build/jacoco.xml\n", "", 1))
	expectFlag(t, root, "g2", exitFail, "変更前のカバレッジ\nカバレッジを読めません") // 前回のレポートを使わない
}

func TestLineRanges(t *testing.T) {
	if got := lineRanges([]int{9, 3, 4, 5, 12, 11}); got != "3-5、9、11-12行目" {
		t.Error(got)
	}
}
