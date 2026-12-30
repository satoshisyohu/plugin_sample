package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestMessageProblem(t *testing.T) {
	for message, want := range map[string]string{
		"feat: 取消APIを追加する":                                          "",
		"fix(notification): 二重送信を直す":                                "",
		"feat!: status を削除する\n\nBREAKING CHANGE: state を使う":         "",
		"feat(api)!: status を削除する":                                  "",
		"test: 追加する\n\n理由\n\nRefs: #1\nCo-Authored-By: a <a@x.com>": "",
		"取消APIを追加する":                                                "見出しを",
		"feet: 追加する":                                                "見出しを",
		"Feat: 追加する":                                                "見出しを",
		"feat:追加する":                                                 "見出しを",
		"feat: ":                                                    "見出しを",
		"feat(): 追加する":                                              "見出しを",
		"feat : 追加する":                                               "見出しを",
		"":                                                          "見出しを",
		"feat: 追加する\n理由":                                            "次の行は空けて",
		"feat: 追加する\n\nBreaking Change: x":                          "大文字",
		"feat: 追加する\n\nBREAKING CHANGE : x":                         "大文字",
	} {
		if got := messageProblem(message, ""); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", message, got, want)
		}
	}
}

func TestCommitMessageGate(t *testing.T) {
	const file = "src/main/java/A.java"
	for name, tc := range map[string]struct {
		config, message string
		code            int
		want            string
	}{
		"形式どおり":         {"", "feat: A", exitPass, "[OK] g5: コミットメッセージ"},
		"形式の誤り":         {"", "Aを追加", exitFail, " Aを追加: 見出しを"},
		"独自の決まり":        {`"commitPattern": "^PROJ-\\d+ ", `, "PROJ-1 Aを追加", exitPass, "[OK] g5: コミットメッセージ"},
		"独自の決まりに合わない":   {`"commitPattern": "^PROJ-\\d+ ", `, "feat: A", exitFail, "commitPattern に合いません"},
		"マージコミットは確かめない": {"", "", exitPass, "[OK] g5: コミットメッセージ"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			write(t, root, configPath, strings.Replace(validConfig, `"target"`, tc.config+`"target"`, 1))
			readyForMergeRequest(t, root)
			write(t, root, file, "x\n")
			if tc.message == "" {
				gitRun(t, root, "switch", "-q", "-c", "side")
				commit(t, root)
				gitRun(t, root, "switch", "-q", "-")
				gitRun(t, root, "merge", "-q", "--no-ff", "-m", "Merge branch 'side'", "side")
			}
			expect(t, root, "g2", exitPass, "")
			expect(t, root, "g3", exitPass, "")
			reviewed(t, root)
			if tc.message != "" {
				gitRun(t, root, "add", "-A")
				gitRun(t, root, "commit", "-q", "-m", tc.message)
			}
			expect(t, root, "g5", tc.code, tc.want)
		})
	}
}

func TestInvalidCommitPattern(t *testing.T) {
	root := newProject(t)
	write(t, root, configPath, strings.Replace(validConfig, `"target"`, `"commitPattern": "(", "target"`, 1))
	expect(t, root, "g0", exitFail, "mergeRequest.commitPattern")
}

// 文書の表と判定がずれると、文書どおりに書いたコミットが不合格になる。
func TestDocumentedTypesAreAccepted(t *testing.T) {
	data, err := os.ReadFile(referencesDir + "/commits.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(data), "\n## type\n")
	table, _, _ = strings.Cut(table, "\n## ")
	var documented []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z]+)` \\|").FindAllStringSubmatch(table, -1) {
		documented = append(documented, m[1])
	}
	_, list, _ := strings.Cut(conventionalHeader.String(), "(")
	list, _, _ = strings.Cut(list, ")")
	if got := strings.Join(documented, "|"); got != list {
		t.Errorf("文書のtype %q と、判定のtype %q が違います", got, list)
	}
}
