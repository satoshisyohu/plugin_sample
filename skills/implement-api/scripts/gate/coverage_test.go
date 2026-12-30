package main

import (
	"os"
	"strings"
	"testing"
)

func TestCasesPage(t *testing.T) {
	root := startOrder(t, orderCases)
	expect(t, root, "g1", exitPass, "2件。確認用のページ: "+root)
	page, err := os.ReadFile(root + "/.work/T-1/" + casesPage)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"状態が APPLIED の注文: 1件",
		"通知が&lt;b&gt;1件&lt;/b&gt;届く", // 値をHTMLとして扱わない
		"<tr><td>orders</td><td>U</td><td>IT-01 </td></tr>",
		"<td>404 ORDER_NOT_FOUND</td><td>IT-02 </td>",
		"省略（下記）",
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("ページに %q がありません:\n%s", want, page)
		}
	}
}

func TestMissingCases(t *testing.T) {
	for name, tc := range map[string]struct{ old, new, want string }{
		"エラーのケースがない":  {"404 ORDER_NOT_FOUND", "404", "エラー 404 ORDER_NOT_FOUND（注文がない）: response で確かめるケースも"},
		"ステータスコードが違う": {"404 ORDER_NOT_FOUND", "400 ORDER_NOT_FOUND", "エラー 404 ORDER_NOT_FOUND"},
		"操作のケースがない":   {"operations: RU", "operations: CRU", "C orders: 確かめるケースがありません"},
		"宣言していない操作":   {"R orders、U", "R orders、D order_items、U", "IT-01: D order_items は tables に書かれていません"},
	} {
		t.Run(name, func(t *testing.T) { rejectOrder(t, tc.old, tc.new, tc.want) })
	}
}
