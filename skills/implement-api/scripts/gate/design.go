package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// referencesDir は、プラグインの共通ルールの場所。go run -C でこのフォルダを指定して実行するため、相対パスで届く。
const referencesDir = "../../references"

const (
	apiSection           = "API"
	authorizationSection = "認可"
	flowSection          = "処理の流れ"
	codeSection          = "変更するコード"
	rulesSection         = "適用するルール"
	splitSection         = "MRの分け方"
	decisionsSection     = "決定事項"
)

// requiredSections は、承認を得る前に埋まっている必要がある節。決定事項は、承認の後に書く。
var requiredSections = []string{"目的", causeSection, apiSection, authorizationSection, flowSection, "エラー", codeSection,
	rulesSection, "テスト観点", splitSection}

// approvedSections は、承認の後に変えるなら、もう一度承認が必要な節。
var approvedSections = []string{causeSection, apiSection, authorizationSection, flowSection, "エラー", splitSection}

// requiredRows は、表の1列目に必要な項目。
var requiredRows = map[string][]string{
	apiSection:           {"メソッドとパス", "リクエスト", "正常時のレスポンス", "既存の呼び出し元への影響"},
	authorizationSection: {"呼び出せる人", "操作できるデータの範囲", "確かめる場所と方法", "範囲の外を指定した場合"},
	flowSection:          {"トランザクションの範囲", "外部サービスの呼び出しに失敗した場合", "イベントが失われた場合", "ファイルの扱い"},
}

var (
	fencedCode     = regexp.MustCompile("(?s)```.*?```")
	inlineCode     = regexp.MustCompile("`[^`\n]*`")
	placeholder    = regexp.MustCompile(`<[^<>\n]*[\p{Hiragana}\p{Katakana}\p{Han}][^<>\n]*>`) // ひな形の記入欄
	tableSeparator = regexp.MustCompile(`^\|[\s:|-]+\|?$`)
	notApplicable  = regexp.MustCompile(`(?m)^対象外[:：]\s*\S`)
	overLimit      = regexp.MustCompile(`(?m)^上限超過[:：]\s*\S`)
	lineCount      = regexp.MustCompile(`^約?\s*(\d+)\s*行?$`)
	ruleID         = regexp.MustCompile(`\b([A-Z]{1,5})-(\d{2,3})(?:\s*[〜～~]\s*(?:[A-Z]{1,5}-)?(\d{2,3}))?\b`)
)

// design は、設計書の節の名前と本文。
type design map[string]string

func loadDesign(workDir string) (design, error) {
	data, err := os.ReadFile(filepath.Join(workDir, "design.md"))
	if err != nil {
		return nil, fmt.Errorf("設計書を読めません: %w", err)
	}
	d := design{}
	title, inCode := "表題", false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
		}
		if name, ok := strings.CutPrefix(line, "## "); ok && !inCode {
			title = strings.TrimSpace(name)
			d[title] += "" // 本文がない節も、あることを記録する
			continue
		}
		d[title] += line + "\n"
	}
	return d, nil
}

// designChecks（G1）は、設計書が、承認を求められるところまで埋まっているかを検証する。
func designChecks(root, workDir string, config *Config, state *State) []Check {
	d, err := loadDesign(workDir)
	if err != nil {
		return []Check{newCheck("設計書", err)}
	}
	checks := []Check{newCheck("必須項目", d.checkRequired(state.procedure()))}
	checks = append(checks, newCheck(causeSection, d.checkCause(root, state.BaseCommit)))
	if state.Small {
		checks = append(checks, newCheck("軽量版の条件", d.checkSmallConditions()))
	} else {
		checks = append(checks, newCheck("見込みの行数", d.checkEstimate()))
	}
	checks = append(checks, newCheck("ルールID", d.checkRuleIDs(root, config)))
	return append(checks, caseChecks(workDir, d)...)
}

func (d design) checkRequired(p procedure) error {
	var problems []string
	for name, body := range d {
		if name == decisionsSection {
			continue
		}
		for _, p := range placeholder.FindAllString(withoutCode(body), -1) {
			problems = append(problems, fmt.Sprintf("%s: ひな形の記入欄が残っています: %s", name, p))
		}
	}
	for _, name := range p.required {
		body, ok := d[name]
		switch rows := p.rows[name]; {
		case !ok:
			problems = append(problems, name+": 節がありません")
		case !hasContent(body):
			problems = append(problems, name+": 内容がありません")
		case !notApplicable.MatchString(body):
			for _, row := range missingRows(body, rows) {
				problems = append(problems, fmt.Sprintf("%s: 「%s」が書かれていません", name, row))
			}
		}
	}
	return listError("設計書に不足があります", sorted(problems))
}

// checkEstimate は、上限を超えるMRを、作る前に見つける。
func (d design) checkEstimate() error {
	var problems []string
	found := false
	for _, row := range tableRows(d[splitSection]) {
		if len(row) < 4 {
			continue
		}
		found = true
		var n [3]int
		for i, cell := range row[1:4] {
			m := lineCount.FindStringSubmatch(cell)
			if m == nil {
				problems = append(problems, fmt.Sprintf("%s: 行数を1つの数字で書いてください: %q", row[0], cell))
				break
			}
			n[i], _ = strconv.Atoi(m[1])
			if i < 2 {
				continue
			}
			size := changeSize{others: n[0], tests: n[1]}
			if n[2] != size.total() {
				problems = append(problems, fmt.Sprintf("%s: 合計が、本体とテストの和（%d行）と違います", row[0], size.total()))
			}
			if size.total() > size.limit() && !overLimit.MatchString(d[splitSection]) {
				problems = append(problems, fmt.Sprintf("%s: %s。PRを分けてください。分けられない場合は「上限超過: 理由」と書き、承認を得てください", row[0], size))
			}
		}
	}
	if !found {
		problems = append(problems, "見込みの行数の表がありません")
	}
	return listError("「"+splitSection+"」に不備があります", problems)
}

// checkRuleIDs は、存在しないルールを根拠にした設計を見つける。
func (d design) checkRuleIDs(root string, config *Config) error {
	known, prefixes, err := knownRuleIDs(root, config)
	if err != nil {
		return err
	}
	var unknown []string
	seen := map[string]bool{}
	for _, line := range strings.Split(d[rulesSection], "\n") {
		lead := leadOf(line)
		for _, m := range ruleID.FindAllStringSubmatchIndex(line, -1) {
			ids := expandRuleIDs(line[m[0]:m[1]])
			prefix := line[m[2]:m[3]]
			// 説明の中の SHA-256 のような語を、ルールと間違えない。
			if !prefixes[prefix] && m[0] >= len(lead) {
				continue
			}
			for _, id := range ids {
				if !known[id] && !seen[id] {
					seen[id] = true
					unknown = append(unknown, id)
				}
			}
		}
	}
	return listError("共通ルールにもリポジトリの規約にもないIDです", sorted(unknown))
}

// leadOf は、表の1列目か、箇条書きの「：」までを返す。ルールのIDを書く場所にあたる。
func leadOf(line string) string {
	start := len(line) - len(strings.TrimLeft(line, "| "))
	return line[:start+max(0, strings.IndexAny(line[start:], ":：|"))]
}

// knownRuleIDs は、共通ルールと、規約の文書（同じフォルダの詳細を含む）に書かれたIDを集める。
func knownRuleIDs(root string, config *Config) (known, prefixes map[string]bool, err error) {
	var files []string
	for _, p := range config.language().ruleFiles {
		matched, err := filepath.Glob(p)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, matched...)
	}
	if len(files) == 0 {
		return nil, nil, errors.New("プラグインの共通ルールが見つかりません。go run の -C に、ゲートのフォルダを指定してください")
	}
	for _, p := range config.rulePaths() {
		path := filepath.Join(root, p)
		siblings, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.md"))
		if err != nil {
			return nil, nil, err
		}
		files = append(append(files, path), siblings...)
	}
	known, prefixes = map[string]bool{}, map[string]bool{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		for _, m := range ruleID.FindAllString(string(data), -1) {
			for _, id := range expandRuleIDs(m) {
				known[id] = true
				prefixes[id[:strings.LastIndex(id, "-")]] = true
			}
		}
	}
	return known, prefixes, nil
}

// expandRuleIDs は、「CM-14〜16」のような範囲を、1つずつのIDに分ける。
func expandRuleIDs(text string) []string {
	m := ruleID.FindStringSubmatch(text)
	first, _ := strconv.Atoi(m[2])
	last := first
	if m[3] != "" {
		last, _ = strconv.Atoi(m[3])
	}
	ids := []string{m[1] + "-" + m[2]}
	for n := first + 1; n <= last; n++ {
		ids = append(ids, fmt.Sprintf("%s-%0*d", m[1], len(m[2]), n))
	}
	return ids
}

// approve は、利用者が承認した設計書の内容を記録する。
func approve(root, workDir string, config *Config, state *State) ([]Check, error) {
	checks := designChecks(root, workDir, config, state)
	if !allPassed(checks) {
		return checks, nil
	}
	d, err := loadDesign(workDir)
	if err != nil {
		return nil, err
	}
	var decisionsErr error
	if body := d[decisionsSection]; !hasContent(body) || placeholder.MatchString(withoutCode(body)) {
		decisionsErr = errors.New("利用者が決めたことを「" + decisionsSection + "」に書いてください。なければ「なし」と書きます")
	}
	checks = append(checks, newCheck(decisionsSection, decisionsErr))
	if decisionsErr != nil {
		return checks, nil
	}
	now, err := approvedHashes(workDir, d, state)
	if err != nil {
		return nil, err
	}
	record := Check{Name: "承認の記録", Passed: true}
	if state.ApprovedDesign != nil {
		changed := diffSnapshot(state.ApprovedDesign, now)
		record.Detail = "前回の承認からの変更: " + orNone(changed)
		if len(changed) > 0 {
			state.cancelAfter("g1") // 古い設計での合格は使えない
		}
	}
	state.ApprovedDesign, state.Unapproved, state.Untested = now, false, ""
	if m := untestedReason.FindStringSubmatch(d[decisionsSection]); m != nil {
		state.Untested = m[1]
		record.Detail = strings.TrimSpace(record.Detail + "\nテストなしで変える理由: " + m[1])
	}
	return append(checks, record), nil
}

// checkApproval は、承認された内容のまま作業が進んでいるかを確かめる。
func checkApproval(workDir string, state *State) Check {
	const name = "承認した設計"
	d, err := loadDesign(workDir)
	if err != nil {
		return newCheck(name, err)
	}
	now, err := approvedHashes(workDir, d, state)
	if err != nil {
		return newCheck(name, err)
	}
	message := "承認の後に、設計の次の部分が変わっています。元に戻すか、利用者の承認を得て approve を実行してください"
	if state.Unapproved {
		message = "G1の後に、設計の次の部分が変わっています。元に戻すか、G1からやり直してください"
	}
	return newCheck(name, listError(message, diffSnapshot(state.ApprovedDesign, now)))
}

func approvedHashes(workDir string, d design, state *State) (map[string]string, error) {
	cases, err := os.ReadFile(filepath.Join(workDir, casesFile))
	if err != nil {
		return nil, fmt.Errorf("結合テストのケース表を読めません: %w", err)
	}
	hashes := map[string]string{}
	record := func(name, text string) {
		sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
		hashes[name] = hex.EncodeToString(sum[:])
	}
	for _, name := range state.procedure().approved {
		record(name, d[name])
	}
	record(casesFile, string(cases))
	return hashes, nil
}

func withoutCode(text string) string {
	return inlineCode.ReplaceAllString(fencedCode.ReplaceAllString(text, ""), "")
}

// hasContent は、見出しと、空欄だけの表を除いて、内容があるかどうかを返す。
func hasContent(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "|") && !strings.HasPrefix(line, "#") {
			return true
		}
	}
	for _, row := range tableRows(body) {
		if strings.Join(row, "") != "" {
			return true
		}
	}
	return false
}

func missingRows(body string, names []string) []string {
	written := map[string]bool{}
	for _, row := range tableRows(body) {
		if len(row) > 1 && row[1] != "" {
			written[row[0]] = true
		}
	}
	var missing []string
	for _, name := range names {
		if !written[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

// tableRows は、見出しの行を除いた表の行を返す。
func tableRows(body string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		if tableSeparator.MatchString(line) && strings.Contains(line, "-") {
			if len(rows) > 0 {
				rows = rows[:len(rows)-1] // 区切りの直前は見出し
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	return rows
}
