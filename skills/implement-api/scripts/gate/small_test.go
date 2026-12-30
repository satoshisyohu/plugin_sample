package main

import (
	"os"
	"strings"
	"testing"
)

const smallDesign = `# 項目の追加

## 目的

申込日を表示する

## 不具合の原因

なし

## 軽量版の条件

| 条件 | 当てはまるか |
|---|---|
| 新しいAPIの追加 | なし |
| 認可、トランザクション、状態の遷移の変更 | なし。取得だけを変える |
| 外部サービスの呼び出し、イベントの追加 | なし |
| 互換性を壊す変更 | なし |

## 変更内容

| 項目 | 内容 |
|---|---|
| 変わる動作 | 応答に appliedAt を加える |
| 変えるクラスとメソッド | A |
| DBの変更 | なし |
| 既存の呼び出し元への影響 | なし |

## エラー

なし

## テスト観点

変換

## 決定事項

なし
`

func smallGate(t *testing.T, root string, code int, want string) {
	t.Helper()
	if got, out := gate(root, "-small", "g0", "T-1"); got != code || !strings.Contains(out, want) {
		t.Fatalf("終了コード %d、期待値 %d\n%s", got, code, out)
	}
}

// startSmall は、軽量版で、G2に合格するまで進める。
func startSmall(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	write(t, root, designFile, smallDesign)
	smallGate(t, root, exitPass, "")
	expect(t, root, "g1", exitPass, "[OK] g1: 軽量版の条件")
	expect(t, root, "approve", exitPass, "")
	addFailingTest(t, root)
	expect(t, root, "g2", exitPass, "")
	setResult(t, root, "NewTest", "")
	return root
}

func TestSmallChange(t *testing.T) {
	root := startSmall(t)
	write(t, root, "src/main/java/A.java", strings.Repeat("x\n", maxSmallLines-1)) // 元の1行の削除も数える
	write(t, root, "src/main/java/a.md", strings.Repeat("x\n", 50))
	expect(t, root, "g3", exitPass, "テスト以外 100行、上限 100行")

	const checked = `{"checked": [{"aspect": "design", "basis": "a"}, {"aspect": "rules", "basis": "b"}%s], "findings": []}`
	write(t, root, reviewPathT1, strings.Replace(checked, "%s", "", 1))
	expect(t, root, "g4", exitFail, "tests で確かめた内容がありません")
	write(t, root, reviewPathT1, strings.Replace(checked, "%s", `, {"aspect": "tests", "basis": "c"}`, 1))
	expect(t, root, "g4", exitPass, "")
	commit(t, root)
	expect(t, root, "g5", exitPass, "")
}

// 承認を待たない設定では、G1に合格すればG2に進める。承認していないことは、G5まで残す。
func TestSmallChangeWithoutApproval(t *testing.T) {
	root := newProject(t)
	setApproval(t, root, "after")
	write(t, root, designFile, smallDesign)
	smallGate(t, root, exitPass, "")
	expect(t, root, "g1", exitPass, "承認を待たない設定のため、G2に進めます")
	addFailingTest(t, root)
	expect(t, root, "g2", exitPass, "")
	setResult(t, root, "NewTest", "")

	write(t, root, designFile, strings.Replace(smallDesign, "応答に appliedAt を加える", "応答に updatedAt を加える", 1))
	expect(t, root, "g3", exitFail, "G1からやり直してください:\n- 変更内容")
	expect(t, root, "g1", exitPass, "G2に進めます")
	expect(t, root, "g3", exitError, "g2 に合格していない")
	expect(t, root, "g2", exitPass, "")
	write(t, root, "src/main/java/A.java", "class A { int b; }")
	expect(t, root, "g3", exitPass, "")
	if code, out := gate(root, "-skip", "確認のため", "g4", "T-1"); code != exitPass {
		t.Fatal(out)
	}
	commit(t, root)
	expect(t, root, "g5", exitPass, "利用者は、設計を実装の前に承認していません")

	// 後から承認されたら、承認していないという表示を消す。
	expect(t, root, "approve", exitPass, "前回の承認からの変更: なし")
	expect(t, root, "g1", exitPass, "承認された設計から変わっていません")
}

func TestApprovalIsStillNeeded(t *testing.T) {
	t.Run("設定がない", func(t *testing.T) {
		root := newProject(t)
		write(t, root, designFile, smallDesign)
		smallGate(t, root, exitPass, "")
		expect(t, root, "g1", exitPass, "")
		expect(t, root, "g2", exitError, "設計がまだ承認されていません")
	})
	t.Run("通常版", func(t *testing.T) {
		root := newProject(t)
		setApproval(t, root, "after")
		expect(t, root, "g0", exitPass, "")
		expect(t, root, "g1", exitPass, "")
		expect(t, root, "g2", exitError, "設計がまだ承認されていません")
	})
	t.Run("軽量版から通常版に切り替えた", func(t *testing.T) {
		root := newProject(t)
		setApproval(t, root, "after")
		write(t, root, designFile, smallDesign)
		smallGate(t, root, exitPass, "")
		expect(t, root, "g1", exitPass, "G2に進めます")
		expect(t, root, "g0", exitPass, "")
		write(t, root, designFile, validDesign)
		expect(t, root, "g1", exitPass, "")
		expect(t, root, "g2", exitError, "設計がまだ承認されていません")
	})
	t.Run("設定の値の誤り", func(t *testing.T) {
		root := newProject(t)
		setApproval(t, root, "never")
		smallGate(t, root, exitFail, "smallChangeApproval には before か after")
	})
}

func setApproval(t *testing.T, root, value string) {
	t.Helper()
	write(t, root, configPath, strings.Replace(validConfig, `"testResults"`, `"smallChangeApproval": "`+value+`", "testResults"`, 1))
	commit(t, root)
	gitRun(t, root, "branch", "-f", "base")
}

func TestGrownChangeMovesToFullProcedure(t *testing.T) {
	root := startSmall(t)
	write(t, root, "src/main/java/A.java", strings.Repeat("x\n", maxSmallLines))
	expect(t, root, "g3", exitFail, "テスト以外 101行、上限 100行\n変更が大きいため、通常版に切り替えてください")

	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g1", exitFail, "API: 節がありません")
	write(t, root, designFile, validDesign)
	expect(t, root, "g1", exitPass, "")
	expect(t, root, "g2", exitError, "設計がまだ承認されていません")
	expect(t, root, "approve", exitPass, "")
	expect(t, root, "g2", exitPass, "") // 書いたテストは、そのまま使える
	expect(t, root, "g3", exitPass, "")
	smallGate(t, root, exitError, "軽量版に変えられません")
}

func TestSmallDesignProblems(t *testing.T) {
	for name, tc := range map[string][3]string{
		"条件に当てはまる":   {"| 新しいAPIの追加 | なし |", "| 新しいAPIの追加 | GET /b |", "軽量版では扱えない変更です。通常版に切り替えてください:\n- 新しいAPIの追加: GET /b"},
		"条件が書かれていない": {"| 互換性を壊す変更 | なし |\n", "", "軽量版の条件: 「互換性を壊す変更」が書かれていません"},
		"変更内容の書き忘れ":  {"| DBの変更 | なし |\n", "", "変更内容: 「DBの変更」が書かれていません"},
		"テスト観点がない":   {"変換", "", "テスト観点: 内容がありません"},
		"記入欄が残っている":  {"申込日を表示する", "<何のために変えるか>", "目的: ひな形の記入欄"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			write(t, root, designFile, strings.Replace(smallDesign, tc[0], tc[1], 1))
			smallGate(t, root, exitPass, "")
			expect(t, root, "g1", exitFail, tc[2])
		})
	}
}

func TestSmallTemplate(t *testing.T) {
	template, err := os.ReadFile("../../../small-change/assets/design.template.md")
	if err != nil {
		t.Fatal(err)
	}
	root := newProject(t)
	smallGate(t, root, exitPass, "")
	write(t, root, designFile, string(template))
	for _, name := range smallProcedure.required {
		expect(t, root, "g1", exitFail, "- "+name+": ")
		expect(t, root, "reset", exitPass, "")
	}
}

func TestSmallIsOnlyForPreflight(t *testing.T) {
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	if code, out := gate(root, "-small", "g1", "T-1"); code != exitError || !strings.Contains(out, "g0 だけ") {
		t.Errorf("%d %s", code, out)
	}
}
