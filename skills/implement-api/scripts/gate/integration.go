package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const integrationHeading = "## 結合テスト"

var (
	integrationRow   = regexp.MustCompile(`(?m)^\|\s*(IT[^|]*?)\s*\|`)
	integrationID    = regexp.MustCompile(`^IT-(\d{2})$`)
	integrationNone  = regexp.MustCompile(`(?m)^対象外[:：]\s*\S`)
	notIdentifier    = regexp.MustCompile(`[^A-Za-z0-9]+`)
	nextSectionStart = regexp.MustCompile(`(?m)^## `)
)

// checkIntegrationTests は、設計書に書いた結合テストが、すべて実装されて実行されたかを確かめる。
// ほかの機能のテストと取り違えないよう、テスト名には task-id を含めた名前を求める。
func checkIntegrationTests(workDir, taskID string, results []testCase) Check {
	const name = "結合テストの対応"
	ids, err := designedIntegrationTests(filepath.Join(workDir, "design.md"))
	if err != nil {
		return newCheck(name, err)
	}

	prefix := notIdentifier.ReplaceAllString(taskID, "_") + "_IT"
	implemented := map[string]bool{}
	var problems []string
	pattern := regexp.MustCompile(`(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(prefix) + `(\d+)`)
	for _, r := range results {
		m := pattern.FindStringSubmatch(notIdentifier.ReplaceAllString(r.Name, "_"))
		if m == nil {
			continue
		}
		if r.Skipped != nil {
			problems = append(problems, r.String()+": 実行されていません")
			continue
		}
		implemented["IT-"+m[1]] = true
	}
	designed := map[string]bool{}
	for _, id := range ids {
		designed[id] = true
		if !implemented[id] {
			problems = append(problems, fmt.Sprintf("%s: 名前に %s を含むテストが実行されていません", id, prefix+strings.TrimPrefix(id, "IT-")))
		}
	}
	for id := range implemented {
		if !designed[id] {
			problems = append(problems, id+": 設計書にない結合テストです")
		}
	}
	check := newCheck(name, listError("設計書の結合テストと一致しません", problems))
	if check.Passed {
		check.Detail = fmt.Sprintf("設計書の結合テスト %d件", len(ids))
	}
	return check
}

// designedIntegrationTests は、設計書の「結合テスト」の表からIDを読み取る。
// 書き忘れと区別するため、結合テストが不要な場合は「対象外: 理由」と書いてもらう。
func designedIntegrationTests(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("設計書を読めません: %w", err)
	}
	_, section, found := strings.Cut("\n"+string(data), "\n"+integrationHeading)
	if !found {
		return nil, fmt.Errorf("設計書に「%s」の節がありません", integrationHeading)
	}
	if next := nextSectionStart.FindStringIndex(section); next != nil {
		section = section[:next[0]]
	}

	var ids, problems []string
	seen := map[string]bool{}
	for _, row := range integrationRow.FindAllStringSubmatch(section, -1) {
		id := row[1]
		switch {
		case !integrationID.MatchString(id):
			problems = append(problems, id+": IDは IT-01 の形式で書いてください")
		case seen[id]:
			problems = append(problems, id+": IDが重複しています")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if err := listError("設計書の結合テストに不備があります", problems); err != nil {
		return nil, err
	}
	if len(ids) == 0 && !integrationNone.MatchString(section) {
		return nil, errors.New("設計書に結合テストが書かれていません。不要な場合は「対象外: 理由」と書いてください")
	}
	return ids, nil
}
