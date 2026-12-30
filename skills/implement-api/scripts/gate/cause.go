package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	causeSection = "不具合の原因"
	causeCode    = "原因のコード"
)

// causeRows は、不具合の修正で書く項目。
var causeRows = []string{"再現方法", "原因", causeCode}

// causeQuote は、「`ファイル` の `行の一部`」の形に一致する。
var causeQuote = regexp.MustCompile("`([^`]+)`[^`]*`([^`]+)`")

// meaningful は、「}」のように、どのファイルにもある引用を除く。
var meaningful = regexp.MustCompile(`[\p{L}\p{N}]`)

// fixesBug は、設計書が不具合の修正かどうかを返す。不具合の修正でなければ「なし」と書かせる。
func (d design) fixesBug() bool {
	return !strings.HasPrefix(strings.TrimSpace(d[causeSection]), "なし")
}

// checkCause は、原因を確かめないまま修正を始めるのを防ぐ。
// 原因の説明が正しいかどうかは判定できないため、直す前のコードを開いて確かめたことを、行の引用で示させる。
func (d design) checkCause(root, baseCommit string) error {
	if !hasContent(d[causeSection]) || !d.fixesBug() {
		return nil // 節がない場合は、必須項目の検査で不合格になる
	}
	var problems []string
	for _, row := range missingRows(d[causeSection], causeRows) {
		problems = append(problems, "「"+row+"」が書かれていません")
	}
	for _, row := range tableRows(d[causeSection]) {
		if len(row) < 2 || row[0] != causeCode || row[1] == "" {
			continue
		}
		quotes := causeQuote.FindAllStringSubmatch(row[1], -1)
		if len(quotes) == 0 {
			problems = append(problems, causeCode+": 「`ファイルのパス` の `行の一部`」の形で書いてください")
		}
		for _, q := range quotes {
			if err := quotedInBase(root, baseCommit, q[1], q[2]); err != nil {
				problems = append(problems, causeCode+": "+err.Error())
			}
		}
	}
	return listError("原因が確かめられていません。不具合の修正でなければ「なし」と書いてください", problems)
}

// quotedInBase は、引用した行が、直す前のファイルにあることを確かめる。
func quotedInBase(root, baseCommit, file, quote string) error {
	if !filepath.IsLocal(file) {
		return fmt.Errorf("プロジェクトのルートからの相対パスで書いてください: %s", file)
	}
	if !meaningful.MatchString(quote) {
		return fmt.Errorf("引用した行が短すぎます: %q", quote)
	}
	text, err := git(root, "show", baseCommit+":./"+filepath.ToSlash(file))
	if err != nil {
		return fmt.Errorf("直す前のコードにファイルがありません: %s", file)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, strings.TrimSpace(quote)) {
			return nil
		}
	}
	return fmt.Errorf("引用した行が、直す前のファイルにありません: %s: %q", file, quote)
}

// checkNoBehaviorChange は、再現するテストの失敗を確かめずに、不具合を直すのを防ぐ。
func (d design) checkNoBehaviorChange() error {
	if d.fixesBug() {
		return errors.New("不具合の修正には -no-behavior-change を使えません。再現するテストが失敗することを確かめてください")
	}
	return nil
}
