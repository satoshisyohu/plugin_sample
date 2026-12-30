package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// casesFile は、結合テストのケース表。進行役が書き、利用者が承認する。
const casesFile = "it-cases.yaml"

// itCase は、結合テストの1件。観点ごとに期待する内容を書く。
type itCase struct {
	ID, Name, Given, Request, Response, Logic, CRUD string
}

// itCases は、it-cases.yaml の内容。
type itCases struct {
	NotApplicable string
	Tables        []tableUse
	Cases         []itCase
	Omitted       []omission
}

// tableUse は、このMRの処理が使うテーブルと、その操作（C、R、U、D）。
type tableUse struct{ Name, Operations string }

// omission は、結合テストにしない動作と、その根拠。
type omission struct{ Behavior, Reason string }

var (
	integrationID = regexp.MustCompile(`^IT-(\d{2})$`)
	tableName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	operations    = regexp.MustCompile(`^[CRUD]{1,4}$`)
)

func loadCases(workDir string) (itCases, error) {
	data, err := os.ReadFile(filepath.Join(workDir, casesFile))
	if err != nil {
		return itCases{}, fmt.Errorf("結合テストのケース表を読めません: %w", err)
	}
	doc, err := parseYAML(string(data))
	if err != nil {
		return itCases{}, fmt.Errorf("%s の%w", casesFile, err)
	}

	var c itCases
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	// read は、項目の値を順に返す。書き忘れと、知らない項目を見つける。
	read := func(where string, item map[string]string, keys ...string) []string {
		values := make([]string, len(keys))
		for i, key := range keys {
			values[i] = strings.TrimSpace(item[key])
			switch {
			case values[i] == "":
				add("%s: %s がありません。当てはまらない場合は「なし」と書いてください", where, key)
			case placeholder.MatchString(values[i]):
				add("%s: %s に、ひな形の記入欄が残っています", where, key)
			}
		}
		for key := range item {
			if !slices.Contains(keys, key) {
				add("%s: %s という項目はありません", where, key)
			}
		}
		return values
	}

	for key, value := range doc.scalars {
		if key != "not_applicable" {
			add("%s という項目はありません", key)
		} else if c.NotApplicable = value; placeholder.MatchString(value) {
			add("not_applicable に、ひな形の記入欄が残っています")
		}
	}
	for key := range doc.lists {
		if !slices.Contains([]string{"tables", "cases", "omitted"}, key) {
			add("%s という項目はありません", key)
		}
	}
	for i, item := range doc.lists["tables"] {
		where := fmt.Sprintf("tables の%d件目", i+1)
		v := read(where, item, "name", "operations")
		if v[0] != "" && !tableName.MatchString(v[0]) {
			add("%s: name はテーブル名を英数字で書いてください: %s", where, v[0])
		}
		if v[1] != "" && !operations.MatchString(v[1]) {
			add("%s: operations は C、R、U、D を並べて書いてください: %s", where, v[1])
		}
		c.Tables = append(c.Tables, tableUse{v[0], v[1]})
	}
	seen := map[string]bool{}
	for i, item := range doc.lists["cases"] {
		where := item["id"]
		if where == "" {
			where = fmt.Sprintf("cases の%d件目", i+1)
		}
		v := read(where, item, "id", "name", "given", "request", "response", "logic", "crud")
		if v[0] != "" && !integrationID.MatchString(v[0]) {
			add("%s: IDは IT-01 の形式で書いてください", v[0])
		}
		if seen[v[0]] && v[0] != "" {
			add("%s: IDが重複しています", v[0])
		}
		seen[v[0]] = true
		c.Cases = append(c.Cases, itCase{v[0], v[1], v[2], v[3], v[4], v[5], v[6]})
	}
	for i, item := range doc.lists["omitted"] {
		v := read(fmt.Sprintf("omitted の%d件目", i+1), item, "behavior", "reason")
		c.Omitted = append(c.Omitted, omission{v[0], v[1]})
	}
	if _, written := doc.lists["tables"]; len(c.Cases) > 0 && !written {
		add("tables がありません。DBを使わない場合は「tables: []」と書いてください")
	}
	if (len(c.Cases) > 0) == (c.NotApplicable != "") {
		add("cases にケースを書くか、不要な場合は not_applicable に理由を書いてください（両方は書けません）")
	}
	return c, listError("結合テストのケース表に不備があります", sorted(problems))
}
