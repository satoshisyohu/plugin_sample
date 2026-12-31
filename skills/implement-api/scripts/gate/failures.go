package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	failuresDir = "failures" // gates/ の中に、原因の候補ごとのファイルを置く
	// 多すぎる一覧は読まれないため、画面に出す数と、例として残す出力の数を絞る。全件はファイルにある。
	maxShownGroups = 10
	maxExamples    = 3
	maxOutputLines = 200
)

// failureCause は、失敗したテストの出力から読み取った、原因の手がかり。
type failureCause struct {
	kind    string // 例外の型など
	message string
	file    string // 本体のコードのうち、失敗した場所に最も近い行。分からなければ空
	line    int
	follows bool // 同じクラスかパッケージの、別の失敗のために実行されなかった
}

// failureGroup は、同じ原因と思われる失敗の集まり。
type failureGroup struct {
	failureCause
	setup bool
	cases []failedCase
}

type failedCase struct {
	testCase
	failureCause
	path    string // テストのファイル。分からなければ空
	changed bool   // 起点から変えたファイルのテストかどうか
}

// place は、テストのファイルを返す。分からなければクラスかパッケージの名前にする。
func (c failedCase) place() string {
	if c.path != "" {
		return c.path
	}
	return c.Class
}

// explainFailures は、失敗したテストを原因の候補ごとにまとめ、ログの末尾の代わりに示す。
// 失敗が多いと、ログの末尾には一部しか残らず、終了の処理のログで埋まることもあるためである。
// まとめ方は目安なので、合否の判定には使わない。
func explainFailures(root, logDir, command string, run *testRun, config *Config, state *State) {
	groups, err := groupFailures(root, run.results, config, state.BaseCommit)
	if err == nil && len(groups) > 0 {
		err = writeFailures(root, filepath.Join(logDir, failuresDir), groups, config)
	}
	switch {
	case err != nil:
		run.command.Detail += "\n失敗したテストをまとめられません: " + err.Error()
	case len(groups) > 0: // テストの外で失敗した場合は、ログの末尾を残す
		run.command.Detail = command + "\n" + summarizeFailures(groups, filepath.Join(logDir, failuresDir))
	}
}

func groupFailures(root string, results []testCase, config *Config, baseCommit string) ([]*failureGroup, error) {
	sources, err := sourceFiles(root, config)
	if err != nil {
		return nil, err
	}
	changed, err := changedTestFiles(root, config, baseCommit)
	if err != nil {
		return nil, err
	}
	var mainFiles, testFiles []string
	for _, f := range sources {
		if config.isTestFile(f) {
			testFiles = append(testFiles, f)
		} else {
			mainFiles = append(mainFiles, f)
		}
	}

	lang := config.language()
	byKey := map[string]*failureGroup{}
	bySetup := map[string]*failureGroup{} // クラスかパッケージごとの、準備の失敗
	var groups []*failureGroup
	var unlocated, following []failedCase
	add := func(key string, setup bool, c failedCase) *failureGroup {
		g := byKey[key]
		if g == nil {
			g = &failureGroup{failureCause: c.failureCause, setup: setup}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.cases = append(g.cases, c)
		return g
	}
	for _, r := range results {
		if !r.failed() {
			continue
		}
		c := failedCase{testCase: r, failureCause: lang.cause(root, r.failure(), mainFiles), path: r.sourceFile(testFiles)}
		c.changed = slices.Contains(changed, c.path)
		setup := r.setupFailed(lang.setupErrors)
		var key string
		switch {
		case c.follows:
			following = append(following, c)
			continue
		case c.file != "":
			key = fmt.Sprintf("main %s %s:%d", c.kind, c.file, c.line)
		case setup:
			key = setupKey(c)
		default:
			unlocated = append(unlocated, c)
			continue
		}
		g := add(key, setup, c)
		if setup && bySetup[r.Class] == nil {
			bySetup[r.Class] = g
		}
	}
	for _, c := range unlocated {
		// 期待する値との違いが多く、原因が同じかどうかを出力から判断できないため、テストのファイルごとにまとめる。
		// テストの中で起動に失敗した場合のように、準備の失敗と同じ内容なら、そちらに加える。
		key := setupKey(c)
		if byKey[key] == nil {
			key = "test " + c.place()
		}
		add(key, false, c)
	}
	for _, c := range following {
		if g := bySetup[c.Class]; g != nil {
			g.cases = append(g.cases, c)
		} else {
			add("following", true, c)
		}
	}

	// 影響の広いものから調べられるように並べる。
	rank := func(g *failureGroup) int {
		switch {
		case g.setup:
			return 0
		case g.file != "":
			return 1
		}
		return 2
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if a, b := rank(groups[i]), rank(groups[j]); a != b {
			return a < b
		}
		return len(groups[i].cases) > len(groups[j].cases)
	})
	return groups, nil
}

func setupKey(c failedCase) string { return "setup " + c.kind + " " + c.message }

// failure は、テストの失敗を1つ返す。複数あれば最初のものにする。
func (c testCase) failure() testFailure {
	return append(append([]testFailure{}, c.Failures...), c.Errors...)[0]
}

func countPlaces(cases []failedCase) int {
	places := map[string]bool{}
	for _, c := range cases {
		places[c.place()] = true
	}
	return len(places)
}

func (g *failureGroup) size() string {
	s := fmt.Sprintf("%d件 / %dファイル", len(g.cases), countPlaces(g.cases))
	unchanged := 0
	for _, c := range g.cases {
		if !c.changed {
			unchanged++
		}
	}
	if unchanged > 0 {
		s += fmt.Sprintf("（うち、今回変えていないファイルのテスト %d件）", unchanged)
	}
	return s
}

func (c failureCause) location() string {
	if c.file == "" {
		return "本体の行は不明"
	}
	return fmt.Sprintf("%s:%d", c.file, c.line)
}

func summarizeFailures(groups []*failureGroup, dir string) string {
	var all []failedCase
	for _, g := range groups {
		all = append(all, g.cases...)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "失敗したテスト %d件（%dファイル）、原因の候補 %dつ（まとめ方は目安）\n", len(all), countPlaces(all), len(groups))
	for i, g := range groups {
		if i == maxShownGroups {
			fmt.Fprintf(&b, "ほかの候補 %dつは、詳細のフォルダにあります\n", len(groups)-i)
			break
		}
		fmt.Fprintf(&b, "[%d] %s、%s\n    %s\n    例: %s\n", i+1, g.size(), g.location(), g.summary(), g.cases[0])
	}
	fmt.Fprintf(&b, "詳細: %s", filepath.Join(dir, "<番号>.md"))
	return b.String()
}

func (c failureCause) summary() string {
	return strings.TrimPrefix(c.kind+": "+c.message, ": ")
}

// difference は、まとまりの代表と違う失敗のしかたを返す。
func (c failedCase) difference(g *failureGroup) string {
	switch {
	case c.follows:
		return "（別の失敗のために、実行されていない）"
	case c.summary() != g.summary():
		return "（" + c.summary() + "）"
	}
	return ""
}

// writeFailures は、原因の候補を1つずつファイルに書く。担当に、必要なものだけを渡せるようにするためである。
func writeFailures(root, dir string, groups []*failureGroup, config *Config) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, g := range groups {
		var b strings.Builder
		fmt.Fprintf(&b, "# 原因の候補 %d\n\n- 失敗: %s\n- 場所: %s\n- テスト: %s\n\n## 失敗したテスト\n\n", i+1, g.summary(), g.location(), g.size())
		var places []string
		names := map[string][]string{}
		for _, c := range g.cases {
			place := c.place()
			if !c.changed {
				place += "（今回変えていないファイル）"
			}
			if names[place] == nil {
				places = append(places, place)
			}
			names[place] = append(names[place], c.Name+c.difference(g))
		}
		for _, place := range places {
			fmt.Fprintf(&b, "- %s\n  - %s\n", place, strings.Join(names[place], "\n  - "))
		}
		b.WriteString("\n## 出力の例\n")
		shown := map[string]bool{}
		for _, c := range g.cases {
			if shown[c.place()] || c.follows || len(shown) == maxExamples {
				continue // 同じ原因が別のファイルでも成り立つかを確かめられるよう、ファイルごとに1件とする
			}
			shown[c.place()] = true
			text := c.failure().Text
			if strings.TrimSpace(text) == "" {
				text = c.failure().Message
			}
			fmt.Fprintf(&b, "\n### %s\n\n````text\n%s\n````\n", c, head(shortenTrace(strings.Trim(text, "\n")), maxOutputLines))
		}
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i+1)+".md"), []byte(b.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

var (
	jvmFrame = regexp.MustCompile(`^\s+at (?:[^\s(]*/)?([^\s(/]+)\.[^.\s(]+\((?:([^:()]+):(\d+))?.*\)`)
	// jvmHeader は、「Caused by: 型: 内容」の行に一致する。
	jvmHeader = regexp.MustCompile(`^Caused by: ([\w.$]+)(?:: ?(.*))?$`)
)

// libraryPackages は、スタックトレースで省くパッケージ。
var libraryPackages = regexp.MustCompile(`^(?:java|javax|jdk|sun|jakarta|kotlin|groovy|org\.(?:springframework|junit|apache|codehaus|spockframework|gradle|hibernate|mockito|assertj)|net\.bytebuddy|com\.sun)\.`)

// shortenTrace は、枠組みの中の呼び出しが続く部分を省く。原因の例外は、長いスタックトレースの最後にあるためである。
func shortenTrace(text string) string {
	const keep = 2
	var out []string
	run := 0
	flush := func() {
		if run > keep {
			out = append(out, fmt.Sprintf("\t（%d行を省略）", run-keep))
		}
		run = 0
	}
	for _, line := range strings.Split(text, "\n") {
		if m := jvmFrame.FindStringSubmatch(line); m != nil && libraryPackages.MatchString(m[1]) {
			if run++; run <= keep {
				out = append(out, line)
			}
			continue
		}
		flush()
		out = append(out, line)
	}
	flush()
	return strings.Join(out, "\n")
}

// jvmCause は、最も内側の例外と、それに最も近い本体の行を読み取る。
func jvmCause(_ string, f testFailure, mainFiles []string) failureCause {
	text := f.Text
	if strings.TrimSpace(text) == "" {
		text = f.Message
	}
	// 原因の例外ごとに分ける。後ろのものほど内側になる。
	kind := f.Type
	var sections [][]string
	section := []string{}
	for _, line := range strings.Split(text, "\n") {
		if m := jvmHeader.FindStringSubmatch(line); m != nil {
			sections = append(sections, section)
			kind, section, line = m[1], nil, m[2]
		}
		section = append(section, line)
	}
	sections = append(sections, section)

	cause := failureCause{follows: strings.Contains(f.Message+f.Text, "ApplicationContext failure threshold")}
	var message []string
	for _, line := range sections[len(sections)-1] {
		if jvmFrame.MatchString(line) {
			break
		}
		message = append(message, line)
	}
	cause.message = oneLine(strings.TrimPrefix(strings.Join(message, " "), kind+":"))
	cause.kind = kind[strings.LastIndex(kind, ".")+1:]

	for i := len(sections) - 1; i >= 0; i-- {
		for _, line := range sections[i] {
			m := jvmFrame.FindStringSubmatch(line)
			if m == nil || m[2] == "" {
				continue
			}
			class, _, _ := strings.Cut(m[1], "$")
			suffix := "/" + m[2]
			if i := strings.LastIndex(class, "."); i >= 0 {
				suffix = "/" + strings.ReplaceAll(class[:i], ".", "/") + suffix
			}
			for _, file := range mainFiles {
				if strings.HasSuffix("/"+file, suffix) {
					cause.file = file
					cause.line, _ = strconv.Atoi(m[3])
					return cause
				}
			}
		}
	}
	return cause
}

func oneLine(s string) string { return truncate(strings.Join(strings.Fields(s), " "), 200) }

var (
	goCrash = regexp.MustCompile(`(?m)^(panic|fatal error): (.+?)(?: \[recovered.*\])?$`)
	goRace  = regexp.MustCompile(`(?m)^WARNING: DATA RACE$`)
	// goFrame は、panicや競合の出力にある、呼び出し元の行に一致する。インライン化された関数には、+0x がない。
	goFrame = regexp.MustCompile(`(?m)^(?:\t| {6})(\S.*\.go):(\d+)(?: \+0x[0-9a-f]+)?$`)
	// goMessage は、t.Error などの出力に一致する。testify は、次の行から内容を書く。
	goMessage = regexp.MustCompile(`(?m)^\s+(\S+\.go:\d+: .*(?:\n\s+Error Trace:(?:.*\n)+?\s+Error:.*)?)$`)
)

// goCause は、panicか競合なら本体の行を、それ以外なら t.Error などの最初の出力を読み取る。
func goCause(root string, f testFailure, mainFiles []string) failureCause {
	cause := failureCause{}
	if m := goCrash.FindStringSubmatch(f.Text); m != nil {
		cause.kind, cause.message = m[1], oneLine(m[2])
	} else if goRace.MatchString(f.Text) {
		cause.kind = "DATA RACE"
	} else {
		if m := goMessage.FindStringSubmatch(f.Text); m != nil {
			cause.message = oneLine(m[1])
		} else if f.Message == packageFailure {
			cause.message = oneLine(f.Text)
		} else if !strings.Contains(f.Text, "--- FAIL: ") {
			cause.message, cause.follows = "途中で止まったテスト", true
		}
		return cause
	}

	roots := []string{root}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		roots = append(roots, real)
	}
	for _, m := range goFrame.FindAllStringSubmatch(f.Text, -1) {
		for _, r := range roots {
			file, inside := strings.CutPrefix(m[1], filepath.ToSlash(r)+"/")
			if inside && slices.Contains(mainFiles, file) {
				cause.file = file
				cause.line, _ = strconv.Atoi(m[2])
				return cause
			}
		}
	}
	return cause
}
