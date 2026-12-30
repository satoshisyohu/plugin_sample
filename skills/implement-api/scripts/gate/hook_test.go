package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hook は、hookを1回実行して出力を返す。
func hook(t *testing.T, root string, input map[string]any) string {
	t.Helper()
	input["cwd"] = root
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runHook(bytes.NewReader(data), &out, root); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func bash(t *testing.T, root, command string) string {
	t.Helper()
	return hook(t, root, map[string]any{"hook_event_name": "PreToolUse", "tool_input": map[string]any{"command": command}})
}

// expectOutput は、want が空なら、何も出力しないことを確かめる。
func expectOutput(t *testing.T, label, got, want string) {
	t.Helper()
	if want == "" && got != "" || !strings.Contains(got, want) {
		t.Errorf("%s: 期待値 %q、出力 %q", label, want, got)
	}
}

func TestHookOnCommands(t *testing.T) {
	const ask, deny = `"permissionDecision":"ask"`, `"permissionDecision":"deny"`
	root := newProject(t)
	start(t, root)
	other := newProject(t)
	for command, want := range map[string]string{
		"git push":                                            ask,
		"git status && git -c a=b push -u o x":                ask,
		"GH_TOKEN=x gh pr create --fill":                      ask,
		"glab mr create":                                      ask,
		"cd " + other + " && git push":                        "",
		"git -C " + other + " push":                           "",
		"git commit -m 'push later'":                          "",
		"git stash; echo push":                                "",
		"gh pr view":                                          "",
		"go run -C /p/scripts/gate . -project /a approve T-1": ask,
		"go run -C /p/scripts/gate . -project /a reset T-1":   ask,
		"go run -C /p/scripts/gate . -project /a g2 T-1":      "",
		`go run -C /p/scripts/gate . -project /a -skip "誤りのため" g4 T-1`: ask,
		"go run -C /p/scripts/gate . -project /a -skip=x g4 T-1":       ask,
		"echo {} > .work/T-1/review.json":                              deny,
		"git reset HEAD":                                               "",
		"rm -rf .work/T-1":                                             ask,
		"echo {} > .work/T-1/state.json":                               deny,
		"sed -i '' s/a/b/ .work/T-1/gates/g3.json":                     deny,
		"cat .work/T-1/gates/g3.json 2>/dev/null":                      "",
		"grep x .work/T-1/state.json > /tmp/out.txt":                   "",
		"cp .work/T-1/design.md /tmp/design.md":                        "",
	} {
		expectOutput(t, command, bash(t, root, command), want)
	}
}

func TestHookAllowsVerifiedPush(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	expect(t, root, "g3", exitPass, "")
	reviewed(t, root)
	expectOutput(t, "G5の前", bash(t, root, "git push"), "G5に合格していません")
	commit(t, root)
	expect(t, root, "g5", exitPass, "")
	expectOutput(t, "G5の後", bash(t, root, "git push"), "")
	write(t, root, "src/main/java/A.java", "later")
	commit(t, root)
	expectOutput(t, "G5の後の変更", bash(t, root, "git push"), "内容が変わっています")
	gitRun(t, root, "switch", "-q", "-c", "other")
	expectOutput(t, "別のブランチ", bash(t, root, "git push"), "")
}

func TestHookOnWrites(t *testing.T) {
	root := newProject(t)
	start(t, root)
	for _, tc := range []struct{ agent, file, want string }{
		{"", ".work/T-1/state.json", "deny"},
		{"springboot-dev:unit-tester", ".work/T-1/gates/g3.json", "deny"},
		{"", ".work/T-1/design.md", ""},
		{"", ".work/T-1/review.json", "レビューの担当だけ"},
		{"springboot-dev:code-reviewer", ".work/T-1/review.json", ""},
		{"springboot-dev:code-reviewer", "src/main/java/A.java", "deny"},
		{"other:code-reviewer", "src/main/java/A.java", ""},
		{"springboot-dev:api-implementer", "src/test/java/NewTest.java", "はテストです"},
		{"springboot-dev:api-implementer", configPath, "は判定の基準です"},
		{"springboot-dev:api-implementer", "src/main/java/A.java", ""},
		{"springboot-dev:unit-tester", "src/test/java/NewTest.java", ""},
		{"", configPath, ""},
	} {
		got := hook(t, root, map[string]any{"hook_event_name": "PreToolUse", "agent_type": tc.agent,
			"tool_input": map[string]any{"file_path": filepath.Join(root, tc.file)}})
		expectOutput(t, tc.agent+" "+tc.file, got, tc.want)
	}
}

func TestHookOnStop(t *testing.T) {
	stop := func(root string, extra map[string]any) string {
		input := map[string]any{"hook_event_name": "Stop"}
		for k, v := range extra {
			input[k] = v
		}
		return hook(t, root, input)
	}
	root := newProject(t)
	expect(t, root, "g0", exitPass, "")
	expect(t, root, "g1", exitPass, "")
	expectOutput(t, "承認待ち", stop(root, nil), "")
	expect(t, root, "approve", exitPass, "")
	expectOutput(t, "担当の作業中", stop(root, map[string]any{"background_tasks": []any{map[string]any{"type": "subagent"}}}), "")
	expectOutput(t, "すでに求めた後", stop(root, map[string]any{"stop_hook_active": true}), "")
	expectOutput(t, "承認の後", stop(root, nil), `"decision":"block"`)
	expectOutput(t, "2回目", stop(root, nil), "")

	addFailingTest(t, root)
	expect(t, root, "g2", exitPass, "")
	expectOutput(t, "G2の後", stop(root, nil), "T-1 はG3に合格していません")
	setResult(t, root, "NewTest", "")
	expect(t, root, "g3", exitPass, "")
	expectOutput(t, "G3の後", stop(root, nil), "T-1 はG4に合格していません")
	reviewed(t, root)
	expectOutput(t, "G4の後", stop(root, nil), "")

	write(t, root, "broken-lint", "")
	for range maxFailures {
		var out bytes.Buffer
		run([]string{"-project", root, "g3", "T-1"}, &out)
	}
	expectOutput(t, "停止中", stop(root, nil), "")
}

// 絞り込みのスクリプトが、必要な入力を落とさず、無関係なプロジェクトでは何もしないことを確かめる。
func TestHookScript(t *testing.T) {
	runScript := func(root, command string) string {
		cmd := exec.Command("sh", "../../../../hooks/run.sh")
		cmd.Env = append(cmd.Environ(), "CLAUDE_PROJECT_DIR="+root)
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse","cwd":"` + root + `","tool_input":{"command":"` + command + `"}}`)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	root := newProject(t)
	expectOutput(t, "作業がない", runScript(root, "git push"), "")
	start(t, root)
	expectOutput(t, "作業中", runScript(root, "git push"), `"permissionDecision":"ask"`)
	expectOutput(t, "無関係なコマンド", runScript(root, "ls"), "")
}
