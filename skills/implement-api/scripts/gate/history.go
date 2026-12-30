package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	historyFile = "history.jsonl"
	// maxDetail は、1つの検査について残す説明の長さ。全文は gates/ のログにある。
	maxDetail = 500
)

// historyEntry は、ゲートなどを1回実行した記録。
// state.json と gates/ は実行のたびに上書きされるため、つまずいた経過を後から調べられるように追記で残す。
type historyEntry struct {
	Time    time.Time     `json:"time"`
	Command string        `json:"command"`
	Result  string        `json:"result"`
	Seconds float64       `json:"seconds"`
	Failed  []failedItem  `json:"failed,omitempty"`
	Lines   *changedLines `json:"lines,omitempty"`
	Review  *reviewRecord `json:"review,omitempty"`
}

type failedItem struct {
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// changedLines は、その時点の変更行数。
type changedLines struct {
	Main  int `json:"main"`
	Tests int `json:"tests"`
}

func newHistoryEntry(command string, started time.Time, code int, checks []Check) historyEntry {
	now := time.Now()
	e := historyEntry{Time: now.UTC(), Command: command, Result: resultNames[code], Seconds: now.Sub(started).Round(100 * time.Millisecond).Seconds()}
	for _, c := range checks {
		if !c.Passed {
			e.Failed = append(e.Failed, failedItem{c.Name, truncate(c.Detail, maxDetail)})
		}
		if c.Lines != nil {
			e.Lines = c.Lines
		}
		if c.Review != nil {
			e.Review = c.Review
		}
	}
	return e
}

func (e historyEntry) failedNames() string {
	var names []string
	for _, f := range e.Failed {
		names = append(names, f.Name)
	}
	return strings.Join(names, "、")
}

func appendHistory(workDir string, e historyEntry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(workDir, historyFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

// readHistory は記録を古い順に返す。記録がなければ空を返す。
func readHistory(workDir string) ([]historyEntry, error) {
	var entries []historyEntry
	err := eachLine(filepath.Join(workDir, historyFile), func(line []byte) error {
		var e historyEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		entries = append(entries, e)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func eachLine(path string, handle func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(nil, 64<<20) // 会話の記録では、1行が大きくなることがある
	for s.Scan() {
		if err := handle(s.Bytes()); err != nil {
			return err
		}
	}
	return s.Err()
}

func truncate(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
