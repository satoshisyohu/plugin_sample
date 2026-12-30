package main

import (
	"os"
	"strings"
	"testing"
)

// orderCases は、取消のAPIのケース表。validDesign の「エラー」に orderErrors を入れて使う。
const orderCases = `# 結合テストのケース表
tables:
  - name: orders
    operations: RU

cases:
  - id: IT-01
    name: 受付済みの注文を取り消す
    given: "状態が APPLIED の注文: 1件"
    request: POST /orders/{id}/cancel
    response: 200。CANCELLED が返る
    logic: '通知が<b>1件</b>届く'
    crud: R orders、U orders（status、cancelled_at）

  - id: IT-02
    name: 注文がない
    given: なし
    request: 未登録のID
    response: 404 ORDER_NOT_FOUND
    logic: 通知は届かない
    crud: なし

omitted:
  - behavior: 409 ORDER_NOT_CANCELLABLE を返す
    reason: OrderCancelTest の「取消済み」が、応答とDBを確かめている
`

const orderErrors = "| 条件 | コード | レスポンス |\n|---|---|---|\n" +
	"| 注文がない | 404 | `ORDER_NOT_FOUND` |\n| 取消済み | 409 | `ORDER_NOT_CANCELLABLE` |"

func startOrder(t *testing.T, cases string) string {
	t.Helper()
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	write(t, root, designFile, strings.Replace(validDesign, "## エラー\n\nなし", "## エラー\n\n"+orderErrors, 1))
	setITCases(t, root, cases)
	return root
}

func TestCasesAreAccepted(t *testing.T) {
	expect(t, startOrder(t, orderCases), "g1", exitPass, "[OK] g1: 結合テストのケース表")
}

func TestCaseProblems(t *testing.T) {
	for name, tc := range map[string]struct{ old, new, want string }{
		"省略の根拠がない":      {"    reason: OrderCancelTest の「取消済み」が、応答とDBを確かめている\n", "", "omitted の1件目: reason がありません"},
		"操作の書き間違い":      {"operations: RU", "operations: 更新", "operations は C、R、U、D"},
		"テーブルの宣言がない":    {"tables:\n  - name: orders\n    operations: RU\n", "", "tables がありません"},
		"観点の書き忘れ":       {"    logic: 通知は届かない\n", "", "IT-02: logic がありません"},
		"知らない観点":        {"logic: 通知は届かない", "logic: なし\n    db: なし", "IT-02: db という項目はありません"},
		"知らないキー":        {"omitted:", "skipped:", "skipped という項目はありません"},
		"記入欄が残っている":     {"通知は届かない", "<業務の判断>", "IT-02: logic に、ひな形の記入欄"},
		"IDの形式":         {"id: IT-02", "id: IT-2", "IT-01 の形式"},
		"IDの重複":         {"id: IT-02", "id: IT-01", "IT-01: IDが重複しています"},
		"ケースと対象外の両方":    {"tables:", "not_applicable: 不要\ntables:", "両方は書けません"},
		"引用符のないコロン":     {`"状態が APPLIED の注文: 1件"`, "状態: APPLIED", "9行目: given: 記号を含む値は"},
		"閉じていない引用符":     {`届く'`, "届く", "引用符の使い方"},
		"複数行の値":         {"given: なし", "given: |\n      なし", "記号を含む値は"},
		"そろっていない字下げ":    {"    request: 未登録のID", "     request: 未登録のID", "字下げが"},
		"項目の重複":         {"    logic: 通知は届かない", "    logic: a\n    logic: b", "logic が重複しています"},
		"コロンの後に空白がない":   {"given: なし", "given:なし", "「キー: 値」の形で"},
		"一覧ではない場所のハイフン": {"cases:\n", "cases: []\n", "「-」の位置"},
	} {
		t.Run(name, func(t *testing.T) { rejectOrder(t, tc.old, tc.new, tc.want) })
	}
}

// rejectOrder は、ケース表の一部を置き換えると、G1で不合格になることを確かめる。
func rejectOrder(t *testing.T, old, new, want string) {
	t.Helper()
	if !strings.Contains(orderCases, old) {
		t.Fatalf("置き換える記述がありません: %s", old)
	}
	expect(t, startOrder(t, strings.Replace(orderCases, old, new, 1)), "g1", exitFail, want)
}

func TestCasesAreRequired(t *testing.T) {
	for name, tc := range map[string][2]string{
		"空":        {"", "cases にケースを書くか"},
		"理由のない対象外": {"not_applicable:", "という項目はありません"},
	} {
		t.Run(name, func(t *testing.T) {
			expect(t, startOrder(t, tc[0]), "g1", exitFail, tc[1])
		})
	}
	root := startOrder(t, orderCases)
	remove(t, root, ".work/T-1/"+casesFile)
	expect(t, root, "g1", exitFail, "結合テストのケース表を読めません")
}

// ひな形の記入欄を、そのままでは認めないことを確かめる。
func TestCasesTemplateIsNotAccepted(t *testing.T) {
	template, err := os.ReadFile("../../assets/it-cases.template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := startOrder(t, string(template))
	expect(t, root, "g1", exitFail, "IT-01: response に、ひな形の記入欄が残っています")
}
