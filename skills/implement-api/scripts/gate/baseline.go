package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// baselineFile は、変更前のコードでテストが実行していない行の記録。
const baselineFile = "baseline.json"

// baseline は、動作を変えない変更で、変える行を変更前のテストが実行していたかを調べるための記録。
type baseline struct {
	Missed     map[string][]int `json:"missed"`     // ファイルごとの、実行されていない行。すべて実行されていれば空
	Unrecorded []string         `json:"unrecorded"` // G2の前にすでに変わっていて、記録できなかったファイル
}

var untestedReason = regexp.MustCompile(`(?m)^(?:[-*] )?テストなしで変える[:：][ \t]*(\S.*)$`)

func loadBaseline(logDir string) (*baseline, error) {
	data, err := os.ReadFile(filepath.Join(logDir, baselineFile))
	if err != nil {
		return nil, err
	}
	var b baseline
	return &b, json.Unmarshal(data, &b)
}

// recordBaseline（G2）は、本体を変える前のカバレッジを、行ごとに記録する。
// すでに変わっているファイルは行の番号が合わないため、前回の記録を使い続ける。
func recordBaseline(root, logDir string, config *Config, d design, state *State) Check {
	const name = "変更前のカバレッジ"
	files, err := sourceFiles(root, config)
	if err != nil {
		return newCheck(name, err)
	}
	missed, err := config.language().missedLines(root, filepath.Join(root, config.Coverage.Report), files)
	if err != nil {
		return newCheck(name, fmt.Errorf("カバレッジを読めません: %w", err))
	}
	previous, err := loadBaseline(logDir)
	if errors.Is(err, os.ErrNotExist) {
		previous = &baseline{}
	} else if err != nil {
		return newCheck(name, err)
	}
	changed, err := git(root, "diff", "--name-only", "-z", "--relative", "--no-renames", "--no-ext-diff", state.BaseCommit, "--")
	if err != nil {
		return newCheck(name, err)
	}

	now := &baseline{Missed: map[string][]int{}}
	changedFiles := splitNUL(changed)
	for _, f := range changedFiles {
		if config.isTestFile(f) || !slices.Contains(config.language().extensions, filepath.Ext(f)) {
			continue
		}
		if lines, ok := previous.Missed[f]; ok {
			now.Missed[f] = lines
		} else if _, err := git(root, "cat-file", "-e", state.BaseCommit+":./"+f); err == nil {
			now.Unrecorded = append(now.Unrecorded, f)
		}
	}
	for _, f := range files {
		if config.isTestFile(f) || slices.Contains(changedFiles, f) {
			continue
		}
		if lines, ok := missed[f]; ok {
			now.Missed[f] = lines
		}
	}
	if err := writeJSON(filepath.Join(logDir, baselineFile), now); err != nil {
		return newCheck(name, err)
	}

	check := Check{Name: name, Passed: true}
	if planned := now.planned(d, config.language()); len(planned) > 0 {
		check.Detail = "設計書で変えるコードに、テストが実行していない行があります。その行を変えるなら、先にテストを足してください:" + orNone(planned)
	}
	return check
}

// planned は、設計書で変えるとしたコードのうち、テストが実行していない行を返す。
func (b *baseline) planned(d design, lang *language) []string {
	text := d[changeSection] + d[codeSection]
	var found []string
	for f, lines := range b.Missed {
		if len(lines) > 0 && regexp.MustCompile(`(^|[^\p{L}\p{N}_])`+regexp.QuoteMeta(lang.nameInDesign(f))+`($|[^\p{L}\p{N}_])`).MatchString(text) {
			found = append(found, f+": "+lineRanges(lines))
		}
	}
	return sorted(found)
}

// checkBaseline（G3）は、変えたり消したりした行を、変更前のテストが実行していたかを確かめる。
// 実行されていない行は、動作が変わってもテストで気づけない。
func checkBaseline(root, logDir, tree string, config *Config, state *State) Check {
	const name = "変えた行のテスト"
	b, err := loadBaseline(logDir)
	if err != nil {
		return newCheck(name, fmt.Errorf("変更前のカバレッジの記録を読めません。G2からやり直してください: %w", err))
	}
	touched, err := touchedLines(root, state.BaseCommit, tree)
	if err != nil {
		return newCheck(name, err)
	}
	var problems []string
	for f, lines := range touched {
		if config.isTestFile(f) {
			continue
		}
		if slices.Contains(b.Unrecorded, f) {
			problems = append(problems, f+": G2の前に変わっていたため、確かめられません")
			continue
		}
		var untested []int
		for _, n := range lines {
			if slices.Contains(b.Missed[f], n) {
				untested = append(untested, n)
			}
		}
		if len(untested) > 0 {
			problems = append(problems, f+": "+lineRanges(untested))
		}
	}
	err = listError("変更前のテストが実行していない行を変えています（番号は変更前の行）。先にテストを足してください", sorted(problems))
	if err != nil && state.Untested != "" {
		return Check{Name: name, Passed: true, Detail: "利用者の判断で、テストなしで変えます: " + state.Untested + "\n" + err.Error()}
	}
	return newCheck(name, err)
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// touchedLines は、起点から変えたり消したりした行の番号を、起点のファイルごとに返す。
// 空白だけの変更と、名前だけを変えたファイルは含めない。
func touchedLines(root, baseCommit, tree string) (map[string][]int, error) {
	out, err := git(root, "-c", "core.quotePath=false", "diff", "--unified=0", "--find-renames", "--ignore-all-space", "--relative",
		"--no-ext-diff", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", baseCommit, tree, "--")
	if err != nil {
		return nil, err
	}
	count := func(s string) int {
		if s == "" {
			return 1
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	touched := map[string][]int{}
	file, skip := "", 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, `\`) {
			continue
		}
		if skip > 0 {
			skip-- // 変更の本文には、見出しと同じ形の行があり得る
			continue
		}
		if name, ok := strings.CutPrefix(line, "--- a/"); ok {
			file = strings.TrimSuffix(name, "\t")
		} else if m := hunkHeader.FindStringSubmatch(line); m != nil {
			start, removed := count(m[1]), count(m[2])
			for n := start; n < start+removed; n++ {
				touched[file] = append(touched[file], n)
			}
			skip = removed + count(m[3])
		}
	}
	return touched, nil
}

// jvmMissedLines は、JaCoCoのパッケージごとの記録を、ファイルのパスごとに直す。
func jvmMissedLines(root, reportPath string, files []string) (map[string][]int, error) {
	byPackage, err := missedLines(reportPath)
	if err != nil {
		return nil, err
	}
	missed := map[string][]int{}
	for _, f := range files {
		key, err := reportKey(root, f)
		if err != nil {
			return nil, err
		}
		if lines, ok := byPackage[key]; ok {
			missed[f] = lines
		}
	}
	return missed, nil
}

// reportKey は、カバレッジのレポートでのファイルの呼び名（パッケージとファイル名）を返す。
func reportKey(root, file string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return "", err
	}
	name := ""
	if m := packageName.FindSubmatch(data); m != nil {
		name = strings.ReplaceAll(string(m[1]), ".", "/")
	}
	return path.Join(name, filepath.Base(file)), nil
}

// missedLines は、JaCoCoのレポートから、一度も実行されていない行を、ファイルごとに返す。
func missedLines(reportPath string) (map[string][]int, error) {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, err
	}
	missed := map[string][]int{}
	pkg, key := "", ""
	for dec := xml.NewDecoder(bytes.NewReader(data)); ; {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		e, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		attr := map[string]string{}
		for _, a := range e.Attr {
			attr[a.Name.Local] = a.Value
		}
		switch e.Name.Local {
		case "package":
			pkg = attr["name"]
		case "sourcefile":
			key = path.Join(pkg, attr["name"])
			missed[key] = []int{}
		case "line":
			if n, err := strconv.Atoi(attr["nr"]); err == nil && attr["ci"] == "0" {
				missed[key] = append(missed[key], n)
			}
		}
	}
	if len(missed) == 0 {
		return nil, fmt.Errorf("行ごとの結果がありません: %s", reportPath)
	}
	return missed, nil
}

// lineRanges は、[3 4 5 9] を「3-5、9行目」のように表す。
func lineRanges(lines []int) string {
	slices.Sort(lines)
	var parts []string
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] <= lines[j]+1 {
			j++
		}
		part := strconv.Itoa(lines[i])
		if lines[j] > lines[i] {
			part += "-" + strconv.Itoa(lines[j])
		}
		parts = append(parts, part)
		i = j + 1
	}
	return strings.Join(parts, "、") + "行目"
}
