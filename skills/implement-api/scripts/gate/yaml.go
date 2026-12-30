package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// yamlDocument は、it-cases.yaml で使う範囲のYAML。最上位には「キー: 値」と「キー: 項目の一覧」だけを置ける。
type yamlDocument struct {
	scalars map[string]string
	lists   map[string][]map[string]string
}

var (
	yamlPair = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):(?:\s+(.*))?$`)
	yamlItem = regexp.MustCompile(`^-(\s+)(\S.*)$`)
)

// parseYAML は、標準ライブラリにYAMLの読み取りがないため、必要な範囲だけを読む。
// 読み違えたまま判定しないよう、対応していない書き方は、推測せずにエラーにする。
func parseYAML(text string) (yamlDocument, error) {
	doc := yamlDocument{map[string]string{}, map[string][]map[string]string{}}
	var list string // 読んでいる一覧のキー
	var item map[string]string
	dashIndent, keyIndent := -1, -1

	for i, line := range strings.Split(text, "\n") {
		fail := func(format string, args ...any) (yamlDocument, error) {
			return yamlDocument{}, fmt.Errorf("%d行目: %s", i+1, fmt.Sprintf(format, args...))
		}
		line = strings.TrimRight(line, " \r")
		body := strings.TrimLeft(line, " ")
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		indent := len(line) - len(body)

		if m := yamlItem.FindStringSubmatch(body); m != nil {
			if list == "" || (dashIndent >= 0 && indent != dashIndent) {
				return fail("一覧の「-」の位置が正しくありません")
			}
			dashIndent, keyIndent = indent, indent+1+len(m[1])
			item = map[string]string{}
			doc.lists[list] = append(doc.lists[list], item)
			indent, body = keyIndent, m[2]
		}
		m := yamlPair.FindStringSubmatch(body)
		if m == nil {
			return fail("「キー: 値」の形で、1行に書いてください: %s", body)
		}
		key, raw := m[1], m[2]
		if indent > 0 {
			if item == nil || indent != keyIndent {
				return fail("字下げが、ほかの項目とそろっていません")
			}
			if _, ok := item[key]; ok {
				return fail("%s が重複しています", key)
			}
			value, err := yamlScalar(raw)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			item[key] = value
			continue
		}

		_, scalar := doc.scalars[key]
		if _, ok := doc.lists[key]; ok || scalar {
			return fail("%s が重複しています", key)
		}
		list, item, dashIndent, keyIndent = "", nil, -1, -1
		switch raw {
		case "":
			list = key
			doc.lists[key] = nil
		case "[]":
			doc.lists[key] = nil
		default:
			value, err := yamlScalar(raw)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			doc.scalars[key] = value
		}
	}
	return doc, nil
}

func yamlScalar(raw string) (string, error) {
	switch {
	case raw == "":
		return "", nil
	case raw[0] == '"':
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", fmt.Errorf("二重引用符の使い方が正しくありません")
		}
		return value, nil
	case raw[0] == '\'':
		inner := strings.ReplaceAll(raw[1:], "''", "\x00")
		if strings.Index(inner, "'") != len(inner)-1 || inner == "" {
			return "", fmt.Errorf("引用符の使い方が正しくありません")
		}
		return strings.ReplaceAll(inner[:len(inner)-1], "\x00", "'"), nil
	case strings.ContainsRune("[]{}&*!|>%@`,#?", rune(raw[0])) || strings.HasPrefix(raw, "- ") ||
		strings.Contains(raw, ": ") || strings.HasSuffix(raw, ":") || strings.Contains(raw, " #"):
		// YAMLでは別の意味になるため、ほかのツールと読み方が食い違う。
		return "", fmt.Errorf("記号を含む値は、全体を二重引用符で囲んで1行に書いてください: %s", raw)
	}
	return raw, nil
}
