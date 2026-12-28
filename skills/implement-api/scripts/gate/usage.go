package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const usageFile = "usage.json"

// taskUsage は、作業で使ったトークン数。作業が複数の会話にまたがることがあるため、会話ごとに分けて持つ。
type taskUsage struct {
	Sessions map[string]sessionUsage `json:"sessions"`
}

type sessionUsage struct {
	Through time.Time `json:"through"` // どのゲートの実行までを数えたか
	// Agents は、担当とモデルごとの使用量。単価は変わるため、金額ではなくトークン数で残す。
	Agents map[string]map[string]tokens `json:"agents"`
}

type tokens struct {
	Calls      int `json:"calls"`
	Input      int `json:"input"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Output     int `json:"output"`
}

// transcriptLine は、Claude Codeが残す会話の記録のうち、集計に使うもの。
type transcriptLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Agent     string    `json:"attributionAgent"`
	Sidechain bool      `json:"isSidechain"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			Input      int `json:"input_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
			Output     int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// recordUsage は、最初のゲートから最後のゲートまでに使ったトークン数を記録する。
// 同じ会話には別の話題も混ざるため、ゲートの後のやり取りは数えない。
func recordUsage(input hookInput, tasks []task) error {
	if input.SessionID == "" || input.TranscriptPath == "" {
		return nil
	}
	for _, t := range tasks {
		history, err := readHistory(t.workDir)
		if err != nil {
			return err
		}
		if len(history) == 0 || !t.current() {
			continue
		}
		from, through := history[0].Time, history[len(history)-1].Time
		path := filepath.Join(t.workDir, usageFile)
		usage, err := loadUsage(path)
		if err != nil {
			return err
		}
		if usage.Sessions[input.SessionID].Through.Equal(through) {
			continue
		}
		agents, err := countTokens(input.TranscriptPath, from, through)
		if err != nil {
			return err
		}
		if len(agents) == 0 {
			continue
		}
		usage.Sessions[input.SessionID] = sessionUsage{Through: through, Agents: agents}
		if err := writeJSON(path, usage); err != nil {
			return err
		}
	}
	return nil
}

func loadUsage(path string) (taskUsage, error) {
	usage := taskUsage{Sessions: map[string]sessionUsage{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return usage, nil
	}
	if err != nil {
		return usage, err
	}
	err = json.Unmarshal(data, &usage)
	return usage, err
}

// countTokens は、進行役の記録と、同じ名前のフォルダにある各担当の記録を集計する。
func countTokens(transcript string, from, through time.Time) (map[string]map[string]tokens, error) {
	files := []string{transcript}
	dir := filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents")
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".jsonl") {
			files = append(files, path)
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// 1回の応答が複数の行に分かれ、同じ使用量が繰り返し書かれるため、応答のIDごとに1回だけ数える。
	responses := map[string]transcriptLine{}
	for _, f := range files {
		err := eachLine(f, func(line []byte) error {
			var l transcriptLine
			// 集計に関係のない行は形式が違うことがあるため、読めなくても止めない。
			if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.Message.ID == "" {
				return nil
			}
			if !l.Timestamp.Before(from) && !l.Timestamp.After(through) {
				responses[l.Message.ID] = l
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	agents := map[string]map[string]tokens{}
	for _, l := range responses {
		name := l.Agent
		if name == "" && !l.Sidechain {
			name = "main"
		} else if name == "" {
			name = "unknown"
		}
		if agents[name] == nil {
			agents[name] = map[string]tokens{}
		}
		sum, u := agents[name][l.Message.Model], l.Message.Usage
		agents[name][l.Message.Model] = tokens{sum.Calls + 1, sum.Input + u.Input, sum.CacheRead + u.CacheRead,
			sum.CacheWrite + u.CacheWrite, sum.Output + u.Output}
	}
	return agents, nil
}
