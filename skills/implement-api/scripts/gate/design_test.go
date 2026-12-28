package main

import (
	"os"
	"strings"
	"testing"
)

const designFile = ".work/T-1/design.md"

func TestDesignProblems(t *testing.T) {
	const estimate = "| このPR | 100 | 200 | 300 |"
	for name, tc := range map[string]struct {
		old, new string
		want     string
	}{
		"節がない":         {"## エラー\n", "", "エラー: 節がありません"},
		"内容がない":        {"取り消せるようにする", "", "目的: 内容がありません"},
		"見出しだけの表":      {"| A | 入口 |", "| | |", "変更するクラス: 内容がありません"},
		"記入欄が残っている":    {"取り消せるようにする", "<誰が、何のために使うか>", "目的: ひな形の記入欄が残っています: <誰が、何のために使うか>"},
		"表題の記入欄":       {"# 機能", "# <機能名>", "表題: ひな形の記入欄"},
		"必要な行がない":      {"| リクエスト | なし |\n", "", "API: 「リクエスト」が書かれていません"},
		"行が空欄":         {"| 既存の呼び出し元への影響 | なし |", "| 既存の呼び出し元への影響 | |", "API: 「既存の呼び出し元への影響」が書かれていません"},
		"失敗したときの扱いがない": {"| イベントが失われた場合 | なし |\n", "", "処理の流れ: 「イベントが失われた場合」が書かれていません"},
		"認可の行がない":      {"対象外: 認証のないサンプルのため", "あとで決める", "認可: 「呼び出せる人」が書かれていません"},
		"結合テストが未記入":    {"対象外: 画面のない変更のため", "あとで書く", "結合テストが書かれていません"},
		"理由のない対象外":     {"対象外: 画面のない変更のため", "対象外:", "結合テストが書かれていません"},
		"結合テストのIDの形式":  {"対象外: 画面のない変更のため", "| IT-1 | a |", "IT-01 の形式"},
		"結合テストのIDの重複":  {"対象外: 画面のない変更のため", "| IT-01 | a |\n| IT-01 | b |", "重複しています"},
		"見込みがない":       {estimate, "", "見込みの行数の表がありません"},
		"見込みが数字でない":    {estimate, "| このPR | 100〜200 | 200 | 300 |", "行数を1つの数字で書いてください"},
		"合計が違う":        {estimate, "| このPR | 100 | 200 | 200 |", "和（300行）と違います"},
		"上限を超える":       {estimate, "| このPR | 201 | 500 | 701 |", "701行（テスト以外 201行、テスト 500行）、上限 700行。PRを分けてください"},
		"テストなしの上限を超える": {estimate, "| このPR | 401 | 0 | 401 |", "上限 400行"},
		"存在しないルール":     {"CM-01、", "CM-99、", "リポジトリの規約にもないIDです:\n- CM-99"},
		"範囲の一部が存在しない":  {"CM-14〜16", "CM-14〜CM-99", "- CM-98"},
		"知らない種類のルール":   {"CM-01、", "ZZ-01、", "- ZZ-01"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			text := strings.Replace(validDesign, "INTEGRATION", "対象外: 画面のない変更のため", 1)
			if !strings.Contains(text, tc.old) {
				t.Fatalf("置き換える記述がありません: %s", tc.old)
			}
			expect(t, root, "g0", exitPass, "")
			write(t, root, designFile, strings.Replace(text, tc.old, tc.new, 1))
			expect(t, root, "g1", exitFail, tc.want)
		})
	}
}

func TestDesignIsAccepted(t *testing.T) {
	for name, change := range map[string][2]string{
		"上限超過の理由":     {"| このPR | 100 | 200 | 300 |", "| このPR | 約300行 | 500 | 800 |\n\n上限超過: 一覧の移行を分けられないため"},
		"コードの中の山かっこ":  {"更新する", "`Optional<申込み>` を返す\n\n```java\n// <申込み>\n## 見出しではない\n```"},
		"リポジトリの規約のID": {"CM-01、", "A-01、"},
		"承認の後に書く節":    {"## 決定事項\n\nなし", "## 決定事項\n\n<承認の後に書く>"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			write(t, root, "docs/detail.md", "| A-01 | 規約の詳細 |")
			expect(t, root, "g0", exitPass, "")
			text := strings.Replace(validDesign, "INTEGRATION", "対象外: 画面のない変更のため", 1)
			write(t, root, designFile, strings.Replace(text, change[0], change[1], 1))
			expect(t, root, "g1", exitPass, "")
		})
	}
}

// ひな形の記入欄を、判定が見落とさないことを確かめる。
func TestTemplateIsNotAccepted(t *testing.T) {
	template, err := os.ReadFile("../../assets/design.template.md")
	if err != nil {
		t.Fatal(err)
	}
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	write(t, root, designFile, string(template))
	for _, name := range append([]string{"表題"}, requiredSections...) {
		expect(t, root, "g1", exitFail, "- "+name+": ")
		expect(t, root, "reset", exitPass, "")
	}
}

func TestDesignIsRequired(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	if err := os.RemoveAll(root + "/" + designFile); err != nil {
		t.Fatal(err)
	}
	expect(t, root, "g1", exitFail, "設計書を読めません")
}

func TestApprovalIsRequired(t *testing.T) {
	root := newProject(t)
	expect(t, root, "approve", exitError, "先に g0")
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "approve", exitError, "g1 に合格していない")
	expect(t, root, "g1", exitPass, "")
	expect(t, root, "g2", exitError, "設計がまだ承認されていません")

	edit := func(old, new string) {
		t.Helper()
		data, err := os.ReadFile(root + "/" + designFile)
		if err != nil {
			t.Fatal(err)
		}
		write(t, root, designFile, strings.Replace(string(data), old, new, 1))
	}
	edit("## 決定事項\n\nなし", "## 決定事項\n\n<承認の後に書く>")
	expect(t, root, "approve", exitFail, "「決定事項」に書いてください")
	edit("<承認の後に書く>", "取消理由は保存しない")
	expect(t, root, "approve", exitPass, "[OK] approve: 承認の記録")
	addFailingTest(t, root)
	expect(t, root, "g2", exitPass, "[OK] g2: 承認した設計")

	edit("分岐", "分岐と境界値") // テスト観点は、承認の後に足してよい
	setResult(t, root, "NewTest", "")
	expect(t, root, "g3", exitPass, "")

	edit("| 正常時のレスポンス | 200 |", "| 正常時のレスポンス | 201 |")
	expect(t, root, "g3", exitFail, "次の節が変わっています。元に戻すか、利用者の承認を得て approve を実行してください:\n- API（変更）")
	expect(t, root, "approve", exitPass, "前回の承認からの変更: \n- API（変更）")
	expect(t, root, "g3", exitError, "g2 に合格していない") // 古い設計での合格は使えない
}
