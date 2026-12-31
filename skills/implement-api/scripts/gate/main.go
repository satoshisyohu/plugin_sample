// gate は、フェーズの合否を決定論的に判定するコマンドです。
//
//	go run -C <このフォルダ> . -project <プロジェクトのルート> <g0|g1|approve|g2|g3|g4|g5|reset> <task-id>
//
// 終了コードは 0=合格、1=不合格、2=使い方や環境の誤り、3=人の判断待ちです。
// go run 経由では 0 以外がすべて 1 になるため、区別が必要な場合は最終行の RESULT を見ます。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	exitPass  = 0
	exitFail  = 1
	exitError = 2
	exitStop  = 3

	// maxFailures 回続けて不合格になったゲートは停止し、人に判断を求める。
	maxFailures = 3
)

// gateOrder は実行順。前のゲートに合格していなければ次へ進めない。
var gateOrder = []string{"g0", "g1", "g2", "g3", "g4", "g5"}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "hook" {
		if err := runHook(os.Stdin, os.Stdout, os.Getenv("CLAUDE_PROJECT_DIR")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(exitFail)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout))
}

func run(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	fs.SetOutput(out)
	project := fs.String("project", "", "プロジェクトのルート（必須）")
	noBehaviorChange := fs.Bool("no-behavior-change", false, "G2で、動作を変えない変更として判定する")
	small := fs.Bool("small", false, "G0で、小さな変更のための軽量版として始める")
	target := fs.String("target", "", "G5の比較先。積み重ねたPRで、1つ前のブランチを指定する")
	var skip string
	fs.Func("skip", "G4を省略する理由。利用者が省略を決めた場合だけ指定する", func(reason string) error {
		if skip = strings.TrimSpace(reason); skip == "" {
			return errors.New("省略する理由を書いてください")
		}
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return finish(out, exitError)
	}
	if *project == "" || fs.NArg() != 2 {
		fmt.Fprintln(out, "使い方: gate -project <dir> [-small] [-no-behavior-change] [-target <branch>] [-skip <理由>] <g0|g1|approve|g2|g3|g4|g5|reset> <task-id>")
		return finish(out, exitError)
	}
	code, err := execute(*project, strings.ToLower(fs.Arg(0)), fs.Arg(1), options{*small, *noBehaviorChange, *target, skip}, out)
	if err != nil {
		fmt.Fprintln(out, "エラー:", err)
	}
	return finish(out, code)
}

var resultNames = map[int]string{exitPass: "PASS", exitFail: "FAIL", exitError: "ERROR", exitStop: "STOP"}

func finish(out io.Writer, code int) int {
	fmt.Fprintln(out, "RESULT:", resultNames[code])
	return code
}

type options struct {
	small            bool
	noBehaviorChange bool
	target           string
	skip             string // G4を省略する理由
}

func execute(project, command, taskID string, opts options, out io.Writer) (int, error) {
	started := time.Now()
	root, err := filepath.Abs(project)
	if err != nil {
		return exitError, err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return exitError, fmt.Errorf("プロジェクトのフォルダがありません: %s", root)
	}
	if !taskIDPattern.MatchString(taskID) {
		return exitError, fmt.Errorf("task-id に使えるのは英数字と . _ - だけです: %q", taskID)
	}
	workDir := filepath.Join(root, ".work", taskID)

	index := gateIndex(command)
	if index < 0 && command != "reset" && command != "approve" {
		return exitError, fmt.Errorf("不明なコマンドです: %s", command)
	}
	if opts.skip != "" && command != "g4" {
		return exitError, errors.New("省略できるのは g4 だけです")
	}

	if opts.small && command != "g0" {
		return exitError, errors.New("-small は g0 だけで指定します")
	}

	state, err := loadState(workDir)
	if errors.Is(err, os.ErrNotExist) {
		if command != "g0" {
			return exitError, errors.New("このタスクはまだ始まっていません。先に g0 を実行してください")
		}
		state = &State{TaskID: taskID, Gates: map[string]GateState{}}
	} else if err != nil {
		return exitError, err
	}

	if command == "reset" {
		if err := acceptCriteria(root, state, out); err != nil {
			return exitError, err
		}
		state.reset()
		if err := state.save(workDir); err != nil {
			return exitError, err
		}
		return exitPass, appendHistory(workDir, newHistoryEntry(command, started, exitPass, nil))
	}
	if state.StoppedAt != "" && !(state.StoppedAt == "g4" && opts.skip != "") {
		return exitStop, fmt.Errorf("%s が%d回続けて不合格になり、停止しています。人が原因を確認してから reset してください", state.StoppedAt, maxFailures)
	}
	if command == "approve" && state.Gates["g1"].Status != statusPass {
		return exitError, errors.New("g1 に合格していないため、承認を記録できません")
	}
	if index > gateIndex("g1") && state.ApprovedDesign == nil {
		return exitError, errors.New("設計がまだ承認されていません。利用者の承認を得てから approve を実行してください")
	}
	if index > 0 {
		if prev := gateOrder[index-1]; state.Gates[prev].Status != statusPass {
			return exitError, fmt.Errorf("%s に合格していないため、%s は実行できません", prev, command)
		}
	}

	config, configErr := loadConfig(root)
	if configErr != nil && command != "g0" {
		return exitError, configErr
	}

	if command == "approve" {
		checks, err := approve(root, workDir, config, state)
		if err != nil {
			return exitError, err
		}
		code := exitPass
		if !report(out, command, checks) {
			code = exitFail
		} else if err := state.save(workDir); err != nil {
			return exitError, err
		}
		return code, appendHistory(workDir, newHistoryEntry(command, started, code, checks))
	}

	if command == "g0" {
		if err := state.setSmall(opts.small); err != nil {
			return exitError, err
		}
	}

	// 途中で中断されても以前の合格が残らないよう、実行前に取り消しておく。
	state.begin(index)
	state.Branch, _ = currentBranch(root)
	if err := state.save(workDir); err != nil {
		return exitError, err
	}

	logDir := filepath.Join(workDir, "gates")
	var checks []Check
	if command == "g0" {
		checks = preflight(root, taskID, config, configErr, state)
	} else {
		checks = []Check{checkCriteria(root, config, state.Criteria)}
		if command != "g1" {
			checks = append(checks, checkApproval(workDir, state))
		}
		// 緩められたコマンドや、承認されていない設計で検査しても、判定にならない。
		if allPassed(checks) {
			checks = append(checks, runGate(command, root, workDir, config, state, opts)...)
		}
	}

	passed := report(out, command, checks)
	state.finish(command, passed)
	if passed && opts.skip != "" {
		state.Gates[command] = GateState{Status: statusPass, Skipped: opts.skip}
		state.StoppedAt = ""
	}
	if err := writeJSON(filepath.Join(logDir, command+".json"), Result{Gate: command, Passed: passed, Checks: checks}); err != nil {
		return exitError, err
	}
	if err := state.save(workDir); err != nil {
		return exitError, err
	}

	code := exitFail
	switch {
	case passed:
		code = exitPass
	case state.StoppedAt != "":
		code = exitStop
	}
	entry := newHistoryEntry(command, started, code, checks)
	if code == exitFail && index >= gateIndex("g2") && index <= gateIndex("g4") && state.Gates[command].Failures == maxFailures-1 {
		if err := askForPremise(out, workDir, entry); err != nil {
			return exitError, err
		}
	}
	if err := appendHistory(workDir, entry); err != nil {
		return exitError, err
	}
	if code == exitStop {
		return code, fmt.Errorf("%s が%d回続けて不合格になりました。人の判断が必要です", command, maxFailures)
	}
	return code, nil
}

func runGate(command, root, workDir string, config *Config, state *State, opts options) []Check {
	logDir := filepath.Join(workDir, "gates")
	switch command {
	case "g1":
		checks := designChecks(root, workDir, config, state)
		if allPassed(checks) && state.Small && config.SmallChangeApproval == approvalAfter {
			checks = append(checks, recordUnapproved(workDir, state))
		}
		return checks
	case "g2":
		if opts.noBehaviorChange {
			d, err := loadDesign(workDir)
			if err == nil {
				err = errors.Join(d.checkNoBehaviorChange(), removeOldReport(filepath.Join(root, config.Coverage.Report), config))
			}
			if err != nil {
				return []Check{newCheck("動作を変えない変更", err)}
			}
			checks := redChecks(root, logDir, config, state, true)
			if allPassed(checks) {
				state.NoBehaviorChange = true
				checks = append(checks, recordBaseline(root, logDir, config, d, state))
			}
			return checks
		}
		state.NoBehaviorChange = false
		return redChecks(root, logDir, config, state, false)
	case "g3":
		// 検査の途中で変えられた場合も分かるよう、検査を始める前の内容を記録する。
		tree, err := recordTree(root)
		if err != nil {
			return []Check{newCheck("確かめる内容の記録", err)}
		}
		if err := removeReview(workDir); err != nil {
			return []Check{newCheck("前回のレビューの削除", err)}
		}
		if err := os.RemoveAll(filepath.Join(logDir, failuresDir)); err != nil {
			return []Check{newCheck("前回の失敗の削除", err)}
		}
		checks := greenChecks(root, logDir, tree, config, state)
		if allPassed(checks) {
			state.VerifiedTree = tree
			if err := prepareReview(root, workDir, tree, config, state); err != nil {
				checks = append(checks, newCheck("レビューする差分", err))
			}
		}
		return checks
	case "g4":
		if opts.skip != "" {
			return []Check{skippedReview(opts.skip)}
		}
		return reviewChecks(root, workDir, config, state)
	default:
		checks := mergeRequestChecks(root, config, state, opts.target)
		if reason := state.Gates["g4"].Skipped; reason != "" {
			checks = append(checks, skippedReview(reason)) // PRを見る人に伝えられるよう、最後にもう一度出す
		}
		if state.Unapproved {
			checks = append(checks, Check{Name: "承認なしの設計", Passed: true, Detail: "利用者は、設計を実装の前に承認していません。MRの本文に書いてください"})
		}
		return checks
	}
}

// askForPremise は、停止する前の最後の実行の前に、同じ考え方での修正の繰り返しを見直させる。
// 見直した内容の良し悪しは判定できないため、記録は求めず、必要なときに必ず目に入るようにする。
func askForPremise(out io.Writer, workDir string, now historyEntry) error {
	entries, err := readHistory(workDir)
	if err != nil {
		return err
	}
	previous := "記録なし"
	for _, e := range entries {
		if e.Command == now.Command && len(e.Failed) > 0 {
			previous = e.failedNames()
		}
	}
	fmt.Fprintf(out, `%s が%d回続けて不合格です。次に不合格になると停止します。
前回の不合格: %s
今回の不合格: %s
次の修正の前に、これまでの修正が共通して前提にしていたことを1文で書き出してください。
その前提が誤りなら結果が変わる事実を1つ選び、コードを実行するかログを読んで確かめてから直してください。
`, now.Command, maxFailures-1, previous, now.failedNames())
	return nil
}

// acceptCriteria は、判定の基準の変更を、利用者が認めたものとして受け入れる。
// 以前の合格は古い基準によるものなので、G0からやり直させる。
func acceptCriteria(root string, state *State, out io.Writer) error {
	if state.Criteria == nil {
		return nil
	}
	config, err := loadConfig(root)
	if err != nil {
		return err
	}
	changed, err := changedCriteria(root, config, state.Criteria)
	if err != nil || len(changed) == 0 {
		return err
	}
	fmt.Fprintln(out, "判定の基準の変更を受け入れました。G0からやり直してください:"+orNone(changed))
	state.Criteria = nil
	for name, g := range state.Gates {
		g.Status = ""
		state.Gates[name] = g
	}
	return nil
}

func gateIndex(name string) int {
	for i, g := range gateOrder {
		if g == name {
			return i
		}
	}
	return -1
}

func report(out io.Writer, gate string, checks []Check) bool {
	passed := len(checks) > 0
	for _, c := range checks {
		mark := "OK"
		if !c.Passed {
			mark, passed = "NG", false
		}
		fmt.Fprintf(out, "[%s] %s: %s\n", mark, gate, c.Name)
		if c.Detail != "" {
			fmt.Fprintln(out, c.Detail)
		}
		if !c.Passed && c.Log != "" {
			fmt.Fprintln(out, "ログ:", c.Log)
		}
	}
	return passed
}
