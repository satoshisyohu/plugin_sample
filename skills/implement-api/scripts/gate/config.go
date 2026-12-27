package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const configPath = ".claude/springboot-dev.json"

// Config はリポジトリごとの違いを吸収する設定。
type Config struct {
	Rules struct {
		Design    []string `json:"design"`
		Implement []string `json:"implement"`
		UnitTest  []string `json:"unitTest"`
	} `json:"rules"`
	Commands struct {
		Compile      string `json:"compile"`
		Lint         string `json:"lint"`
		Architecture string `json:"architecture"`
		UnitTest     string `json:"unitTest"`
	} `json:"commands"`
	TestResults string `json:"testResults"` // JUnit形式のXMLが出力されるフォルダ
	Coverage    struct {
		Line   float64 `json:"line"`
		Report string  `json:"report"`
	} `json:"coverage"`
	MergeRequest struct {
		Target    string   `json:"target"`    // マージ先。例: origin/main
		Generated []string `json:"generated"` // 自動生成コードの場所（glob）
	} `json:"mergeRequest"`
}

func loadConfig(root string) (*Config, error) {
	f, err := os.Open(filepath.Join(root, configPath))
	if err != nil {
		return nil, fmt.Errorf("設定ファイルを開けません: %w", err)
	}
	defer f.Close()

	var c Config
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields() // 項目名の書き間違いを見逃さない
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s を読み込めません: %w", configPath, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s に不備があります:\n%w", configPath, err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	var errs []error
	for _, r := range []struct {
		name  string
		paths []string
	}{
		{"rules.design", c.Rules.Design},
		{"rules.implement", c.Rules.Implement},
		{"rules.unitTest", c.Rules.UnitTest},
	} {
		if len(r.paths) == 0 {
			errs = append(errs, fmt.Errorf("%s が空です", r.name))
		}
		for _, p := range r.paths {
			if !filepath.IsLocal(p) {
				errs = append(errs, fmt.Errorf("%s はプロジェクト内の相対パスで指定してください: %q", r.name, p))
			}
		}
	}
	for _, cmd := range []struct{ name, value string }{
		{"commands.compile", c.Commands.Compile},
		{"commands.lint", c.Commands.Lint},
		{"commands.architecture", c.Commands.Architecture},
		{"commands.unitTest", c.Commands.UnitTest},
	} {
		if strings.TrimSpace(cmd.value) == "" {
			errs = append(errs, fmt.Errorf("%s が空です", cmd.name))
		}
	}
	if c.Coverage.Line <= 0 || c.Coverage.Line > 100 {
		errs = append(errs, errors.New("coverage.line は0より大きく100以下にしてください"))
	}
	if !filepath.IsLocal(c.TestResults) {
		errs = append(errs, fmt.Errorf("testResults はプロジェクト内の相対パスで指定してください: %q", c.TestResults))
	}
	if !filepath.IsLocal(c.Coverage.Report) {
		errs = append(errs, fmt.Errorf("coverage.report はプロジェクト内の相対パスで指定してください: %q", c.Coverage.Report))
	}
	// "-" で始まる値は、gitのオプションとして解釈されてしまう。
	if t := c.MergeRequest.Target; strings.TrimSpace(t) == "" || strings.HasPrefix(t, "-") {
		errs = append(errs, fmt.Errorf("mergeRequest.target にマージ先のブランチを指定してください: %q", t))
	}
	return errors.Join(errs...)
}

// rulePaths は全フェーズのルールを重複なしで返す。
func (c *Config) rulePaths() []string {
	seen := map[string]bool{}
	var paths []string
	for _, list := range [][]string{c.Rules.Design, c.Rules.Implement, c.Rules.UnitTest} {
		for _, p := range list {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths
}
