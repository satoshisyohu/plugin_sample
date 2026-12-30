package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	reviewFile  = "review.json"
	changesFile = "changes.diff"

	severityHigh = "high" // 直すまで先に進めない指摘
	severityLow  = "low"
)

// reviewAspects は、通常版のレビューで必ず確かめる観点。agents/code-reviewer.md の表と揃える。
var reviewAspects = []string{"design", "claims", "rules", "tests", "responsibility"}

// review は、レビューの担当が書く結果。
type review struct {
	// Checked は、観点ごとに確かめた内容。指摘がない場合に、見ていないのか、問題がないのかを区別する。
	Checked []struct {
		Aspect string `json:"aspect"`
		Basis  string `json:"basis"`
	} `json:"checked"`
	Findings []finding `json:"findings"`
}

type finding struct {
	Severity   string `json:"severity"`
	Aspect     string `json:"aspect"`
	File       string `json:"file"`
	Quote      string `json:"quote"` // 問題のある行の写し。実在しないコードへの指摘を見つけるために求める
	Rule       string `json:"rule"`  // 根拠のルールID。なければ空
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
}

// reviewRecord は、誤った指摘の多さなどを後から調べるために、実行の記録に残す。
type reviewRecord struct {
	High    int    `json:"high"`
	Low     int    `json:"low"`
	Skipped string `json:"skipped,omitempty"` // 省略した理由
}

// prepareReview は、確かめた内容の差分を、レビューの担当が読むファイルに書く。
func prepareReview(root, workDir, tree string, config *Config, state *State) error {
	args := append([]string{"diff", "--no-color", "--no-ext-diff", state.BaseCommit, tree, "--"}, countedPaths(config)...)
	diff, err := git(root, args...)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(workDir, "gates", changesFile), []byte(diff), 0o644)
}

// removeReview は、直す前の内容へのレビューで合格するのを防ぐ。
func removeReview(workDir string) error {
	if err := os.Remove(filepath.Join(workDir, reviewFile)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// reviewChecks（G4）は、レビューの結果が形式どおりで、重大な指摘がないことを検証する。
// 指摘の内容が正しいかどうかは判定できないため、利用者の判断で省略できる（-skip）。
func reviewChecks(root, workDir string, config *Config, state *State) []Check {
	tree, err := recordTree(root)
	if err != nil {
		return []Check{newCheck("レビューした内容", err)}
	}
	same := compareTrees(root, state.VerifiedTree, tree, "レビューした内容", "G3の後で内容が変わっています。G3からやり直してください",
		map[string]string{"A": "追加", "D": "削除"})
	if !same.Passed {
		return []Check{same}
	}
	r, err := loadReview(workDir)
	if err == nil {
		err = r.validate(root, config, state.procedure().aspects)
	}
	if err != nil {
		return []Check{same, newCheck("レビューの形式", err)}
	}

	var high, low []string
	for _, f := range r.Findings {
		if f.Severity == severityHigh {
			high = append(high, f.describe(root))
		} else {
			low = append(low, f.describe(root))
		}
	}
	result := newCheck("重大な指摘", listError("直すか、利用者の判断で省略してください", high))
	result.Review = &reviewRecord{High: len(high), Low: len(low)}
	if len(low) > 0 {
		result.Detail = strings.TrimSpace(result.Detail + fmt.Sprintf("\n軽微な指摘 %d件%s", len(low), orNone(low)))
	}
	return []Check{same, newCheck("レビューの形式", nil), result}
}

func skippedReview(reason string) Check {
	return Check{Name: "レビューの省略", Passed: true, Detail: "理由: " + reason, Review: &reviewRecord{Skipped: reason}}
}

func loadReview(workDir string) (*review, error) {
	f, err := os.Open(filepath.Join(workDir, reviewFile))
	if err != nil {
		return nil, fmt.Errorf("レビューの結果を読めません: %w", err)
	}
	defer f.Close()
	var r review
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s を読み込めません: %w", reviewFile, err)
	}
	return &r, nil
}

func (r *review) validate(root string, config *Config, required []string) error {
	known, _, err := knownRuleIDs(root, config)
	if err != nil {
		return err
	}
	aspects := map[string]bool{}
	for _, a := range required {
		aspects[a] = true
	}

	var problems []string
	checked := map[string]bool{}
	for _, c := range r.Checked {
		if !aspects[c.Aspect] {
			problems = append(problems, fmt.Sprintf("checked: 観点が正しくありません: %q", c.Aspect))
		}
		checked[c.Aspect] = strings.TrimSpace(c.Basis) != ""
	}
	for _, a := range required {
		if !checked[a] {
			problems = append(problems, "checked: "+a+" で確かめた内容がありません")
		}
	}
	if r.Findings == nil {
		problems = append(problems, "findings がありません。指摘がなければ空の配列にしてください")
	}
	for i, f := range r.Findings {
		if problem := f.invalid(root, aspects, known); problem != "" {
			problems = append(problems, fmt.Sprintf("findings[%d]: %s", i, problem))
		}
	}
	return listError(reviewFile+" に不備があります。レビューの担当に直させてください", problems)
}

// invalid は、指摘の不備を返す。引用と実在するルールを求め、思い込みによる指摘を減らす。
func (f finding) invalid(root string, aspects, known map[string]bool) string {
	switch {
	case f.Severity != severityHigh && f.Severity != severityLow:
		return fmt.Sprintf("severity は high か low にしてください: %q", f.Severity)
	case !aspects[f.Aspect]:
		return fmt.Sprintf("観点が正しくありません: %q", f.Aspect)
	case strings.TrimSpace(f.Problem) == "" || strings.TrimSpace(f.Suggestion) == "":
		return "problem と suggestion を書いてください"
	case f.Rule != "" && !known[f.Rule]:
		return "共通ルールにもリポジトリの規約にもないIDです: " + f.Rule
	case f.line(root) == 0:
		return fmt.Sprintf("引用した行がファイルにありません: %s: %q", f.File, f.Quote)
	}
	return ""
}

// line は、引用した行の番号を返す。見つからなければ0を返す。
func (f finding) line(root string) int {
	quote := strings.TrimSpace(f.Quote)
	if quote == "" || !filepath.IsLocal(f.File) {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(root, f.File))
	if err != nil {
		return 0
	}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, quote) {
			return i + 1
		}
	}
	return 0
}

func (f finding) describe(root string) string {
	rule := ""
	if f.Rule != "" {
		rule = "（" + f.Rule + "）"
	}
	return fmt.Sprintf("%s:%d%s: %s → %s", f.File, f.line(root), rule, f.Problem, f.Suggestion)
}
