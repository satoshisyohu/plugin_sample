package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// casesPage は、ケース表を、承認のときに読みやすくしたページ。
const casesPage = "it-cases.html"

var (
	operationUse = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])([CRUD]{1,4})\s+([A-Za-z_][A-Za-z0-9_.]*)`)
	statusCode   = regexp.MustCompile(`\b[1-5]\d\d\b`)
	errorCode    = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)

	//go:embed cases.html.tmpl
	casesTemplate string
)

// coverage は、表の1行（エラーの条件や、テーブルの操作）と、それを確かめるケースのID。
type coverage struct {
	Label, Kind string
	IDs         []string
	Omitted     bool
}

func (c coverage) Missing() bool { return len(c.IDs) == 0 && !c.Omitted }

// operationCoverage は、テーブルの操作ごとに、確かめるケースを探す。
func (c itCases) operationCoverage() (rows []coverage, undeclared []string) {
	used := map[string][]string{} // 「U orders」→ ケースのID
	for _, tc := range c.Cases {
		for _, m := range operationUse.FindAllStringSubmatch(tc.CRUD, -1) {
			for _, op := range m[1] {
				key := string(op) + " " + m[2]
				if !slices.Contains(used[key], tc.ID) {
					used[key] = append(used[key], tc.ID)
				}
			}
		}
	}
	for _, t := range c.Tables {
		for _, op := range t.Operations {
			key := string(op) + " " + t.Name
			rows = append(rows, coverage{Label: t.Name, Kind: string(op), IDs: used[key]})
			delete(used, key)
		}
	}
	for key, ids := range used {
		undeclared = append(undeclared, fmt.Sprintf("%s: %s は tables に書かれていません", ids[0], key))
	}
	return rows, sorted(undeclared)
}

// errorCoverage は、設計書の「エラー」の行ごとに、同じステータスコードと errorCode を確かめるケースを探す。
func (c itCases) errorCoverage(d design) []coverage {
	var rows []coverage
	for _, row := range tableRows(d["エラー"]) {
		if len(row) < 2 {
			continue
		}
		status := statusCode.FindString(row[1])
		codes := errorCode.FindAllString(strings.Join(row[2:], " "), -1)
		if status == "" {
			continue
		}
		covers := func(text string) bool {
			for _, code := range codes {
				if !slices.Contains(errorCode.FindAllString(text, -1), code) {
					return false
				}
			}
			return slices.Contains(statusCode.FindAllString(text, -1), status)
		}
		r := coverage{Label: row[0], Kind: strings.Join(append([]string{status}, codes...), " ")}
		for _, tc := range c.Cases {
			if covers(tc.Response) {
				r.IDs = append(r.IDs, tc.ID)
			}
		}
		r.Omitted = slices.ContainsFunc(c.Omitted, func(o omission) bool { return covers(o.Behavior) })
		rows = append(rows, r)
	}
	return rows
}

// caseChecks は、ケース表の形式と漏れを確かめ、承認のときに見るページを作る。
func caseChecks(workDir string, d design) []Check {
	const format, missing = "結合テストのケース表", "結合テストの漏れ"
	c, err := loadCases(workDir)
	if err != nil {
		return []Check{newCheck(format, err)}
	}
	crud, problems := c.operationCoverage()
	var failures []coverage
	if c.NotApplicable == "" {
		failures = c.errorCoverage(d)
	}
	for _, r := range crud {
		if r.Missing() {
			problems = append(problems, fmt.Sprintf("%s %s: 確かめるケースがありません。crud に「%s %s」と結果を書いてください", r.Kind, r.Label, r.Kind, r.Label))
		}
	}
	for _, r := range failures {
		if r.Missing() {
			problems = append(problems, fmt.Sprintf("エラー %s（%s）: response で確かめるケースも、omitted の記載もありません", r.Kind, r.Label))
		}
	}

	page := filepath.Join(workDir, casesPage)
	written := newCheck(format, writeCasesPage(page, map[string]any{
		"Task": filepath.Base(workDir), "Table": c, "CRUD": crud, "Errors": failures,
	}))
	if written.Passed {
		written.Detail = fmt.Sprintf("%d件。確認用のページ: %s", len(c.Cases), page)
	}
	return []Check{written, newCheck(missing, listError("設計と、結合テストのケース表が合いません", problems))}
}

func writeCasesPage(path string, data any) error {
	t, err := template.New("cases").Parse(casesTemplate)
	if err != nil {
		return err
	}
	var page bytes.Buffer
	if err := t.Execute(&page, data); err != nil {
		return err
	}
	return os.WriteFile(path, page.Bytes(), 0o644)
}
