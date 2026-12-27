package main

import (
	"os"
	"path/filepath"
	"testing"
)

const designedCases = "| ID | 同値クラス |\n|---|---|\n| IT-01 | 存在する |\n| IT-02 | 存在しない |"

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
		design string
		names  []string
		code   int
		want   string
	}{
		"一致する":       {designedCases, []string{"T_1_IT01_ある()", "T_1_IT02_ない()"}, exitPass, "設計書の結合テスト 2件"},
		"表示名とハイフン":   {designedCases, []string{"T-1 IT01 ある", "T-1-IT02 ない"}, exitPass, "設計書の結合テスト 2件"},
		"パラメーター化テスト": {designedCases, []string{"T_1_IT01_a(int)[1]", "T_1_IT01_a(int)[2]", "T_1_IT02_b()"}, exitPass, "2件"},
		"書き忘れ":       {designedCases, []string{"T_1_IT01_ある()"}, exitFail, "IT-02: 名前に T_1_IT02 を含むテストが実行されていません"},
		"ほかの機能のテスト":  {designedCases, []string{"T_1_IT01_a()", "OLD_T_2_IT02_b()", "IT02_c()"}, exitFail, "IT-02: 名前に"},
		"末尾が同じ別の機能":  {designedCases, []string{"T_1_IT01_a()", "NOT_1_IT02_b()", "XT_1_IT02_c()"}, exitFail, "IT-02: 名前に"},
		"桁の多い番号":     {designedCases, []string{"T_1_IT01_a()", "T_1_IT021_b()"}, exitFail, "IT-02: 名前に"},
		"設計書にない":     {designedCases, []string{"T_1_IT01_a()", "T_1_IT02_b()", "T_1_IT03_c()"}, exitFail, "IT-03: 設計書にない結合テストです"},
		"対象外":        {"対象外: 入口がないため", []string{"UT()"}, exitPass, "設計書の結合テスト 0件"},
		"未記入":        {"<表を書く。不要なら「対象外: 理由」>", []string{"UT()"}, exitFail, "結合テストが書かれていません"},
		"理由のない対象外":   {"対象外:", []string{"UT()"}, exitFail, "結合テストが書かれていません"},
		"IDの形式":      {"| IT-1 | a |", []string{"UT()"}, exitFail, "IT-01 の形式"},
		"IDの重複":      {"| IT-01 | a |\n| IT-01 | b |", []string{"UT()"}, exitFail, "重複しています"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			setDesign(t, root, tc.design)
			addFailingTest(t, root)
			setCases(t, root, red, tc.names...)
			expect(t, root, "g0", exitPass, "")
			expect(t, root, "g2", tc.code, tc.want)
		})
	}
}

func TestDesignIsRequired(t *testing.T) {
	root := newProject(t)
	addFailingTest(t, root)
	expect(t, root, "g0", exitPass, "")
	write(t, root, ".work/T-1/design.md", "# 機能\n")
	expect(t, root, "g2", exitFail, "の節がありません")
	if err := os.Remove(filepath.Join(root, ".work/T-1/design.md")); err != nil {
		t.Fatal(err)
	}
	expect(t, root, "g2", exitFail, "設計書を読めません")
}

func TestIntegrationTestsMustRunInGreen(t *testing.T) {
	root := newProject(t)
	setDesign(t, root, designedCases)
	addFailingTest(t, root)
	setCases(t, root, `<failure message="not implemented"/>`, "T_1_IT01_a()", "T_1_IT02_b()")
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g2", exitPass, "")

	setCases(t, root, `<skipped/>`, "T_1_IT01_a()", "T_1_IT02_b()")
	expect(t, root, "g3", exitFail, "T_1_IT01_a(): 実行されていません")
	setCases(t, root, "", "T_1_IT01_a()", "T_1_IT02_b()")
	expect(t, root, "g3", exitPass, "設計書の結合テスト 2件")
}
