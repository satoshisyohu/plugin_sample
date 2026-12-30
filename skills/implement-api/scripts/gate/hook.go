package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// hookInput は、Claude Codeがhookに渡す情報のうち、判定に使うもの。
type hookInput struct {
	Event          string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	AgentType      string `json:"agent_type"`
	ToolInput      struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	} `json:"tool_input"`
	StopHookActive  bool              `json:"stop_hook_active"`
	BackgroundTasks []json.RawMessage `json:"background_tasks"`
}

// task は、ゲートを使って進めている作業。
type task struct {
	root, workDir string
	state         *State
}

const (
	decisionAsk  = "ask"
	decisionDeny = "deny"
)

var (
	commandSeparator = regexp.MustCompile(`&&|\|\||[;|&\n()]`)
	assignment       = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	recordPath       = regexp.MustCompile(`\.work/[^\s"']*(state\.json|history\.jsonl|usage\.json|review\.json|gates\b)`)
	redirectToRecord = regexp.MustCompile(`>\s*["']?[^\s"'>]*\.work/[^\s"']*(state\.json|history\.jsonl|usage\.json|review\.json|gates/)`)
	skipFlag         = regexp.MustCompile(`^--?skip(=|$)`)
	reviewPath       = regexp.MustCompile(`\.work/[^/]+/review\.json$`)
)

// runHook は、道具の実行前と、応答を終える前に呼ばれる。
// go run では終了コードを区別できないため、判断は標準出力のJSONで返す。何も出力しなければ、通常どおり進む。
func runHook(in io.Reader, out io.Writer, projectDir string) error {
	var input hookInput
	if err := json.NewDecoder(in).Decode(&input); err != nil {
		return fmt.Errorf("hookの入力を読めません: %w", err)
	}
	tasks := findTasks(projectDir)
	if input.Event == "Stop" {
		// 会話の記録の形式は公開された仕様ではない。読めなくても、作業は止めない。
		if err := recordUsage(input, tasks); err != nil {
			fmt.Fprintln(os.Stderr, "費用を記録できません:", err)
		}
		reason, err := stopReason(input, tasks)
		if err != nil || reason == "" {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]string{"decision": "block", "reason": reason})
	}

	decision, reason := judgeCommand(input, tasks)
	if path := input.ToolInput.FilePath + input.ToolInput.NotebookPath; path != "" {
		decision, reason = judgeWrite(input, path, tasks)
	}
	if decision == "" {
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason,
	}})
}

// findTasks は、プロジェクトと、その直下のフォルダにある作業を返す。読めない記録は無視する。
func findTasks(projectDir string) []task {
	var tasks []task
	for _, pattern := range []string{".work/*/state.json", "*/.work/*/state.json"} {
		paths, _ := filepath.Glob(filepath.Join(projectDir, pattern))
		for _, p := range paths {
			dir := filepath.Dir(p)
			if state, err := loadState(dir); err == nil {
				tasks = append(tasks, task{root: filepath.Dir(filepath.Dir(dir)), workDir: dir, state: state})
			}
		}
	}
	return tasks
}

// current は、最後にゲートを実行したブランチで、今も作業しているかを返す。放置された古い作業で止めないために使う。
func (t task) current() bool {
	branch, err := currentBranch(t.root)
	return err == nil && branch == t.state.Branch
}

func judgeWrite(input hookInput, path string, tasks []task) (decision, reason string) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(input.Cwd, path)
	}
	if input.AgentType == "springboot-dev:code-reviewer" {
		if reviewPath.MatchString(filepath.ToSlash(path)) {
			return "", ""
		}
		return decisionDeny, "レビューの担当が書き込めるのは review.json だけです。直してほしい点は、指摘として書いてください"
	}
	if reviewPath.MatchString(filepath.ToSlash(path)) {
		return decisionDeny, "review.json は、レビューの担当だけが書き込みます。指摘が誤っていると考えた場合は、根拠を利用者に示して判断を求めてください"
	}
	if recordPath.MatchString(filepath.ToSlash(path)) {
		return decisionDeny, "ゲートの記録は、ゲートコマンドだけが書き込みます。結果を変えたい場合は、原因を直してゲートを実行してください"
	}
	if !strings.HasSuffix(input.AgentType, "api-implementer") {
		return "", ""
	}
	for _, t := range tasks {
		rel, err := filepath.Rel(t.root, path)
		if err != nil || !filepath.IsLocal(rel) || !t.current() {
			continue
		}
		rel = filepath.ToSlash(rel)
		if _, ok := t.state.Criteria[rel]; ok {
			return decisionDeny, rel + " は判定の基準です。実装の担当は変更できません。変更が必要なら、理由を報告して終えてください"
		}
		config, _ := loadConfig(t.root)
		if config.isTestFile(rel) {
			return decisionDeny, rel + " はテストです。実装の担当は変更できません。テストが誤っていると考えた場合は、理由を報告して終えてください"
		}
	}
	return "", ""
}

func judgeCommand(input hookInput, tasks []task) (decision, reason string) {
	command := input.ToolInput.Command
	if redirectToRecord.MatchString(command) {
		return decisionDeny, "ゲートの記録は、ゲートコマンドだけが書き込みます"
	}
	dir := input.Cwd
	for _, part := range commandSeparator.Split(command, -1) {
		words := strings.Fields(part)
		for len(words) > 0 && assignment.MatchString(words[0]) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		for i := range words {
			words[i] = strings.Trim(words[i], `"'`)
		}
		switch name := filepath.Base(words[0]); {
		case name == "cd" && len(words) > 1:
			dir = resolve(dir, words[1])
		case name == "go" && strings.Contains(part, "scripts/gate"):
			if slices.ContainsFunc(words, skipFlag.MatchString) {
				return decisionAsk, "レビュー（G4）の指摘を直さずに先へ進みます。省略する理由は記録に残ります。よろしいですか？"
			}
			if slices.Contains(words, "approve") {
				return decisionAsk, "設計を承認した内容として記録します。設計書と、結合テストのケース表（it-cases.html）の内容を確かめましたか？"
			}
			if slices.Contains(words, "reset") {
				return decisionAsk, "停止したゲートを再開します。判定の基準が変わっている場合は、その変更も受け入れます。よろしいですか？"
			}
		case (name == "rm" || name == "mv") && strings.Contains(part, ".work"):
			return decisionAsk, "ゲートの記録が消えると、失敗の回数や承認も失われます。よろしいですか？"
		case (name == "tee" || name == "cp" || name == "sed" && strings.Contains(part, " -i")) && recordPath.MatchString(part):
			return decisionDeny, "ゲートの記録は、ゲートコマンドだけが書き込みます"
		default:
			if target, ok := publishTarget(words, dir); ok {
				if reason := unverified(target, tasks); reason != "" {
					return decisionAsk, reason
				}
			}
		}
	}
	return "", ""
}

// publishTarget は、pushかPRの作成なら、対象のフォルダを返す。
func publishTarget(words []string, dir string) (string, bool) {
	if len(words) > 2 && (words[0] == "gh" && words[1] == "pr" || words[0] == "glab" && words[1] == "mr") {
		return dir, words[2] == "create"
	}
	if filepath.Base(words[0]) != "git" {
		return "", false
	}
	for i := 1; i < len(words); i++ {
		switch w := words[i]; {
		case w == "-C" && i+1 < len(words):
			i++
			dir = resolve(dir, words[i])
		case w == "-c":
			i++
		case !strings.HasPrefix(w, "-"):
			return dir, w == "push"
		}
	}
	return "", false
}

// unverified は、G5に合格した内容のまま公開されるかを確かめ、違えば理由を返す。
func unverified(dir string, tasks []task) string {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	for _, t := range tasks {
		if own, err := git(t.root, "rev-parse", "--show-toplevel"); err != nil || own != top || !t.current() {
			continue
		}
		if t.state.Gates["g5"].Status != statusPass {
			return fmt.Sprintf("%s はG5に合格していません。このまま公開しますか？", t.state.TaskID)
		}
		if !checkVerifiedContent(t.root, t.state.VerifiedTree).Passed {
			return fmt.Sprintf("%s は、ゲートで確かめた後に内容が変わっています。このまま公開しますか？", t.state.TaskID)
		}
	}
	return ""
}

// stopReason は、承認された作業がG4に合格する（または省略される）前に終わろうとしていれば、続けるように求める理由を返す。
// 利用者の判断を待つために終えることもあるため、求めるのはゲートの実行ごとに1回だけとする。
func stopReason(input hookInput, tasks []task) (string, error) {
	if input.StopHookActive || len(input.BackgroundTasks) > 0 {
		return "", nil
	}
	for _, t := range tasks {
		s := t.state
		if s.ApprovedDesign == nil || s.Gates["g4"].Status == statusPass || s.StoppedAt != "" || s.Reminded || !t.current() {
			continue
		}
		s.Reminded = true
		gate := "G3"
		if s.Gates["g3"].Status == statusPass {
			gate = "G4"
		}
		return fmt.Sprintf("%s は%sに合格していません。作業を続けてください。利用者の判断が必要な場合や、別の話題に答えただけの場合は、%sに合格していないことを伝えて終えてください", s.TaskID, gate, gate), s.save(t.workDir)
	}
	return "", nil
}

func currentBranch(root string) (string, error) {
	branch, err := git(root, "symbolic-ref", "--short", "HEAD")
	return strings.TrimSpace(branch), err
}

func resolve(dir, path string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
