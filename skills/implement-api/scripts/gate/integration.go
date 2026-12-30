package main

import (
	"fmt"
	"regexp"
	"strings"
)

var notIdentifier = regexp.MustCompile(`[^A-Za-z0-9]+`)

// checkIntegrationTests は、ケース表に書いた結合テストが、すべて実装されて実行されたかを確かめる。
// ほかの機能のテストと取り違えないよう、テスト名には task-id を含めた名前を求める。
func checkIntegrationTests(workDir, taskID string, results []testCase) Check {
	const name = "結合テストの対応"
	table, err := loadCases(workDir)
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
	for _, tc := range table.Cases {
		id := tc.ID
		designed[id] = true
		if !implemented[id] {
			problems = append(problems, fmt.Sprintf("%s: 名前に %s を含むテストが実行されていません", id, prefix+strings.TrimPrefix(id, "IT-")))
		}
	}
	for id := range implemented {
		if !designed[id] {
			problems = append(problems, id+": ケース表にない結合テストです")
		}
	}
	check := newCheck(name, listError("結合テストのケース表と一致しません", problems))
	if check.Passed {
		check.Detail = fmt.Sprintf("ケース表の結合テスト %d件", len(table.Cases))
	}
	return check
}
