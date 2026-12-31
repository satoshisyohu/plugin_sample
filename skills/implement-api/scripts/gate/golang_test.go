package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	goConfigPath = ".claude/go-dev.json"
	goConfig     = `{
  "rules": {"design": ["docs/a.md"], "implement": ["docs/a.md"], "unitTest": ["docs/a.md"]},
  "commands": {
    "compile": "go vet ./...",
    "lint": "test -z \"$(gofmt -l .)\"",
    "architecture": "go test -count=1 -run '^TestArchitecture$' .",
    "unitTest": "go test -json -count=1 -coverpkg=./... -coverprofile=cover.out ./..."
  },
  "protectedFiles": ["architecture_test.go"],
  "coverage": {"line": 60, "report": "cover.out"},
  "mergeRequest": {"target": "base", "generated": ["go.sum"]}
}`
	calcGo     = "package calc\n\nfunc A() int { return 1 }\n\nfunc B(x int) int {\n\tif x > 0 {\n\t\treturn 2\n\t}\n\treturn 3\n}\n"
	calcGoTest = "package calc\n\nimport \"testing\"\n\nfunc TestCalc(t *testing.T) {\n\tt.Run(\"組み立てた\"+t.Name(), func(t *testing.T) {})\n\tt.Run(\"古い 動作\", func(t *testing.T) {\n\t\tif A() != 1 || B(0) != 3 {\n\t\t\tt.Error(\"x\")\n\t\t}\n\t})\n}\n"
)

// newGoProject は、実際にgo testを実行できる、小さなモジュールを用意する。
func newGoProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, goConfigPath, goConfig)
	write(t, root, "go.mod", "module example.com/app\n\ngo 1.22\n")
	write(t, root, "docs/a.md", "GX-01")
	write(t, root, ".gitignore", ".work/\ncover.out\n")
	write(t, root, "architecture_test.go", "package app\n\nimport \"testing\"\n\nfunc TestArchitecture(t *testing.T) {}\n")
	write(t, root, "calc/calc.go", calcGo)
	write(t, root, "calc/calc_test.go", calcGoTest)
	write(t, root, designFile, strings.NewReplacer("CM-01、CM-14〜16", "GX-01", "| A | 入口 |", "| calc/calc.go | 計算 |").Replace(validDesign))
	setITCases(t, root, "not_applicable: 画面のない変更のため")
	gitRun(t, root, "init", "-q")
	commit(t, root)
	gitRun(t, root, "branch", "base")
	return root
}

// 未実装の C と、実装した C、それを確かめるテスト。
const (
	stubC   = "\nfunc C() (int, error) { return 0, nil }\n"
	doneC   = "\nfunc C() (int, error) { return 7, nil }\n"
	testOfC = "package calc\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {\n\tif got, _ := C(); got != 7 {\n\t\tt.Errorf(\"C() = %d\", got)\n\t}\n}\n"
)

func TestGoAllGatesPass(t *testing.T) {
	root := newGoProject(t)
	start(t, root)
	write(t, root, "calc/calc.go", calcGo+stubC)
	write(t, root, "calc/c_test.go", testOfC)
	// 既存のファイルに足したサブテストは、最初から成功していれば知らせる。
	write(t, root, "calc/calc_test.go", strings.Replace(calcGoTest, "\n}\n", "\n\tt.Run(\"足した 動作\", func(t *testing.T) {})\n}\n", 1))
	expect(t, root, "g2", exitPass, "未実装のため失敗しているテスト 1件\n実装前から成功している新しいテスト 1件\n- example.com/app/calc > TestCalc/足した_動作\n[OK]")
	write(t, root, "calc/calc.go", calcGo+doneC)
	expect(t, root, "g3", exitPass, "文カバレッジ 4/5文（80.00%、閾値 60%）")
	reviewed(t, root)
	commit(t, root)
	expect(t, root, "g5", exitPass, "RESULT: PASS")
}

func TestGoRedFailures(t *testing.T) {
	const setup = "未実装とは別の原因で失敗しています（panic、"
	for name, tc := range map[string]struct{ file, code, want string }{
		"panic":        {"calc/c_test.go", strings.Replace(testOfC, "t.Errorf(\"C() = %d\", got)", "panic(\"boom\")", 1), setup},
		"サブテストのpanic":  {"calc/c_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {\n\tt.Run(\"x\", func(t *testing.T) { panic(\"boom\") })\n}\n", setup + "TestMain、テストの準備。panicは、同じパッケージの残りのテストも止めます）:\n- example.com/app/calc > TestC/x"},
		"TestMainの失敗":  {"calc/c_test.go", "package calc\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(1) }\n", setup},
		"既存のテストが失敗":    {"calc/calc.go", strings.Replace(calcGo, "return 1", "return 0", 1) + stubC, "変更していないテストが失敗しています:\n- example.com/app/calc > TestCalc/古い_動作\n"},
		"コンパイル":        {"calc/c_test.go", strings.Replace(testOfC, "C()", "D()", 1), "[NG] g2: compile"},
		"テストを書いていない":   {"docs/b.md", "x", "1件も失敗していません"},
		"JSONを出力していない": {goConfigPath, "", "go test に -json を付けてください"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newGoProject(t)
			if tc.code == "" {
				write(t, root, goConfigPath, strings.Replace(goConfig, "-json ", "", 1))
			}
			start(t, root)
			write(t, root, "calc/calc.go", calcGo+stubC)
			if tc.file != "docs/b.md" {
				write(t, root, "calc/c_test.go", testOfC)
			}
			if tc.code != "" {
				write(t, root, tc.file, tc.code)
			}
			expect(t, root, "g2", exitFail, tc.want)
		})
	}
}

func TestGoGreenFailures(t *testing.T) {
	for name, tc := range map[string]struct{ file, code, want string }{
		"テスト失敗":   {"calc/calc.go", calcGo + stubC, "[1] 1件 / 1ファイル、本体の行は不明\n    c_test.go:7: C() = 0\n    例: example.com/app/calc > TestC\n"},
		"無効化":     {"calc/calc.go", calcGo + doneC, "c_test.go: テストの無効化が増えています（0件→1件）"},
		"テストの変更":  {"calc/c_test.go", testOfC + "\n", "c_test.go（変更）"},
		"テストデータ":  {"calc/testdata/a.json", "{}", "a.json（追加）"},
		"カバレッジ不足": {"calc/calc.go", calcGo + doneC + "\nfunc D(x int) int {\n\tx++\n\tx++\n\tx++\n\tx++\n\treturn x\n}\n", "文カバレッジ 4/10文"},
		"層の依存の検証": {"architecture_test.go", "package app\n", "判定の基準になるファイルが変わっています"},
		"書式の誤り":   {"calc/calc.go", calcGo + "\nfunc C() (int, error) {return 7, nil}\n", "[NG] g3: lint"},
		"本体のSkip": {"calc/calc.go", calcGo + doneC + "\ntype dec struct{}\n\nfunc (dec) Skip() {}\n\nfunc use(d dec) { d.Skip() }\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := newGoProject(t)
			start(t, root)
			write(t, root, "calc/calc.go", calcGo+stubC)
			test := testOfC
			if name == "無効化" {
				test = strings.Replace(testOfC, "\t}\n}", "\t}\n\tif testing.Short() {\n\t\tt.Skip()\n\t}\n}", 1)
			}
			write(t, root, "calc/c_test.go", test)
			expect(t, root, "g2", exitPass, "")
			write(t, root, "calc/calc.go", calcGo+doneC)
			write(t, root, tc.file, tc.code)
			code := exitFail
			if tc.want == "" {
				code = exitPass
			}
			expect(t, root, "g3", code, tc.want)
		})
	}
}

// panicした本体の行と、そのために実行されなかったテストを、1つの候補にまとめる。
func TestGoPanicIsLocated(t *testing.T) {
	root := newGoProject(t)
	start(t, root)
	write(t, root, "calc/calc.go", calcGo+stubC)
	write(t, root, "calc/c_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tt.Parallel()\n\tC()\n}\n\nfunc TestC(t *testing.T) {\n\tt.Run(\"x\", func(t *testing.T) {\n\t\tif got, _ := C(); got != 7 {\n\t\t\tt.Fatal(got)\n\t\t}\n\t})\n}\n")
	expect(t, root, "g2", exitPass, "")
	write(t, root, "calc/calc.go", calcGo+"\nfunc C() (int, error) {\n\tvar p *int\n\treturn *p, nil\n}\n")
	expect(t, root, "g3", exitFail, "原因の候補 1つ（まとめ方は目安）\n[1] 2件 / 1ファイル、calc/calc.go:14\n    panic: runtime error: invalid memory address or nil pointer dereference\n")
	got := mustRead(t, filepath.Join(root, ".work/T-1/gates/failures/1.md"))
	if !strings.Contains(got, "  - TestC/x\n  - TestB（別の失敗のために、実行されていない）\n") {
		t.Error(got)
	}
}

// 結合テストは、サブテストの名前でケース表と対応づける。
func TestGoIntegrationTestNames(t *testing.T) {
	root := newGoProject(t)
	setITCases(t, root, strings.ReplaceAll(`tables: []
cases:
  - id: IT-01
    name: x
    given: x
    request: x
    response: x
    logic: x
    crud: なし
`, ": x", ": なし"))
	start(t, root)
	write(t, root, "calc/calc.go", calcGo+stubC)
	write(t, root, "calc/c_test.go", testOfC)
	expect(t, root, "g2", exitFail, "IT-01: 名前に T_1_IT01 を含むテストが実行されていません")
	write(t, root, "calc/c_test.go", strings.NewReplacer("(t *testing.T) {\n", "(t *testing.T) {\n\tt.Run(\"T_1_IT01 取り消す\", func(t *testing.T) {\n", "\t}\n}", "\t}\n\t})\n}").Replace(testOfC))
	expect(t, root, "g2", exitPass, "ケース表の結合テスト 1件")
}

func TestGoBaseline(t *testing.T) {
	root := newGoProject(t)
	start(t, root)
	expectFlag(t, root, "g2", exitPass, "先にテストを足してください:\n- calc/calc.go: 7-8行目")
	write(t, root, "calc/calc.go", strings.Replace(calcGo, "return 3", "return 1 + 2", 1))
	expect(t, root, "g3", exitPass, "[OK] g3: 変えた行のテスト")
	write(t, root, "calc/calc.go", strings.Replace(calcGo, "return 2", "return 1 + 1", 1))
	expect(t, root, "g3", exitFail, "変えています（番号は変更前の行）。先にテストを足してください:\n- calc/calc.go: 7行目")
}

func TestGoConfig(t *testing.T) {
	for name, tc := range map[string]struct{ path, text, want string }{
		"使わない項目":    {goConfigPath, strings.Replace(goConfig, `"protectedFiles"`, `"testResults": "x", "protectedFiles"`, 1), "Goでは使わない項目です（結合テストも commands.unitTest で実行します）:\n- testResults"},
		"層の依存の検証なし": {goConfigPath, strings.Replace(goConfig, `["architecture_test.go"]`, `[]`, 1), "[NG] g0: アーキテクチャの検証"},
		"両方の設定":     {configPath, validConfig, "どちらか1つだけを置いてください"},
	} {
		t.Run(name, func(t *testing.T) {
			root := newGoProject(t)
			write(t, root, tc.path, tc.text)
			expect(t, root, "g0", exitFail, tc.want)
		})
	}
}

func TestGoImplementerCannotEditTests(t *testing.T) {
	root := newGoProject(t)
	start(t, root)
	for file, want := range map[string]string{"calc/calc.go": "", "calc/c_test.go": decisionDeny, "calc/testdata/a.json": decisionDeny, "architecture_test.go": decisionDeny} {
		tasks := []task{{root: root, workDir: filepath.Join(root, ".work/T-1"), state: mustState(t, root)}}
		if got, _ := judgeWrite(hookInput{AgentType: "springboot-dev:go-api-implementer"}, filepath.Join(root, file), tasks); got != want {
			t.Errorf("%s: %q、期待値 %q", file, got, want)
		}
	}
}

func mustState(t *testing.T, root string) *State {
	t.Helper()
	state, err := loadState(filepath.Join(root, ".work/T-1"))
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestGoLogIsReadable(t *testing.T) {
	root := newGoProject(t)
	start(t, root)
	write(t, root, "calc/calc.go", calcGo+stubC)
	write(t, root, "calc/c_test.go", testOfC)
	expect(t, root, "g2", exitPass, "")
	log := mustRead(t, filepath.Join(root, ".work/T-1/gates/red.log"))
	if strings.Contains(log, `"Action"`) || !strings.Contains(log, "--- FAIL: TestC") {
		t.Fatal(log)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// 共通ルールと同じIDのルールは、文も同じにする。片方だけを直すと、同じIDが違う意味になるため。
func TestGoRulesMatchCommonRules(t *testing.T) {
	const goRules = "../../../implement-go-api/references/go-rules.md"
	row := regexp.MustCompile(`(?m)^\| ((?:CM|VA|EV)-\d+) \| (.+) \|$`)
	common := map[string]string{}
	for _, name := range []string{"common-rules.md", "validation.md", "events.md"} {
		for _, m := range row.FindAllStringSubmatch(mustRead(t, referencesDir+"/"+name), -1) {
			common[m[1]] = m[2]
		}
	}
	rules := row.FindAllStringSubmatch(mustRead(t, goRules), -1)
	if len(rules) == 0 {
		t.Fatal("ルールが見つかりません")
	}
	for _, m := range rules {
		if common[m[1]] != m[2] {
			t.Errorf("%s が一致しません\nGo版: %s\n共通: %s", m[1], m[2], common[m[1]])
		}
	}
}

// 2つのスキルの手順は、「ゲートの実行」から後を同じ文にする。言語による違いは、その前の表と決まりに書く。
func TestGoSkillMatchesProcedure(t *testing.T) {
	procedure := func(path string) string {
		_, body, ok := strings.Cut(mustRead(t, path), "\n## ゲートの実行\n")
		if !ok {
			t.Fatalf("%s に「ゲートの実行」がありません", path)
		}
		return strings.ReplaceAll(body, "../implement-api/", "")
	}
	common := strings.Split(procedure("../../SKILL.md"), "\n")
	goSkill := strings.Split(procedure("../../../implement-go-api/SKILL.md"), "\n")
	for i := range max(len(common), len(goSkill)) {
		if i >= len(common) || i >= len(goSkill) || common[i] != goSkill[i] {
			t.Fatalf("「ゲートの実行」から%d行目が一致しません", i)
		}
	}
}
