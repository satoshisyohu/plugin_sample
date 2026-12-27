// gate は、フェーズの合否を決定論的に判定するコマンドです。
//
//	go run -C <このフォルダ> . -project <プロジェクトのルート> <g0|g2|g3|g5|reset> <task-id>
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
var gateOrder = []string{"g0", "g2", "g3", "g5"}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}

func run(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	fs.SetOutput(out)
	project := fs.String("project", "", "Spring Bootプロジェクトのルート（必須）")
	noBehaviorChange := fs.Bool("no-behavior-change", false, "G2で、動作を変えない変更として判定する")
	target := fs.String("target", "", "G5の比較先。積み重ねたPRで、1つ前のブランチを指定する")
	if err := fs.Parse(args); err != nil {
		return finish(out, exitError)
	}
	if *project == "" || fs.NArg() != 2 {
		fmt.Fprintln(out, "使い方: gate -project <dir> [-no-behavior-change] [-target <branch>] <g0|g2|g3|g5|reset> <task-id>")
		return finish(out, exitError)
	}
	code, err := execute(*project, strings.ToLower(fs.Arg(0)), fs.Arg(1), options{*noBehaviorChange, *target}, out)
	if err != nil {
		fmt.Fprintln(out, "エラー:", err)
	}
	return finish(out, code)
}

func finish(out io.Writer, code int) int {
	names := map[int]string{exitPass: "PASS", exitFail: "FAIL", exitError: "ERROR", exitStop: "STOP"}
	fmt.Fprintln(out, "RESULT:", names[code])
	return code
}

type options struct {
	noBehaviorChange bool
	target           string
}

func execute(project, command, taskID string, opts options, out io.Writer) (int, error) {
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
	if index < 0 && command != "reset" {
		return exitError, fmt.Errorf("不明なコマンドです: %s", command)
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
		state.reset()
		return exitPass, state.save(workDir)
	}
	if state.StoppedAt != "" {
		return exitStop, fmt.Errorf("%s が%d回続けて不合格になり、停止しています。人が原因を確認してから reset してください", state.StoppedAt, maxFailures)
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

	// 途中で中断されても以前の合格が残らないよう、実行前に取り消しておく。
	state.begin(index)
	if err := state.save(workDir); err != nil {
		return exitError, err
	}

	logDir := filepath.Join(workDir, "gates")
	var checks []Check
	switch command {
	case "g0":
		checks = preflight(root, taskID, config, configErr, state)
	case "g2":
		checks = redChecks(root, logDir, config, state, opts.noBehaviorChange)
	case "g3":
		checks = greenChecks(root, logDir, config, state)
	case "g5":
		checks = mergeRequestChecks(root, config, opts.target)
	}

	passed := report(out, command, checks)
	state.finish(command, passed)
	if err := writeJSON(filepath.Join(logDir, command+".json"), Result{Gate: command, Passed: passed, Checks: checks}); err != nil {
		return exitError, err
	}
	if err := state.save(workDir); err != nil {
		return exitError, err
	}

	switch {
	case passed:
		return exitPass, nil
	case state.StoppedAt != "":
		return exitStop, fmt.Errorf("%s が%d回続けて不合格になりました。人の判断が必要です", command, maxFailures)
	default:
		return exitFail, nil
	}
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
