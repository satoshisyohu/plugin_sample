package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// MRの変更行数の上限。全リポジトリ共通のルールなので、設定ファイルでは変えられないようにする。
const (
	maxLines          = 400
	maxLinesWithTests = 700
)

// documentPatterns は、変更行数に数えないドキュメント。
var documentPatterns = []string{"**/*.md", "**/*.adoc", "**/docs/**"}

type changeSize struct {
	tests, others int
}

func (s changeSize) total() int { return s.tests + s.others }

func (s changeSize) limit() int {
	if s.tests > 0 {
		return maxLinesWithTests
	}
	return maxLines
}

// mergeRequestChecks（G5）は、MRに含まれるコミット済みの変更が上限以内かを検証する。
// stackedOn は、積み重ねたPRの1つ前のブランチ。空なら設定ファイルのマージ先と比べる。
func mergeRequestChecks(root string, config *Config, stackedOn string) []Check {
	target := config.MergeRequest.Target
	if stackedOn != "" {
		if err := requireBranch(root, stackedOn); err != nil {
			return []Check{newCheck("比較先", err)}
		}
		target = stackedOn
	}
	size, err := measureChange(root, target, config.MergeRequest.Generated)
	if err != nil {
		return []Check{newCheck("変更行数", err)}
	}
	check := Check{
		Name:   "変更行数",
		Passed: size.total() <= size.limit(),
		Detail: fmt.Sprintf("%d行（テスト以外 %d行、テスト %d行）、上限 %d行、比較先 %s",
			size.total(), size.others, size.tests, size.limit(), target),
	}
	if !check.Passed {
		check.Detail += "\nMRを分割してください。分割できない場合は、人に判断を求めてください"
	}
	return []Check{check, newCheck("変更の有無", requireCommits(root, target))}
}

// measureChange は、比較先から分岐した後の追加行と削除行を数える。
func measureChange(root, target string, generated []string) (changeSize, error) {
	args := []string{"diff", "--numstat", "-z", "--no-renames", "--no-ext-diff",
		target + "...HEAD", "--", ":(top)"}
	for _, p := range documentPatterns {
		args = append(args, ":(top,exclude,glob)"+p)
	}
	for _, p := range generated {
		args = append(args, ":(exclude,glob)"+p)
	}
	out, err := git(root, args...)
	if err != nil {
		return changeSize{}, err
	}

	var size changeSize
	for _, line := range splitNUL(out) {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return changeSize{}, fmt.Errorf("git diff の出力を解釈できません: %q", line)
		}
		if fields[0] == "-" {
			continue // バイナリには行数がない
		}
		added, addErr := strconv.Atoi(fields[0])
		deleted, delErr := strconv.Atoi(fields[1])
		if err := errors.Join(addErr, delErr); err != nil {
			return changeSize{}, err
		}
		if isTest(fields[2]) {
			size.tests += added + deleted
		} else {
			size.others += added + deleted
		}
	}
	return size, nil
}

// requireBranch は、直前のコミットなどを比較先にして行数を小さく見せるのを防ぐ。
func requireBranch(root, name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("ブランチ名を指定してください: %q", name)
	}
	ref, err := git(root, "rev-parse", "--verify", "--quiet", "--symbolic-full-name", name)
	ref = strings.TrimSpace(ref)
	if err != nil || !(strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/")) {
		return fmt.Errorf("-target には、1つ前のPRのブランチを指定してください: %q", name)
	}
	return nil
}

func isTest(path string) bool {
	return inTestDir(path) || strings.HasSuffix(path, "_test.go")
}

// requireCommits は、コミットを忘れたまま0行として合格するのを防ぐ。
func requireCommits(root, target string) error {
	count, err := git(root, "rev-list", "--count", target+"..HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(count) == "0" {
		return fmt.Errorf("%s との差になるコミットがありません", target)
	}
	return nil
}
