package main

import (
	"fmt"
	"regexp"
	"strings"
)

// conventionalHeader は、Conventional Commits 1.0.0 の見出し。typeは references/commits.md の表と揃える。
var conventionalHeader = regexp.MustCompile(`^(feat|fix|test|refactor|perf|docs|style|build|ci|chore|revert)(\([^()\s]+\))?!?: \S`)

// breakingFooter は、互換性がなくなる変更の表記。小文字では、自動化の道具に認識されない。
var breakingFooter = regexp.MustCompile(`(?i)^breaking[ -]change\s*:`)

// checkCommitMessages は、MRに含まれるコミットのメッセージの形式を確かめる。
// マージコミットは、gitやGitHubが作る文面のままでよいため除く。
func checkCommitMessages(root, target string, config *Config) error {
	out, err := git(root, "log", "-z", "--no-merges", "--reverse", "--format=%h %B", target+"..HEAD")
	if err != nil {
		return err
	}
	var problems []string
	for _, entry := range splitNUL(out) {
		hash, message, _ := strings.Cut(entry, " ")
		if problem := messageProblem(message, config.MergeRequest.CommitPattern); problem != "" {
			header, _, _ := strings.Cut(message, "\n")
			problems = append(problems, fmt.Sprintf("%s %s: %s", hash, header, problem))
		}
	}
	return listError("コミットメッセージを直してください", problems)
}

// messageProblem は、形式の誤りを返す。pattern は、独自の決まりがあるリポジトリの見出しの形式。
func messageProblem(message, pattern string) string {
	lines := strings.Split(strings.TrimRight(message, "\n"), "\n")
	if pattern != "" {
		if !regexp.MustCompile(pattern).MatchString(lines[0]) { // 書き間違いは、設定の読み込みで検出済み
			return "見出しが mergeRequest.commitPattern に合いません"
		}
		return ""
	}
	if !conventionalHeader.MatchString(lines[0]) {
		return "見出しを「type: 内容」か「type(scope): 内容」の形式にしてください"
	}
	if len(lines) > 1 && strings.TrimSpace(lines[1]) != "" {
		return "見出しの次の行は空けてください"
	}
	for _, line := range lines[1:] {
		if m := breakingFooter.FindString(line); m != "" && m != "BREAKING CHANGE:" && m != "BREAKING-CHANGE:" {
			return "「BREAKING CHANGE:」は大文字で書き、コロンの前を空けないでください"
		}
	}
	return ""
}
