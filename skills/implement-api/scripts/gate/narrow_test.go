package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// newNarrowProject は、G2で絞って実行するリポジトリを用意する。偽のコマンドは、受け取った指定を記録する。
func newNarrowProject(t *testing.T) string {
	t.Helper()
	root := newSeparateProject(t)
	config := strings.Replace(separateConfig, `"unitTest": "sh fake-test.sh"`,
		`"unitTestOnly": "sh fake-only.sh ut {tests}", "integrationTestOnly": "sh fake-only.sh it {tests}", "unitTest": "mkdir -p build; echo all >> build/ran; sh fake-test.sh"`, 1)
	write(t, root, configPath, config)
	write(t, root, "fake-only.sh", `mkdir -p build; echo "$@" >> build/ran
if [ $1 = ut ]; then sh fake-test.sh; elif [ -d it-fixture ]; then sh fake-it.sh; else echo "No tests found for given includes: [x]"; exit 1; fi
`)
	commit(t, root)
	gitRun(t, root, "branch", "-f", "base")
	return root
}

func ran(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(root + "/build/ran")
	if err != nil {
		t.Fatal(err)
	}
	remove(t, root, "build/ran")
	return string(data)
}

func TestRedRunsOnlyChangedTests(t *testing.T) {
	root := newNarrowProject(t)
	setITCases(t, root, casesYAML(1))
	start(t, root)
	write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "package com.example\nclass NewSpec {}")
	write(t, root, "src/test/resources/a.yml", "a: 1")
	setSpec(t, root, redFailure)
	expect(t, root, "g2", exitFail, "IT-01: 名前に T_1_IT01") // ITがなくても、UTの結果とは分けて判定する
	ran(t, root)

	write(t, root, "src/integrationTest/java/com/example/ApiIT.java", "package com.example;\nclass ApiIT {}")
	setIT(t, root, redFailure)
	expect(t, root, "g2", exitPass, "追加または変更したテストに絞って実行 3件")
	const filter = "--tests com.example.ApiIT --tests com.example.NewSpec\n"
	if got := ran(t, root); got != "ut "+filter+"it "+filter {
		t.Errorf("実行したテスト: %q", got)
	}

	setSpec(t, root, "")
	setIT(t, root, "")
	expect(t, root, "g3", exitPass, "")
	if got := ran(t, root); got != "all\n" {
		t.Errorf("G3は全テストを実行する: %q", got)
	}
}

func TestRedRunsAllTestsWithoutBehaviorChange(t *testing.T) {
	root := newNarrowProject(t)
	start(t, root)
	write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "class NewSpec {}")
	setSpec(t, root, "")
	var out bytes.Buffer
	if code := run([]string{"-project", root, "-no-behavior-change", "g2", "T-1"}, &out); code != exitPass {
		t.Fatal(out.String())
	}
	if got := ran(t, root); got != "all\n" {
		t.Errorf("実行したテスト: %q", got)
	}
}

func TestNarrowConfigIsValidated(t *testing.T) {
	for only, want := range map[string]string{
		`"unitTestOnly": "sh a.sh"`:                "commands.unitTestOnly には、実行するテストが入る場所として {tests}",
		`"integrationTestOnly": "sh a.sh {tests}"`: "commands.integrationTest と一緒に",
	} {
		root := newProject(t)
		write(t, root, configPath, strings.Replace(validConfig, `"unitTest": "sh`, only+`, "unitTest": "sh`, 1))
		expect(t, root, "g0", exitFail, want)
	}
}
