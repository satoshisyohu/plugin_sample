package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

const (
	statusRunning = "running"
	statusPass    = "pass"
	statusFail    = "fail"
)

var taskIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// State はタスクの進行状況。更新するのはこのコマンドだけとする。
type State struct {
	TaskID     string `json:"taskId"`
	BaseCommit string `json:"baseCommit"`         // 作業開始時のコミット
	Branch     string `json:"branch,omitempty"`   // 最後にゲートを実行したブランチ
	Small      bool   `json:"small,omitempty"`    // 小さな変更のための軽量版で進めているかどうか
	Reminded   bool   `json:"reminded,omitempty"` // 途中で終わらないよう、hookが求めたかどうか
	StoppedAt  string `json:"stoppedAt,omitempty"`
	// RedConfirmed は、新しいテストが未実装のために失敗することを確認済みかどうか。
	// 実装後に足したテストは最初から成功するため、確認は1タスクにつき1回だけとする。
	RedConfirmed   bool              `json:"redConfirmed"`
	TestSnapshot   map[string]string `json:"testSnapshot,omitempty"`   // G2に合格したときのテストのハッシュ
	Criteria       map[string]string `json:"criteria,omitempty"`       // G0に初めて合格したときの、判定の基準のハッシュ
	ApprovedDesign map[string]string `json:"approvedDesign,omitempty"` // 利用者が承認した設計書の、節ごとのハッシュ
	// Unapproved は、ApprovedDesign が、利用者の承認ではなく、承認を待たない設定によって記録されたかどうか。
	Unapproved   bool   `json:"unapproved,omitempty"`
	VerifiedTree string `json:"verifiedTree,omitempty"` // G3に合格したときの内容（gitのツリー）
	// NoBehaviorChange は、最後のG2が、動作を変えない変更として判定したかどうか。
	NoBehaviorChange bool `json:"noBehaviorChange,omitempty"`
	// Untested は、変更前のテストが実行していない行を、テストなしで変えると利用者が決めた理由。
	Untested string               `json:"untested,omitempty"`
	Gates    map[string]GateState `json:"gates"`
}

type GateState struct {
	Status   string `json:"status"`
	Failures int    `json:"failures"`          // 続けて不合格になった回数
	Skipped  string `json:"skipped,omitempty"` // 利用者の判断で省略した理由（G4だけ）
}

// Check はゲート内の1項目の結果。
type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
	Log    string `json:"log,omitempty"`
	// Lines は、変更行数を調べる検査だけが持つ。
	Lines *changedLines `json:"lines,omitempty"`
	// Review は、G4だけが持つ。
	Review *reviewRecord `json:"review,omitempty"`
}

type Result struct {
	Gate   string  `json:"gate"`
	Passed bool    `json:"passed"`
	Checks []Check `json:"checks"`
}

func statePath(workDir string) string { return filepath.Join(workDir, "state.json") }

func loadState(workDir string) (*State, error) {
	data, err := os.ReadFile(statePath(workDir))
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("state.json を読み込めません: %w", err)
	}
	if s.Gates == nil {
		s.Gates = map[string]GateState{}
	}
	return &s, nil
}

func (s *State) save(workDir string) error { return writeJSON(statePath(workDir), s) }

// begin は実行するゲートと、それ以降のゲートの合格を取り消す。不合格の回数は残す。
func (s *State) begin(index int) {
	s.Reminded = false
	for i, name := range gateOrder[index:] {
		g := s.Gates[name]
		g.Status, g.Skipped = "", ""
		if i == 0 {
			g.Status = statusRunning
		}
		s.Gates[name] = g
	}
}

// cancelAfter は、指定したゲートより後のゲートの合格を取り消す。
func (s *State) cancelAfter(gate string) {
	for _, name := range gateOrder[gateIndex(gate)+1:] {
		g := s.Gates[name]
		g.Status, g.Skipped = "", ""
		s.Gates[name] = g
	}
}

func (s *State) finish(gate string, passed bool) {
	if passed {
		s.Gates[gate] = GateState{Status: statusPass}
		return
	}
	g := s.Gates[gate]
	g.Status = statusFail
	g.Failures++
	s.Gates[gate] = g
	// G0の不足は最初から人が補うものなので、回数による停止の対象にしない。
	if gate != "g0" && g.Failures >= maxFailures {
		s.StoppedAt = gate
	}
}

func (s *State) reset() {
	s.StoppedAt = ""
	for name, g := range s.Gates {
		g.Failures = 0
		s.Gates[name] = g
	}
}

// writeJSON は書き込み途中のファイルが残らないよう、一時ファイルから置き換える。
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
