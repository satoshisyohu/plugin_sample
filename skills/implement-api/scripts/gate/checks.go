package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// disabledPattern はJUnit 5以降の @Disabled 系、JUnit 4の @Ignore、Spockの実行を止める注釈に一致する。
// コメント内の記述にも一致するが、見逃すより過剰に検出する方を選ぶ。
var disabledPattern = regexp.MustCompile(`@(?:[\w.]+\.)?(?:Disabled\w*|Ignore|IgnoreRest|IgnoreIf|PendingFeature|PendingFeatureIf|Requires)\b`)

// preflight（G0）は、ルールや検証手段がないまま作業が始まるのを防ぐ。
func preflight(root, taskID string, config *Config, configErr error, state *State) []Check {
	checks := []Check{newCheck("設定ファイル", configErr)}

	path := config.language().configPath
	// 除外されていると、手元では動いても他の人の環境に設定が届かない。
	if _, err := git(root, "check-ignore", "-q", path); err == nil {
		checks = append(checks, newCheck("設定ファイルの共有", fmt.Errorf("%s がgitの除外対象です。.gitignore に !%s を追加してください。フォルダを .claude/ の形で除外している場合は、.claude/* に変えないと効きません", path, path)))
	}

	if config != nil {
		var errs []error
		for _, p := range config.rulePaths() {
			data, err := os.ReadFile(filepath.Join(root, p))
			if err != nil {
				errs = append(errs, fmt.Errorf("ルールを読めません: %w", err))
			} else if len(bytes.TrimSpace(data)) == 0 {
				errs = append(errs, fmt.Errorf("ルールが空です: %s", p))
			}
		}
		checks = append(checks, newCheck("ルールファイル", errors.Join(errs...)))

		_, targetErr := git(root, "rev-parse", "--verify", "--quiet", config.MergeRequest.Target+"^{commit}")
		if targetErr != nil {
			targetErr = fmt.Errorf("mergeRequest.target が見つかりません: %s", config.MergeRequest.Target)
		}
		checks = append(checks, newCheck("MRのマージ先", targetErr))

		branch, branchErr := currentBranch(root)
		if branchErr != nil || strings.HasSuffix("/"+config.MergeRequest.Target, "/"+branch) {
			branchErr = errors.New("マージ先とは別の、作業用のブランチに切り替えてください")
		}
		checks = append(checks, newCheck("作業用のブランチ", branchErr))
	}

	checks = append(checks, newCheck("アーキテクチャの検証", config.language().checkArchitecture(root, config)))

	// 再実行で起点がずれると @Disabled の追加を見逃すため、最初の値を使い続ける。
	var baseErr error
	if state.BaseCommit == "" {
		var commit string
		if commit, baseErr = git(root, "rev-parse", "--verify", "HEAD"); baseErr == nil {
			state.BaseCommit = strings.TrimSpace(commit)
		}
	}
	checks = append(checks, newCheck("起点のコミット", baseErr))

	_, ignoreErr := git(root, "check-ignore", "-q", ".work/"+taskID+"/state.json")
	if ignoreErr != nil {
		ignoreErr = errors.New(".gitignore に .work/ を追加してください")
	}
	checks = append(checks, newCheck(".work の除外設定", ignoreErr))

	if state.Criteria != nil {
		if config != nil {
			checks = append(checks, checkCriteria(root, config, state.Criteria))
		}
		return checks
	}
	// 不足を補っている間の変更は妨げず、初めて合格したときの内容を基準にする。
	if !allPassed(checks) {
		return checks
	}
	files, err := criteriaFiles(root, config)
	if err == nil {
		state.Criteria, err = hashFiles(root, files)
	}
	return append(checks, newCheck("判定の基準の記録", err))
}

func checkArchUnit(root string, config *Config) error {
	tests, err := archUnitTests(root, config)
	if err == nil && len(tests) == 0 {
		err = errors.New("ArchUnitを使ったテストがありません")
	}
	return err
}

// archUnitTests は、ArchUnitを使ったテストのファイルを返す。ほかの言語では空になる。
func archUnitTests(root string, config *Config) ([]string, error) {
	files, err := sourceFiles(root, config)
	if err != nil {
		return nil, err
	}
	var tests []string
	for _, f := range files {
		if !config.isTestFile(f) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, f))
		if err == nil && bytes.Contains(data, []byte("com.tngtech.archunit")) {
			tests = append(tests, f)
		}
	}
	return tests, nil
}

// greenChecks（G3）は、G2で固定したテストに、規約を守った実装で合格することを検証する。
func greenChecks(root, logDir, tree string, config *Config, state *State) []Check {
	compile := runCommand(root, logDir, "compile", config.Commands.Compile)
	if !compile.Passed {
		return []Check{compile} // 以降も同じ原因で失敗するだけなので実行しない
	}
	checks := []Check{compile}
	if state.Small {
		checks = append(checks, checkSmallSize(root, config, state))
	}
	if state.NoBehaviorChange {
		checks = append(checks, checkBaseline(root, logDir, tree, config, state))
	}
	checks = append(checks,
		newCheck("テストの変更", checkSnapshot(root, config, state.TestSnapshot)),
		newCheck("無効化されたテスト", findAddedDisabled(root, state.BaseCommit, config)),
		runCommand(root, logDir, "lint", config.Commands.Lint),
		runCommand(root, logDir, "architecture", config.Commands.Architecture))
	for _, c := range checks {
		if !c.Passed {
			return checks // 時間のかかる全テストの前に差し戻す
		}
	}

	reportPath := filepath.Join(root, config.Coverage.Report)
	if err := removeOldReport(reportPath, config); err != nil {
		return append(checks, newCheck("coverage", err))
	}
	unit, err := config.language().runTests(root, logDir, "unitTest", config.Commands.UnitTest, config.TestResults)
	if !unit.command.Passed {
		explainFailures(root, logDir, config.Commands.UnitTest, &unit, config, state)
	}
	checks = append(checks, unit.command)
	if !unit.command.Passed {
		return checks
	}
	if err != nil {
		return append(checks, newCheck("テスト結果", err))
	}
	integration := unit
	if config.separateIntegration() {
		integration, err = config.language().runTests(root, logDir, "integrationTest", config.Commands.IntegrationTest, config.IntegrationTestResults)
		if !integration.command.Passed {
			explainFailures(root, logDir, config.Commands.IntegrationTest, &integration, config, state)
		}
		checks = append(checks, integration.command)
		if !integration.command.Passed {
			return checks
		}
		// 結合テストがまだ1件もないリポジトリでは、結果は出力されない。
		if err != nil && !errors.Is(err, errNoResults) {
			return append(checks, newCheck("テスト結果", err))
		}
	}
	return append(checks,
		checkIntegrationTests(filepath.Dir(logDir), state.TaskID, integration.results),
		checkCoverage(reportPath, config))
}

// findAddedDisabled は、起点のコミットより無効化の記述が増えたファイルを探す。
func findAddedDisabled(root, baseCommit string, config *Config) error {
	if baseCommit == "" {
		return errors.New("起点のコミットが記録されていません")
	}
	files, err := sourceFiles(root, config)
	if err != nil {
		return err
	}
	listed, err := git(root, "ls-tree", "-r", "-z", "--name-only", baseCommit)
	if err != nil {
		return err
	}
	inBase := map[string]bool{}
	for _, f := range splitNUL(listed) {
		inBase[f] = true
	}

	disabled := config.language().disabled
	var errs []error
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return err
		}
		now := len(disabled.FindAll(data, -1))
		if now == 0 {
			continue
		}
		before := 0
		if inBase[f] {
			old, err := git(root, "show", baseCommit+":./"+f)
			if err != nil {
				return err
			}
			before = len(disabled.FindAllString(old, -1))
		}
		if now > before {
			errs = append(errs, fmt.Errorf("%s: テストの無効化が増えています（%d件→%d件）", f, before, now))
		}
	}
	return errors.Join(errs...)
}

type jacocoReport struct {
	XMLName  xml.Name `xml:"report"`
	Counters []struct {
		Type    string `xml:"type,attr"`
		Missed  int    `xml:"missed,attr"`
		Covered int    `xml:"covered,attr"`
	} `xml:"counter"`
}

func readReport(path string) (*jacocoReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r jacocoReport
	if err := xml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("JaCoCoのXMLレポートではありません: %s: %w", path, err)
	}
	return &r, nil
}

// removeOldReport は、前回のレポートで合格するのを防ぐ。
// 設定ミスで無関係なファイルを消さないよう、カバレッジのレポートだと確認してから消す。
func removeOldReport(path string, config *Config) error {
	if _, _, err := config.language().coverage(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.Remove(path)
}

func checkCoverage(path string, config *Config) Check {
	lang, threshold := config.language(), config.Coverage.Line
	covered, total, err := lang.coverage(path)
	if err != nil {
		return newCheck("coverage", fmt.Errorf("カバレッジを読めません: %w", err))
	}
	if total == 0 {
		return newCheck("coverage", errors.New("計測対象の"+lang.unit+"がありません"))
	}
	return Check{
		Name:   "coverage",
		Passed: float64(covered)*100 >= threshold*float64(total),
		Detail: fmt.Sprintf("%sカバレッジ %d/%d%s（%.2f%%、閾値 %g%%）", lang.unit, covered, total, lang.unit, float64(covered)*100/float64(total), threshold),
	}
}

func readLineCoverage(path string) (covered, total int, err error) {
	r, err := readReport(path)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range r.Counters {
		if c.Type == "LINE" {
			return c.Covered, c.Missed + c.Covered, nil
		}
	}
	return 0, 0, nil
}

// runCommand は設定ファイルのコマンドを実行し、出力をすべてログに残す。
func runCommand(root, logDir, name, command string) Check {
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return newCheck(name, err)
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()

	logPath := filepath.Join(logDir, name+".log")
	if logErr := os.WriteFile(logPath, output, 0o644); logErr != nil {
		return newCheck(name, logErr)
	}
	check := newCheck(name, err)
	check.Log = logPath
	if err != nil {
		check.Detail = fmt.Sprintf("%s: %v\n%s", command, err, tail(string(output), 40))
	}
	return check
}

func allPassed(checks []Check) bool {
	for _, c := range checks {
		if !c.Passed {
			return false
		}
	}
	return true
}

func newCheck(name string, err error) Check {
	if err != nil {
		return Check{Name: name, Detail: err.Error()}
	}
	return Check{Name: name, Passed: true}
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// sourceFiles は、本体とテストのコードのファイルを返す。
func sourceFiles(root string, config *Config) ([]string, error) {
	var patterns []string
	for _, ext := range config.language().extensions {
		patterns = append(patterns, "*"+ext)
	}
	return listFiles(root, patterns...)
}

// listFiles は、未追跡も含むファイルを返す。gitの除外対象は含めない。
func listFiles(root string, patterns ...string) ([]string, error) {
	args := append([]string{"ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}, patterns...)
	out, err := git(root, args...)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range splitNUL(out) {
		// 削除済みでも、コミットするまでは追跡対象として一覧に出る。
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			files = append(files, f)
		}
	}
	return files, nil
}

func splitNUL(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == 0 })
}

func git(root string, args ...string) (string, error) { return gitWith(nil, root, args...) }

// gitWith は、環境変数を加えてgitを実行する。
func gitWith(env []string, root string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
