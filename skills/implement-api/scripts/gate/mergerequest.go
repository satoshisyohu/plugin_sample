package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func (s changeSize) String() string {
	return fmt.Sprintf("%d行（テスト以外 %d行、テスト %d行）、上限 %d行", s.total(), s.others, s.tests, s.limit())
}

func (s changeSize) record() *changedLines { return &changedLines{Main: s.others, Tests: s.tests} }

func (s changeSize) add(file string, lines int, config *Config) changeSize {
	if config.isTestFile(file) || strings.HasSuffix(file, "_test.go") {
		s.tests += lines
	} else {
		s.others += lines
	}
	return s
}

func (s changeSize) limit() int {
	if s.tests > 0 {
		return maxLinesWithTests
	}
	return maxLines
}

// mergeRequestChecks（G5）は、MRに含まれるコミット済みの変更が上限以内で、確かめた内容と同じかを検証する。
// stackedOn は、積み重ねたPRの1つ前のブランチ。空なら設定ファイルのマージ先と比べる。
func mergeRequestChecks(root string, config *Config, state *State, stackedOn string) []Check {
	target := config.MergeRequest.Target
	if stackedOn != "" {
		if err := requireBranch(root, stackedOn); err != nil {
			return []Check{newCheck("比較先", err)}
		}
		target = stackedOn
	}
	size, err := measureChange(root, target, config)
	if err != nil {
		return []Check{newCheck("変更行数", err)}
	}
	check := Check{
		Name:   "変更行数",
		Passed: size.total() <= size.limit(),
		Detail: fmt.Sprintf("%s、比較先 %s", size, target),
		Lines:  size.record(),
	}
	if !check.Passed {
		check.Detail += "\nMRを分割してください。分割できない場合は、人に判断を求めてください"
	}
	return []Check{
		check,
		newCheck("変更の有無", requireCommits(root, target)),
		newCheck("コミットメッセージ", checkCommitMessages(root, target, config)),
		checkVerifiedContent(root, state.VerifiedTree),
	}
}

// measureChange は、比較先から分岐した後の、コミット済みの追加行と削除行を数える。
func measureChange(root, target string, config *Config) (changeSize, error) {
	return measureDiff(root, target+"...HEAD", config)
}

// measureWorkingTree は、起点のコミットからの変更を、コミットしていないものも含めて数える。
func measureWorkingTree(root, baseCommit string, config *Config) (changeSize, error) {
	size, err := measureDiff(root, baseCommit, config)
	if err != nil {
		return changeSize{}, err
	}
	args := append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, countedPaths(config)...)
	untracked, err := git(root, args...)
	if err != nil {
		return changeSize{}, err
	}
	for _, f := range splitNUL(untracked) {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return changeSize{}, err
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue // バイナリには行数がない
		}
		lines := bytes.Count(data, []byte("\n"))
		if len(data) > 0 && data[len(data)-1] != '\n' {
			lines++
		}
		size = size.add(f, lines, config)
	}
	return size, nil
}

// countedPaths は、ドキュメントと自動生成コードを除くパスの指定を返す。
func countedPaths(config *Config) []string {
	paths := []string{":(top)"}
	for _, p := range documentPatterns {
		paths = append(paths, ":(top,exclude,glob)"+p)
	}
	for _, p := range config.MergeRequest.Generated {
		paths = append(paths, ":(exclude,glob)"+p)
	}
	return paths
}

func measureDiff(root, revision string, config *Config) (changeSize, error) {
	args := append([]string{"diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", revision, "--"}, countedPaths(config)...)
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
		size = size.add(fields[2], added+deleted, config)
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
