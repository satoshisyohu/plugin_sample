package main

import (
	"strings"
	"testing"
)

// separateConfig は、UTがGroovy、結合テストがJavaで、置き場所もコマンドも分かれているリポジトリの設定。
var separateConfig = strings.NewReplacer(
	`"unitTest": ["docs/t.md"]`, `"unitTest": ["docs/t.md"], "integrationTest": ["docs/it.md"]`,
	`"unitTest": "sh fake-test.sh"`, `"unitTest": "sh fake-test.sh", "integrationTest": "sh fake-it.sh"`,
	`"testResults": "build/results"`, `"testSources": ["src/test", "src/integrationTest"],
  "testResults": "build/results", "integrationTestResults": "build/it-results"`,
).Replace(validConfig)

// fakeIT は、Gradleと同じように、結合テストがなければ何も出力せずに成功する。
const fakeIT = `test -d it-fixture || exit 0
mkdir -p build/it-results && cp it-fixture/*.xml build/it-results/
if grep -q "<failure" it-fixture/*.xml; then exit 1; fi
`

const redFailure = `<failure message="java.lang.UnsupportedOperationException"/>`

func newSeparateProject(t *testing.T) string {
	t.Helper()
	root := newProject(t)
	write(t, root, configPath, separateConfig)
	write(t, root, "docs/it.md", "rule")
	write(t, root, "fake-it.sh", fakeIT)
	write(t, root, "src/test/groovy/com/example/OldSpec.groovy", "class OldSpec {}")
	commit(t, root)
	gitRun(t, root, "branch", "-f", "base")
	return root
}

func setIT(t *testing.T, root, body string) {
	t.Helper()
	write(t, root, "it-fixture/ApiIT.xml",
		`<testsuite name="ApiIT"><testcase name="T_1_IT01_ある()" classname="com.example.ApiIT">`+body+`</testcase></testsuite>`)
}

func setSpec(t *testing.T, root, body string) {
	t.Helper()
	write(t, root, "results-fixture/NewSpec.xml",
		`<testsuite name="NewSpec"><testcase name="申込みを返す [id: 1, #0]" classname="com.example.NewSpec">`+body+`</testcase></testsuite>`)
}

func TestGroovyUnitTestsWithSeparateIntegrationTests(t *testing.T) {
	root := newSeparateProject(t)
	setDesign(t, root, "| IT-01 | ある |")
	expect(t, root, "g0", exitPass, "")

	write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "class NewSpec {}")
	setSpec(t, root, redFailure)
	expect(t, root, "g2", exitFail, "IT-01: 名前に T_1_IT01")

	write(t, root, "src/integrationTest/java/com/example/ApiIT.java", "class ApiIT {}")
	setIT(t, root, redFailure)
	expect(t, root, "g2", exitPass, "失敗しているテスト 2件")

	setSpec(t, root, "")
	expect(t, root, "g3", exitFail, "[NG] g3: integrationTest")
	setIT(t, root, "")
	expect(t, root, "g3", exitPass, "設計書の結合テスト 1件")

	write(t, root, "src/integrationTest/java/com/example/ApiIT.java", "class ApiIT { int x; }")
	expect(t, root, "g3", exitFail, "src/integrationTest/java/com/example/ApiIT.java（変更）")
}

func TestSeparateIntegrationTestsMayBeAbsent(t *testing.T) {
	root := newSeparateProject(t)
	expect(t, root, "g0", exitPass, "")
	write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "class NewSpec {}")
	setSpec(t, root, redFailure)
	expect(t, root, "g2", exitPass, "設計書の結合テスト 0件")
	setSpec(t, root, "")
	expect(t, root, "g3", exitPass, "")
}

func TestBrokenIntegrationTestCommand(t *testing.T) {
	root := newSeparateProject(t)
	write(t, root, "fake-it.sh", "echo no such task; exit 1")
	commit(t, root)
	expect(t, root, "g0", exitPass, "")
	write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "class NewSpec {}")
	setSpec(t, root, redFailure)
	expect(t, root, "g2", exitFail, "no such task")
}

func TestGroovyMistakeIsNotRed(t *testing.T) {
	for _, e := range []string{"MissingMethodException", "MissingPropertyException"} {
		root := newSeparateProject(t)
		expect(t, root, "g0", exitPass, "")
		write(t, root, "src/test/groovy/com/example/NewSpec.groovy", "class NewSpec {}")
		setSpec(t, root, `<failure message="Condition failed with Exception">groovy.lang.`+e+`: No such</failure>`)
		expect(t, root, "g2", exitFail, "未実装とは別の原因で失敗しています")
	}
}

func TestDisabledSpockTests(t *testing.T) {
	for _, a := range []string{"@Ignore", "@IgnoreRest", "@IgnoreIf({ true })", "@PendingFeature", "@spock.lang.Requires({ false })"} {
		root := newSeparateProject(t)
		implemented(t, root)
		write(t, root, "src/test/groovy/com/example/OldSpec.groovy", a+" class OldSpec {}")
		expect(t, root, "g3", exitFail, "OldSpec.groovy: テストの無効化が増えています")
	}
}

func TestTestSourcesCountAsTests(t *testing.T) {
	root := newSeparateProject(t)
	implemented(t, root)
	expect(t, root, "g3", exitPass, "")
	write(t, root, "src/integrationTest/java/A.java", strings.Repeat("x\n", 500))
	expect(t, root, "g2", exitPass, "")
	expect(t, root, "g3", exitPass, "")
	commit(t, root)
	expect(t, root, "g5", exitPass, "上限 700行")
}

func TestIntegrationRulesAreChecked(t *testing.T) {
	root := newSeparateProject(t)
	remove(t, root, "docs/it.md")
	expect(t, root, "g0", exitFail, "docs/it.md")
}

func TestSeparateConfigIsValidated(t *testing.T) {
	for old, tc := range map[string][2]string{
		`, "integrationTestResults": "build/it-results"`: {``, "両方を指定するか"},
		`"build/it-results"`:                             {`"build/results/"`, "別のフォルダ"},
		`"src/integrationTest"`:                          {`"src"`, "テストだけが入るフォルダ"},
		`"docs/it.md"`:                                   {`"../it.md"`, "rules.integrationTest はプロジェクト内"},
		`"src/test"`:                                     {`"src/main/java/.."`, "テストだけが入るフォルダ"},
		`"build/it-results`:                              {`"../it-results`, "integrationTestResults はプロジェクト内"},
	} {
		root := newSeparateProject(t)
		if !strings.Contains(separateConfig, old) {
			t.Fatalf("置き換える記述がありません: %s", old)
		}
		write(t, root, configPath, strings.Replace(separateConfig, old, tc[0], 1))
		expect(t, root, "g0", exitFail, tc[1])
	}
}
