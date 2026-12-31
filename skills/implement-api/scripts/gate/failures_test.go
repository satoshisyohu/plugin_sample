package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	mainTrace = `java.lang.NullPointerException: x is null
	at com.example.LoanService.lambda$cancel$0(LoanService.java:42)
	at java.base/java.util.ArrayList.forEach(ArrayList.java:1)
	at java.base/java.util.ArrayList.forEach(ArrayList.java:2)
	at java.base/java.util.ArrayList.forEach(ArrayList.java:3)
	at com.example.ATest.test(ATest.java:10)`
	wrappedTrace = `java.util.concurrent.ExecutionException: java.lang.NullPointerException: x is null
	at com.example.BTest.test(BTest.java:10)
Caused by: java.lang.NullPointerException: x is null
	at app//com.example.LoanService$Inner.cancel(LoanService.java:42)
	... 3 more`
	// 原因の例外の側に本体の行がなければ、外側の例外から探す。
	databaseTrace = `org.springframework.dao.DataIntegrityViolationException: failed
	at com.example.LoanRepository.save(LoanRepository.java:7)
Caused by: org.h2.jdbc.JdbcSQLException: NULL not allowed
	at org.h2.Driver.run(Driver.java:1)
	... 3 more`
	contextTrace = `java.lang.IllegalStateException: Failed to load ApplicationContext for [x testClass = A]
	at org.springframework.Loader.load(Loader.java:1)
Caused by: org.springframework.NoSuchBeanDefinitionException: No qualifying bean of type 'Clock'
	at org.springframework.Factory.get(Factory.java:1)`
	startupTrace = `org.springframework.UnsatisfiedDependencyException: error
	at com.example.GTest.test(GTest.java:3)
Caused by: org.springframework.NoSuchBeanDefinitionException: No qualifying bean of type 'Clock'
	at org.springframework.Factory.get(Factory.java:1)`
	thresholdTrace  = `java.lang.IllegalStateException: ApplicationContext failure threshold (1) exceeded: skipping`
	assertionTrace  = "org.opentest4j.AssertionFailedError: \nexpected: 1\n but was: 2\n\tat com.example.DTest.test(DTest.java:5)"
	assertion2Trace = "org.opentest4j.AssertionFailedError: \nexpected: 3\n but was: 4\n\tat com.example.DTest.other(DTest.java:9)"
)

func failedTest(class, name, text string) testCase {
	kind, _, _ := strings.Cut(text, ":")
	return testCase{Class: "com.example." + class, Name: name, Failures: []testFailure{{Type: kind, Message: strings.SplitN(text, "\n", 2)[0], Text: text}}}
}

func TestFailuresAreGrouped(t *testing.T) {
	root := newProject(t)
	for _, class := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		write(t, root, "src/test/java/com/example/"+class+"Test.java", "class "+class+"Test {}")
	}
	write(t, root, "src/main/java/com/example/LoanService.java", "x")
	write(t, root, "src/main/java/com/other/LoanService.java", "x")
	write(t, root, "src/main/java/com/example/LoanRepository.java", "x")
	commit(t, root)
	base, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "src/test/java/com/example/DTest.java", "class DTest { int x; }")
	config, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}

	run := testRun{results: []testCase{
		failedTest("DTest", "d1", assertionTrace),
		failedTest("DTest", "d2", assertion2Trace),
		failedTest("GTest", "g", startupTrace),
		failedTest("ETest", "e", databaseTrace),
		failedTest("ATest", "a", mainTrace),
		{Class: "com.example.ATest", Name: "成功"},
		failedTest("BTest$Nested", "b", wrappedTrace),
		failedTest("CTest", "c1", contextTrace),
		failedTest("CTest", "c2", thresholdTrace),
		failedTest("HTest", "h", thresholdTrace),
	}}
	logDir := t.TempDir()
	explainFailures(root, logDir, "cmd", &run, config, &State{BaseCommit: strings.TrimSpace(base)})

	dir := filepath.Join(logDir, failuresDir)
	want := `cmd
失敗したテスト 9件（7ファイル）、原因の候補 5つ（まとめ方は目安）
[1] 3件 / 2ファイル（うち、今回変えていないファイルのテスト 3件）、本体の行は不明
    NoSuchBeanDefinitionException: No qualifying bean of type 'Clock'
    例: com.example.CTest > c1
[2] 1件 / 1ファイル（うち、今回変えていないファイルのテスト 1件）、本体の行は不明
    IllegalStateException: ApplicationContext failure threshold (1) exceeded: skipping
    例: com.example.HTest > h
[3] 2件 / 2ファイル（うち、今回変えていないファイルのテスト 2件）、src/main/java/com/example/LoanService.java:42
    NullPointerException: x is null
    例: com.example.ATest > a
[4] 1件 / 1ファイル（うち、今回変えていないファイルのテスト 1件）、src/main/java/com/example/LoanRepository.java:7
    JdbcSQLException: NULL not allowed
    例: com.example.ETest > e
[5] 2件 / 1ファイル、本体の行は不明
    AssertionFailedError: expected: 1 but was: 2
    例: com.example.DTest > d1
詳細: ` + filepath.Join(dir, "<番号>.md")
	if run.command.Detail != want {
		t.Errorf("出力:\n%s\n期待値:\n%s", run.command.Detail, want)
	}
	for file, want := range map[string]string{
		"1.md": "  - c2（別の失敗のために、実行されていない）\n",
		"3.md": "\tat java.base/java.util.ArrayList.forEach(ArrayList.java:2)\n\t（1行を省略）\n\tat com.example.ATest.test",
		"5.md": "- src/test/java/com/example/DTest.java\n  - d1\n  - d2（AssertionFailedError: expected: 3 but was: 4）\n",
	} {
		if got := mustRead(t, filepath.Join(dir, file)); !strings.Contains(got, want) {
			t.Errorf("%s:\n%s", file, got)
		}
	}
}

func TestGreenShowsFailures(t *testing.T) {
	root := newProject(t)
	implemented(t, root)
	setResult(t, root, "NewTest", "まだ失敗")
	setResult(t, root, "OldTest", "壊れた")
	expect(t, root, "g3", exitFail, "失敗したテスト 2件（2ファイル）、原因の候補 2つ")
	dir := filepath.Join(root, ".work/T-1/gates/failures")
	mustRead(t, filepath.Join(dir, "2.md"))

	// テストの外で失敗した場合は、ログの末尾を示す。前回の失敗は残さない。
	setResult(t, root, "NewTest", "")
	setResult(t, root, "OldTest", "")
	write(t, root, "fake-test.sh", fakeTest+"echo 集計に失敗; exit 1\n")
	expect(t, root, "g3", exitFail, "集計に失敗")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("前回の失敗が残っています")
	}
}
