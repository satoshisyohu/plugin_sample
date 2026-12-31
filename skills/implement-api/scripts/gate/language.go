package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// language は、言語ごとに違う、コードとテストの結果の扱い。設定ファイルの名前で決まる。
type language struct {
	configPath  string
	extensions  []string       // 本体とテストのコードの拡張子
	ruleFiles   []string       // ルールのIDを書いた、プラグインの文書（glob）
	disabled    *regexp.Regexp // テストを止める書き方
	setupErrors []string       // テストの側に原因がある失敗の目印
	setupHint   string

	// isTestFile の dirs は、設定ファイルの testSources。
	isTestFile func(path string, dirs []string) bool
	validate   func(c *Config) error
	// checkArchitecture は、層の依存を検証する手段が用意されているかを確かめる。
	checkArchitecture func(root string, c *Config) error
	runTests          func(root, logDir, name, command, resultsDir string) (testRun, error)
	// cause は、失敗の出力から、原因の手がかりを読み取る。mainFiles は、本体のコードのファイル。
	cause func(root string, f testFailure, mainFiles []string) failureCause
	// coverage は、テストが実行した数と、対象の数を返す。
	coverage func(reportPath string) (covered, total int, err error)
	unit     string // カバレッジを数える単位
	// missedLines は、実行されていない行を、ルートからの相対パスごとに返す。
	missedLines func(root, reportPath string, files []string) (map[string][]int, error)
	// existedIn は、テストが、変更前のファイルの内容 old にすでにあったかどうかを返す。now は今の内容。
	existedIn func(c testCase, old, now string) bool
	// nameInDesign は、設計書でファイルを表すときの名前。
	nameInDesign func(file string) string
}

// 変数の初期化で互いを参照するため、init で入れる。
var jvm, golang *language

func init() {
	jvm = &language{
		configPath:        configPath,
		extensions:        []string{".java", ".kt", ".groovy"},
		ruleFiles:         []string{referencesDir + "/*.md"},
		disabled:          disabledPattern,
		setupErrors:       setupErrors,
		setupHint:         "Springの起動、存在しないメソッドや項目の参照",
		isTestFile:        inTestSources,
		validate:          validateJVM,
		checkArchitecture: checkArchUnit,
		runTests:          runTests,
		cause:             jvmCause,
		coverage:          readLineCoverage,
		unit:              "行",
		missedLines:       jvmMissedLines,
		existedIn:         jvmExistedIn,
		nameInDesign:      func(f string) string { return strings.TrimSuffix(filepath.Base(f), filepath.Ext(f)) },
	}
	golang = newGolang()
}

// findLanguage は、置かれている設定ファイルから言語を決める。どちらもなければ、Spring Bootとみなす。
func findLanguage(root string) (*language, error) {
	exists := func(l *language) bool {
		_, err := os.Stat(filepath.Join(root, l.configPath))
		return err == nil
	}
	switch {
	case !exists(golang):
		return jvm, nil
	case exists(jvm):
		return golang, errors.New(jvm.configPath + " と " + golang.configPath + " は、どちらか1つだけを置いてください")
	}
	return golang, nil
}

// language は、設定ファイルを読めなかった場合も使えるよう、既定の言語を返す。
func (c *Config) language() *language {
	if c == nil || c.lang == nil {
		return jvm
	}
	return c.lang
}
