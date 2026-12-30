package main

import (
	"fmt"
	"testing"
)

// casesYAML は、n件の結合テストのケース表を返す。
func casesYAML(n int) string {
	text := "tables: []\ncases:\n"
	for i := 1; i <= n; i++ {
		text += fmt.Sprintf(`  - id: IT-%02d
    name: 存在する
    given: なし
    request: GET /a
    response: 200
    logic: なし
    crud: なし
`, i)
	}
	return text
}

// setCases は、指定した名前のテストを、すべて同じ結果で用意する。
func setCases(t *testing.T, root, body string, names ...string) {
	t.Helper()
	xml := `<testsuite name="NewTest">`
	for _, n := range names {
		xml += `<testcase name="` + n + `" classname="NewTest">` + body + `</testcase>`
	}
	write(t, root, "results-fixture/NewTest.xml", xml+`</testsuite>`)
}

func TestIntegrationTestsMatchDesign(t *testing.T) {
	const red = `<failure message="not implemented"/>`
	for name, tc := range map[string]struct {
		cases string
		names []string
		code  int
		want  string
	}{
		"一致する":       {casesYAML(2), []string{"T_1_IT01_ある()", "T_1_IT02_ない()"}, exitPass, "ケース表の結合テスト 2件"},
		"表示名とハイフン":   {casesYAML(2), []string{"T-1 IT01 ある", "T-1-IT02 ない"}, exitPass, "ケース表の結合テスト 2件"},
		"パラメーター化テスト": {casesYAML(2), []string{"T_1_IT01_a(int)[1]", "T_1_IT01_a(int)[2]", "T_1_IT02_b()"}, exitPass, "2件"},
		"書き忘れ":       {casesYAML(2), []string{"T_1_IT01_ある()"}, exitFail, "IT-02: 名前に T_1_IT02 を含むテストが実行されていません"},
		"ほかの機能のテスト":  {casesYAML(2), []string{"T_1_IT01_a()", "OLD_T_2_IT02_b()", "IT02_c()"}, exitFail, "IT-02: 名前に"},
		"末尾が同じ別の機能":  {casesYAML(2), []string{"T_1_IT01_a()", "NOT_1_IT02_b()", "XT_1_IT02_c()"}, exitFail, "IT-02: 名前に"},
		"桁の多い番号":     {casesYAML(2), []string{"T_1_IT01_a()", "T_1_IT021_b()"}, exitFail, "IT-02: 名前に"},
		"設計書にない":     {casesYAML(2), []string{"T_1_IT01_a()", "T_1_IT02_b()", "T_1_IT03_c()"}, exitFail, "IT-03: ケース表にない結合テストです"},
		"対象外":        {"not_applicable: 入口がないため", []string{"UT()"}, exitPass, "ケース表の結合テスト 0件"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			setITCases(t, root, tc.cases)
			addFailingTest(t, root)
			setCases(t, root, red, tc.names...)
			start(t, root)
			expect(t, root, "g2", tc.code, tc.want)
		})
	}
}

func TestIntegrationTestsMustRunInGreen(t *testing.T) {
	root := newProject(t)
	setITCases(t, root, casesYAML(2))
	addFailingTest(t, root)
	setCases(t, root, `<failure message="not implemented"/>`, "T_1_IT01_a()", "T_1_IT02_b()")
	start(t, root)
	expect(t, root, "g2", exitPass, "")

	setCases(t, root, `<skipped/>`, "T_1_IT01_a()", "T_1_IT02_b()")
	expect(t, root, "g3", exitFail, "T_1_IT01_a(): 実行されていません")
	setCases(t, root, "", "T_1_IT01_a()", "T_1_IT02_b()")
	expect(t, root, "g3", exitPass, "ケース表の結合テスト 2件")
}
