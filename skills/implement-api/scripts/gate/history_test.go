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
	line := func(id, agent, model string, at time.Time, output int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"attributionAgent":%q,"isSidechain":%t,`+
			`"message":{"id":%q,"model":%q,"usage":{"input_tokens":1000,"cache_read_input_tokens":20000,"cache_creation_input_tokens":3000,`+
			`"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":2000},"output_tokens":%d}}}`+"\n",
			at.Format(time.RFC3339Nano), agent, agent != "", id, model, output)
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
		line("before", "", "claude-opus-5-6", from.Add(-time.Minute), 1000),
		line("a", "", "claude-opus-5-6", from, 1000), line("a", "", "claude-opus-5-6", from, 1000), // 同じ応答が2行に分かれる
		line("b", "", "claude-opus-5-6", through, 500),
		line("after", "", "claude-opus-5-6", through.Add(time.Minute), 1000))
	put(filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents/agent-x.jsonl"),
		line("c", "p:unit-tester", "claude-haiku-5-5", through, 700), line("d", "p:unit-tester", "unknown-model", through, 7),
		line("e", "p:unit-tester", "<synthetic>", through, 0))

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
	// main：入力 (1000 + 1000×1.25 + 2000×2)×2回×$4、読み取り 20000×2回×$0.20、出力 1500×$20（100万トークンあたり）
	const want = `{"main":{"usd":0.0880,"models":{"claude-opus-5-6":{"usd":0.0880,"calls":2,"input":2000,"cacheRead":40000,` +
		`"cacheWrite5m":2000,"cacheWrite1h":4000,"output":1500}}},` +
		`"p:unit-tester":{"usd":0.0012,"unpricedCalls":1,"models":{` +
		`"claude-haiku-5-5":{"usd":0.0012,"calls":1,"input":1000,"cacheRead":20000,"cacheWrite5m":1000,"cacheWrite1h":2000,"output":700},` +
		`"unknown-model":{"usd":0.0000,"unpricedCalls":1,"calls":1,"input":1000,"cacheRead":20000,"cacheWrite5m":1000,"cacheWrite1h":2000,"output":7}}}}`
	if string(got) != want || len(usage.Sessions) != 1 {
		t.Errorf("集計 %s（会話 %d件）\n期待値 %s", got, len(usage.Sessions), want)
	}
	if total := fmt.Sprintf("%.4f %d", usage.USD, usage.Unpriced); total != "0.0892 1" {
		t.Errorf("合計 %s", total)
	}
}

func TestResponseCost(t *testing.T) {
	const million = 1_000_000
	for _, c := range []struct {
		name, model string
		usage       responseUsage
		want        string
	}{
		{"日付つきのモデル名", "claude-haiku-4-5-20251001", responseUsage{Output: million}, "5.0000 true"},
		{"長い入力", "claude-haiku-5-5", responseUsage{Input: 1, CacheRead: 100_000, Output: million}, "2.5050 true"},
		{"長い入力の境目", "claude-haiku-5-5", responseUsage{CacheRead: 100_000, Output: million}, "0.5010 true"},
		{"高速モードと地域の指定", "claude-opus-5-5", responseUsage{CacheRead: million, Output: million, Speed: "fast", Geo: "us"}, "44.4400 true"},
		{"高速モードのないモデル", "claude-sonnet-5-6", responseUsage{Output: million, Speed: "fast"}, "0.0000 false"},
		{"ほかのクラウドのモデル名", "us.anthropic.claude-opus-5-6", responseUsage{Output: million}, "0.0000 false"},
	} {
		usd, ok := responseCost(c.model, c.usage)
		if got := fmt.Sprintf("%.4f %t", usd, ok); got != c.want {
			t.Errorf("%s: %s（期待値 %s）", c.name, got, c.want)
		}
	}
}

func TestHookProtectsHistory(t *testing.T) {
	root := newProject(t)
	start(t, root)
	expectOutput(t, "追記", bash(t, root, "echo x >> .work/T-1/history.jsonl"), "deny")
	expectOutput(t, "読み取り", bash(t, root, "cat .work/T-1/usage.json"), "")
}
