package main

import (
	"fmt"
	"slices"
	"strings"
)

const (
	// maxSmallLines は、軽量版で変えられる本体の行数（追加と削除の合計）。
	maxSmallLines = 100

	conditionsSection = "軽量版の条件"
	changeSection     = "変更内容"
)

// procedure は、進め方（通常版と軽量版）ごとに違う、設計書とレビューの決まり。
type procedure struct {
	required []string            // 承認を得る前に埋まっている必要がある節
	approved []string            // 承認の後に変えるなら、もう一度承認が必要な節
	rows     map[string][]string // 表の1列目に必要な項目
	aspects  []string            // レビューで必ず確かめる観点
}

// smallConditions は、軽量版を使える条件。どれも「なし」でなければならない。
var smallConditions = []string{"新しいAPIの追加", "認可、トランザクション、状態の遷移の変更", "外部サービスの呼び出し、イベントの追加", "互換性を壊す変更"}

var (
	fullProcedure = procedure{requiredSections, approvedSections, requiredRows, reviewAspects}

	smallProcedure = procedure{
		required: []string{"目的", causeSection, conditionsSection, changeSection, "エラー", "テスト観点"},
		approved: []string{causeSection, conditionsSection, changeSection, "エラー"},
		rows: map[string][]string{
			conditionsSection: smallConditions,
			changeSection:     {"変わる動作", "変えるクラスとメソッド", "DBの変更", "既存の呼び出し元への影響"},
		},
		aspects: []string{"design", "rules", "tests"},
	}
)

func (s *State) procedure() procedure {
	if s.Small {
		return smallProcedure
	}
	return fullProcedure
}

// setSmall は、G0で進め方を決める。設計書の節が違うため、変えた場合は承認からやり直す。
func (s *State) setSmall(small bool) error {
	if small && !s.Small && s.ApprovedDesign != nil {
		return fmt.Errorf("通常版で承認した作業は、軽量版に変えられません")
	}
	if small != s.Small {
		s.ApprovedDesign, s.Unapproved = nil, false
	}
	s.Small = small
	return nil
}

// recordUnapproved は、承認を待たない設定のときに、G1に合格した設計を、作業の途中で変わらないよう記録する。
// 利用者が承認した内容のままなら、承認の記録を残す。
func recordUnapproved(workDir string, state *State) Check {
	const name = "承認なしの設計"
	d, err := loadDesign(workDir)
	if err != nil {
		return newCheck(name, err)
	}
	now, err := approvedHashes(workDir, d, state)
	if err != nil {
		return newCheck(name, err)
	}
	if state.ApprovedDesign == nil || len(diffSnapshot(state.ApprovedDesign, now)) > 0 {
		state.ApprovedDesign, state.Unapproved, state.Untested = now, true, ""
	}
	if !state.Unapproved {
		return Check{Name: name, Passed: true, Detail: "承認された設計から変わっていません"}
	}
	return Check{Name: name, Passed: true, Detail: "承認を待たない設定のため、G2に進めます。設計の要点は、最後の報告で利用者に見せてください"}
}

// checkSmallConditions は、軽量版の条件に当てはまらない変更を見つける。
func (d design) checkSmallConditions() error {
	var problems []string
	for _, row := range tableRows(d[conditionsSection]) {
		if len(row) > 1 && slices.Contains(smallConditions, row[0]) && row[1] != "" && !strings.HasPrefix(row[1], "なし") {
			problems = append(problems, row[0]+": "+row[1])
		}
	}
	return listError("軽量版では扱えない変更です。通常版に切り替えてください", problems)
}

// checkSmallSize は、作業の途中で大きくなった変更を見つける。
func checkSmallSize(root string, config *Config, state *State) Check {
	const name = "軽量版の行数"
	size, err := measureWorkingTree(root, state.BaseCommit, config)
	if err != nil {
		return newCheck(name, err)
	}
	c := Check{Name: name, Passed: size.others <= maxSmallLines, Lines: size.record(),
		Detail: fmt.Sprintf("テスト以外 %d行、上限 %d行", size.others, maxSmallLines)}
	if !c.Passed {
		c.Detail += "\n変更が大きいため、通常版に切り替えてください"
	}
	return c
}
