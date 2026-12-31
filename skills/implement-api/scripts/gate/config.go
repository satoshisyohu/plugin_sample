package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const configPath = ".claude/springboot-dev.json"

// Config はリポジトリごとの違いを吸収する設定。
type Config struct {
	Rules struct {
		Design    []string `json:"design"`
		Implement []string `json:"implement"`
		UnitTest  []string `json:"unitTest"`
		// IntegrationTest は、結合テストの規約がUTと分かれているリポジトリだけが指定する。
		IntegrationTest []string `json:"integrationTest"`
	} `json:"rules"`
	Commands struct {
		Compile      string `json:"compile"`
		Lint         string `json:"lint"`
		Architecture string `json:"architecture"`
		UnitTest     string `json:"unitTest"`
		// IntegrationTest は、結合テストをUTと別のコマンドで実行するリポジトリだけが指定する。
		IntegrationTest string `json:"integrationTest"`
		// UnitTestOnly と IntegrationTestOnly は、{tests} に入るクラスだけを実行するコマンド。省略すると、G2でも全テストを実行する。
		UnitTestOnly        string `json:"unitTestOnly"`
		IntegrationTestOnly string `json:"integrationTestOnly"`
	} `json:"commands"`
	TestSources []string `json:"testSources"` // テストの置き場所。省略すると src/test
	// ProtectedFiles は、静的解析の設定など、作業中に変わると判定が緩むファイル（glob）。
	ProtectedFiles         []string `json:"protectedFiles"`
	TestResults            string   `json:"testResults"`            // JUnit形式のXMLが出力されるフォルダ
	IntegrationTestResults string   `json:"integrationTestResults"` // commands.integrationTest の結果のフォルダ
	Coverage               struct {
		Line   float64 `json:"line"`
		Report string  `json:"report"`
	} `json:"coverage"`
	MergeRequest struct {
		Target    string   `json:"target"`    // マージ先。例: origin/main
		Generated []string `json:"generated"` // 自動生成コードの場所（glob）
		// CommitPattern は、Conventional Commits以外の決まりがあるリポジトリだけが指定する、見出しの正規表現。
		CommitPattern string `json:"commitPattern"`
	} `json:"mergeRequest"`
	// SmallChangeApproval は、軽量版で設計の承認を待つかどうか。省略すると before（待つ）。
	SmallChangeApproval string `json:"smallChangeApproval"`

	lang *language
}

const (
	approvalBefore = "before" // 承認を得てからテストと実装に進む
	approvalAfter  = "after"  // 承認を待たずに進め、結果をまとめて利用者に見せる
)

func loadConfig(root string) (*Config, error) {
	lang, err := findLanguage(root)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(root, lang.configPath))
	if err != nil {
		return nil, fmt.Errorf("設定ファイルを開けません: %w", err)
	}
	defer f.Close()

	c := Config{lang: lang}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields() // 項目名の書き間違いを見逃さない
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s を読み込めません: %w", lang.configPath, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s に不備があります:\n%w", lang.configPath, err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	var errs []error
	for _, r := range []struct {
		name     string
		paths    []string
		optional bool
	}{
		{"rules.design", c.Rules.Design, false},
		{"rules.implement", c.Rules.Implement, false},
		{"rules.unitTest", c.Rules.UnitTest, false},
		{"rules.integrationTest", c.Rules.IntegrationTest, true},
	} {
		if len(r.paths) == 0 && !r.optional {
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
	if err := c.lang.validate(c); err != nil {
		errs = append(errs, err)
	}
	if c.Coverage.Line <= 0 || c.Coverage.Line > 100 {
		errs = append(errs, errors.New("coverage.line は0より大きく100以下にしてください"))
	}
	for _, dir := range c.TestSources {
		// 本体のコードまでテストとして扱うと、G3で実装の変更をすべて不合格にしてしまう。
		if !filepath.IsLocal(dir) || filepath.Clean(dir) == "." || strings.HasPrefix("src/main/", filepath.ToSlash(filepath.Clean(dir))+"/") {
			errs = append(errs, fmt.Errorf("testSources には、テストだけが入るフォルダを相対パスで指定してください: %q", dir))
		}
	}
	for _, p := range c.ProtectedFiles {
		if !filepath.IsLocal(p) {
			errs = append(errs, fmt.Errorf("protectedFiles はプロジェクト内の相対パスで指定してください: %q", p))
		}
	}
	if !filepath.IsLocal(c.Coverage.Report) {
		errs = append(errs, fmt.Errorf("coverage.report はプロジェクト内の相対パスで指定してください: %q", c.Coverage.Report))
	}
	// "-" で始まる値は、gitのオプションとして解釈されてしまう。
	if t := c.MergeRequest.Target; strings.TrimSpace(t) == "" || strings.HasPrefix(t, "-") {
		errs = append(errs, fmt.Errorf("mergeRequest.target にマージ先のブランチを指定してください: %q", t))
	}
	if a := c.SmallChangeApproval; a != "" && a != approvalBefore && a != approvalAfter {
		errs = append(errs, fmt.Errorf("smallChangeApproval には %s か %s を指定してください: %q", approvalBefore, approvalAfter, a))
	}
	if _, err := regexp.Compile(c.MergeRequest.CommitPattern); err != nil {
		errs = append(errs, fmt.Errorf("mergeRequest.commitPattern を正規表現として読めません: %w", err))
	}
	return errors.Join(errs...)
}

// validateJVM は、Gradleなどの結果のファイルと、範囲を絞るコマンドの指定を確かめる。
func validateJVM(c *Config) error {
	var errs []error
	for _, cmd := range []struct{ name, value string }{
		{"commands.unitTestOnly", c.Commands.UnitTestOnly},
		{"commands.integrationTestOnly", c.Commands.IntegrationTestOnly},
	} {
		if cmd.value != "" && !strings.Contains(cmd.value, testsPlaceholder) {
			errs = append(errs, fmt.Errorf("%s には、実行するテストが入る場所として %s を書いてください", cmd.name, testsPlaceholder))
		}
	}
	if c.Commands.IntegrationTestOnly != "" && !c.separateIntegration() {
		errs = append(errs, errors.New("commands.integrationTestOnly は、commands.integrationTest と一緒に指定してください"))
	}
	if !filepath.IsLocal(c.TestResults) {
		errs = append(errs, fmt.Errorf("testResults はプロジェクト内の相対パスで指定してください: %q", c.TestResults))
	}
	switch separate, results := c.separateIntegration(), c.IntegrationTestResults; {
	case separate != (results != ""):
		errs = append(errs, errors.New("commands.integrationTest と integrationTestResults は、両方を指定するか、両方を省略してください"))
	case separate && !filepath.IsLocal(results):
		errs = append(errs, fmt.Errorf("integrationTestResults はプロジェクト内の相対パスで指定してください: %q", results))
	case separate && filepath.Clean(results) == filepath.Clean(c.TestResults):
		errs = append(errs, errors.New("integrationTestResults には、testResults と別のフォルダを指定してください"))
	}
	return errors.Join(errs...)
}

// separateIntegration は、結合テストをUTと別のコマンドで実行するかどうかを返す。
func (c *Config) separateIntegration() bool {
	return strings.TrimSpace(c.Commands.IntegrationTest) != ""
}

// isTestFile は、テストの置き場所にあるファイルかどうかを返す。複数のモジュールに分かれた構成にも対応する。
// 設定を読めなかった場合は、既定の置き場所で判定する。
func (c *Config) isTestFile(path string) bool {
	var dirs []string
	if c != nil {
		dirs = c.TestSources
	}
	return c.language().isTestFile(path, dirs)
}

func inTestSources(path string, dirs []string) bool {
	if len(dirs) == 0 {
		dirs = []string{"src/test"}
	}
	for _, dir := range dirs {
		if strings.Contains("/"+path, "/"+filepath.ToSlash(filepath.Clean(dir))+"/") {
			return true
		}
	}
	return false
}

// rulePaths は全フェーズのルールを重複なしで返す。
func (c *Config) rulePaths() []string {
	seen := map[string]bool{}
	var paths []string
	for _, list := range [][]string{c.Rules.Design, c.Rules.Implement, c.Rules.UnitTest, c.Rules.IntegrationTest} {
		for _, p := range list {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths
}
