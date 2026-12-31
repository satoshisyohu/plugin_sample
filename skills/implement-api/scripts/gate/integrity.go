package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// maxListed は、差分の一覧に出すファイルの上限。マージ先を取り込んだ後などに、出力が長くなりすぎるのを防ぐ。
const maxListed = 20

// criteriaFiles は、ゲートの判定の基準になるファイルを返す。
func criteriaFiles(root string, config *Config) ([]string, error) {
	files, err := archUnitTests(root, config)
	if err != nil {
		return nil, err
	}
	files = append(files, config.language().configPath)
	for _, p := range config.ProtectedFiles {
		matched, err := listFiles(root, ":(glob)"+p)
		if err != nil {
			return nil, err
		}
		if len(matched) == 0 {
			return nil, fmt.Errorf("protectedFiles に一致するファイルがありません: %s", p)
		}
		files = append(files, matched...)
	}
	return files, nil
}

// changedCriteria は、before の後に変わった、判定の基準のファイルを返す。
func changedCriteria(root string, config *Config, before map[string]string) ([]string, error) {
	files, err := criteriaFiles(root, config)
	if err != nil {
		return nil, err
	}
	now, err := hashFiles(root, files)
	if err != nil {
		return nil, err
	}
	for f := range now {
		// アーキテクチャのテストが増えても、判定は緩まない。
		if _, ok := before[f]; !ok && config.isTestFile(f) {
			delete(now, f)
		}
	}
	return diffSnapshot(before, now), nil
}

// checkCriteria は、合格するために設定や検査の内容が緩められていないかを確かめる。
func checkCriteria(root string, config *Config, before map[string]string) Check {
	const name = "判定の基準"
	if before == nil {
		return newCheck(name, errors.New("G0で記録した基準がありません。G0からやり直してください"))
	}
	changed, err := changedCriteria(root, config, before)
	if err != nil {
		return newCheck(name, err)
	}
	return newCheck(name, listError("G0の後に、判定の基準になるファイルが変わっています。元に戻すか、変更が必要な理由を利用者に伝えてください", changed))
}

// recordTree は、コミットしていないものも含む今の内容をgitのツリーとして記録し、そのIDを返す。
// 利用者のステージの状態を変えないよう、一時的なインデックスを使う。
func recordTree(root string) (string, error) {
	dir, err := os.MkdirTemp("", "gate-index")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	for _, args := range [][]string{{"read-tree", "HEAD"}, {"add", "-A", "--", ":(top)"}} {
		if _, err := gitWith(env, root, args...); err != nil {
			return "", err
		}
	}
	tree, err := gitWith(env, root, "write-tree")
	return strings.TrimSpace(tree), err
}

// checkVerifiedContent（G5）は、G3で確かめた内容が、そのままコミットされていることを確かめる。
func checkVerifiedContent(root, tree string) Check {
	return compareTrees(root, tree, "HEAD", "G3で確かめた内容との一致",
		"コミットした内容が、G3で確かめた内容と違います。コミット漏れなら加え、G3の後で変えたものならG3からやり直してください",
		map[string]string{"A": "G3の後に追加", "D": "コミットされていない"})
}

// compareTrees は、G3で確かめた内容（tree）と now を比べる。labels は、追加と削除の表し方。
func compareTrees(root, tree, now, name, message string, labels map[string]string) Check {
	if tree == "" {
		return newCheck(name, errors.New("G3で確かめた内容の記録がありません。G3からやり直してください"))
	}
	args := []string{"diff", "--name-status", "-z", "--no-renames", "--no-ext-diff", tree, now, "--", ":(top)"}
	// ドキュメントと、名前が「.」で始まるもの（エディターの設定など）は、テストの結果に影響しない。
	for _, p := range append([]string{"**/.*", "**/.*/**"}, documentPatterns...) {
		args = append(args, ":(top,exclude,glob)"+p)
	}
	out, err := git(root, args...)
	if err != nil {
		return newCheck(name, fmt.Errorf("G3で確かめた内容と比べられません。G3からやり直してください: %w", err))
	}
	var changed []string
	for fields := splitNUL(out); len(fields) >= 2; fields = fields[2:] {
		label, ok := labels[fields[0]]
		if !ok {
			label = "内容が違う"
		}
		changed = append(changed, fields[1]+"（"+label+"）")
	}
	if rest := len(changed) - maxListed; rest > 0 {
		changed = append(changed[:maxListed], fmt.Sprintf("ほか %d件", rest))
	}
	return newCheck(name, listError(message, changed))
}
