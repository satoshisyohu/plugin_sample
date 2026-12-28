package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func history(t *testing.T, root string) []historyEntry {
	t.Helper()
	entries, err := readHistory(filepath.Join(root, ".work/T-1"))
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// 不合格の後に合格しても、つまずいた経過が残ることを確かめる。
func TestHistoryKeepsFailures(t *testing.T) {
	root := newProject(t)
	start(t, root)
	addFailingTest(t, root)
	write(t, root, "broken-compile", strings.Repeat("あ", maxDetail))
	expect(t, root, "g2", exitFail, "")
	remove(t, root, "broken-compile")
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g5", exitError, "")
	write(t, root, "broken-lint", "")
	for _, code := range []int{exitFail, exitFail, exitStop} {
		expect(t, root, "g3", code, "")
	}
	expect(t, root, "reset", exitPass, "")

	var got []string
	entries := history(t, root)
	for _, e := range entries {
		got = append(got, e.Command+" "+e.Result)
	}
	want := "g0 PASS, g1 PASS, approve PASS, g2 FAIL, g2 PASS, g3 FAIL, g3 FAIL, g3 STOP, reset PASS"
	if strings.Join(got, ", ") != want {
		t.Fatalf("記録 %v\n期待値 %s", got, want)
	}
	if f := entries[3].Failed; len(f) != 1 || f[0].Name != "compile" {
		t.Errorf("失敗した検査 %+v", f)
	}
	if l := entries[4].Lines; l == nil || l.Tests == 0 {
		t.Errorf("G2の行数 %+v", l)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("あいう", 2); got != "あい…" {
		t.Error(got)
	}
	if got := truncate("あい", 2); got != "あい" {
		t.Error(got)
	}
}

func TestUsage(t *testing.T) {
	root := newProject(t)
	start(t, root)
	entries := history(t, root)
	from, through := entries[0].Time, entries[len(entries)-1].Time

	transcript := filepath.Join(t.TempDir(), "s1.jsonl")
	line := func(id, agent string, at time.Time, output int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"attributionAgent":%q,"isSidechain":%t,`+
			`"message":{"id":%q,"model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":%d}}}`+"\n",
			at.Format(time.RFC3339Nano), agent, agent != "", id, output)
	}
	put := func(path string, lines ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(transcript,
		`{"type":"user","message":{"content":"形式の違う行"}}`+"\n", "壊れた行\n",
		line("before", "", from.Add(-time.Minute), 1000),
		line("a", "", from, 10), line("a", "", from, 10), // 同じ応答が2行に分かれる
		line("b", "", through, 5),
		line("after", "", through.Add(time.Minute), 1000))
	put(filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents/agent-x.jsonl"), line("c", "p:unit-tester", through, 7))

	stop := func(session, path string) {
		hook(t, root, map[string]any{"hook_event_name": "Stop", "session_id": session, "transcript_path": path})
	}
	stop("s1", transcript)
	stop("s2", filepath.Join(t.TempDir(), "none.jsonl")) // 読めなくても、作業は止めない

	usage, err := loadUsage(filepath.Join(root, ".work/T-1", usageFile))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(usage.Sessions["s1"].Agents)
	const want = `{"main":{"m":{"calls":2,"input":2,"cacheRead":4,"cacheWrite":6,"output":15}},` +
		`"p:unit-tester":{"m":{"calls":1,"input":1,"cacheRead":2,"cacheWrite":3,"output":7}}}`
	if string(got) != want || len(usage.Sessions) != 1 {
		t.Errorf("集計 %s（会話 %d件）\n期待値 %s", got, len(usage.Sessions), want)
	}
}

func TestHookProtectsHistory(t *testing.T) {
	root := newProject(t)
	start(t, root)
	expectOutput(t, "追記", bash(t, root, "echo x >> .work/T-1/history.jsonl"), "deny")
	expectOutput(t, "読み取り", bash(t, root, "cat .work/T-1/usage.json"), "")
}
