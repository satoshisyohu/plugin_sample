package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reviewPathT1 = ".work/T-1/" + reviewFile

// setReview は、すべての観点を確かめたレビューの結果を用意する。
func setReview(t *testing.T, root string, findings ...finding) {
	t.Helper()
	var checked []map[string]string
	for _, a := range reviewAspects {
		checked = append(checked, map[string]string{"aspect": a, "basis": "読んだ"})
	}
	data, err := json.Marshal(map[string]any{"checked": checked, "findings": append([]finding{}, findings...)})
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, reviewPathT1, string(data))
}

// verified は、本体を1つ加えて、G3まで合格させる。
func verified(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	implemented(t, root)
	write(t, root, "src/main/java/A.java", "class A {\n  void a() {}\n}\n")
	expect(t, root, "g3", exitPass, "")
	return root
}

func sample(severity string) finding {
	return finding{severity, "design", "src/main/java/A.java", "void a() {}", "CM-05", "使われていない", "消す"}
}

func gate(root string, args ...string) (int, string) {
	var out bytes.Buffer
	code := run(append([]string{"-project", root}, args...), &out)
	return code, out.String()
}

func TestReview(t *testing.T) {
	root := verified(t)
	diff, err := os.ReadFile(filepath.Join(root, ".work/T-1/gates", changesFile))
	if err != nil || !strings.Contains(string(diff), "+  void a() {}") {
		t.Errorf("差分 %s %v", diff, err)
	}
	expect(t, root, "g5", exitError, "g4 に合格していない")
	setReview(t, root, sample(severityLow))
	expect(t, root, "g4", exitPass, "軽微な指摘 1件\n- src/main/java/A.java:2（CM-05）: 使われていない → 消す")
	setReview(t, root, sample(severityHigh))
	expect(t, root, "g4", exitFail, "[NG] g4: 重大な指摘")

	entries := history(t, root)
	if r := entries[len(entries)-1].Review; r == nil || *r != (reviewRecord{High: 1}) {
		t.Errorf("記録 %+v", r)
	}

	// 直した後は、レビューもやり直す。
	write(t, root, "src/main/java/A.java", "class A {}\n")
	expect(t, root, "g4", exitFail, "A.java（内容が違う）")
	expect(t, root, "reset", exitPass, "")
	expect(t, root, "g3", exitPass, "")
	expect(t, root, "g4", exitFail, "レビューの結果を読めません")
}

func TestReviewProblems(t *testing.T) {
	root := verified(t)
	for _, tc := range map[string]struct {
		change func(f *finding)
		want   string
	}{
		"重大さ":     {func(f *finding) { f.Severity = "critical" }, "severity は high か low"},
		"観点":      {func(f *finding) { f.Aspect = "x" }, "観点が正しくありません"},
		"説明がない":   {func(f *finding) { f.Suggestion = " " }, "problem と suggestion"},
		"ないルール":   {func(f *finding) { f.Rule = "CM-99" }, "CM-99"},
		"ないコード":   {func(f *finding) { f.Quote = "void b() {}" }, "引用した行がファイルにありません"},
		"引用がない":   {func(f *finding) { f.Quote = "" }, "引用した行がファイルにありません"},
		"プロジェクト外": {func(f *finding) { f.File = "../x" }, "引用した行がファイルにありません"},
	} {
		f := sample(severityLow)
		tc.change(&f)
		setReview(t, root, f)
		expect(t, root, "g4", exitFail, tc.want)
		expect(t, root, "reset", exitPass, "")
	}
	for body, want := range map[string]string{
		`{"checked": [], "findings": []}`: "design で確かめた内容がありません",
		`{"checked": []}`:                 "findings がありません",
		`{"result": "ok"}`:                "unknown field",
	} {
		write(t, root, reviewPathT1, body)
		expect(t, root, "g4", exitFail, want)
		expect(t, root, "reset", exitPass, "")
	}
}

func TestSkippingReview(t *testing.T) {
	root := verified(t)
	setReview(t, root, sample(severityHigh))
	for _, code := range []int{exitFail, exitFail, exitStop, exitStop} {
		expect(t, root, "g4", code, "")
	}
	for _, args := range [][]string{{"-skip", " ", "g4", "T-1"}, {"-skip", "理由", "g3", "T-1"}} {
		if code, out := gate(root, args...); code != exitError {
			t.Errorf("%v: 終了コード %d\n%s", args, code, out)
		}
	}

	// 3回の不合格で停止した後でも、理由を書けば進める。
	if code, out := gate(root, "-skip", "意図した空のメソッドのため", "g4", "T-1"); code != exitPass {
		t.Fatalf("終了コード %d\n%s", code, out)
	}
	entries := history(t, root)
	if r := entries[len(entries)-1].Review; r == nil || r.Skipped != "意図した空のメソッドのため" {
		t.Errorf("記録 %+v", r)
	}
	commit(t, root)
	expect(t, root, "g5", exitPass, "[OK] g5: レビューの省略\n理由: 意図した空のメソッドのため")

	// 内容を変えてG3からやり直したら、省略も取り消す。
	expect(t, root, "g3", exitPass, "")
	expect(t, root, "g5", exitError, "g4 に合格していない")
	if code, out := gate(root, "-skip", "急ぐため", "g4", "T-1"); code != exitPass { // レビューせずに省略することもできる
		t.Errorf("終了コード %d\n%s", code, out)
	}
}

func TestSkippingRequiresEarlierGates(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	if code, out := gate(root, "-skip", "急ぐため", "g4", "T-1"); code != exitError || !strings.Contains(out, "g3 に合格していない") {
		t.Errorf("終了コード %d\n%s", code, out)
	}
}
