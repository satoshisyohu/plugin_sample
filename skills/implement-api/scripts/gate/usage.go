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

// taskUsage は、作業で使った費用。作業が複数の会話にまたがることがあるため、会話ごとに分けて持つ。
type taskUsage struct {
	cost
	Sessions map[string]sessionUsage `json:"sessions"`
}

type sessionUsage struct {
	cost
	Through time.Time             `json:"through"` // どのゲートの実行までを数えたか
	Agents  map[string]agentUsage `json:"agents"`
}

type agentUsage struct {
	cost
	Models map[string]modelUsage `json:"models"`
}

// modelUsage には、単価が変わっても比べられるように、トークン数も残す。
type modelUsage struct {
	cost
	Calls        int `json:"calls"`
	Input        int `json:"input"`
	CacheRead    int `json:"cacheRead"`
	CacheWrite5m int `json:"cacheWrite5m"`
	CacheWrite1h int `json:"cacheWrite1h"`
	Output       int `json:"output"`
}

type cost struct {
	USD      dollars `json:"usd"`
	Unpriced int     `json:"unpricedCalls,omitempty"` // 単価が分からず、金額に含めていない応答の数
}

func (c *cost) add(other cost) {
	c.USD += other.USD
	c.Unpriced += other.Unpriced
}

type responseUsage struct {
	Input         int `json:"input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	CacheWrite    int `json:"cache_creation_input_tokens"`
	CacheCreation struct {
		Hour int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	Output int    `json:"output_tokens"`
	Speed  string `json:"speed"`
	Geo    string `json:"inference_geo"`
}

// transcriptLine は、Claude Codeが残す会話の記録のうち、集計に使うもの。
type transcriptLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Agent     string    `json:"attributionAgent"`
	Sidechain bool      `json:"isSidechain"`
	Message   struct {
		ID    string        `json:"id"`
		Model string        `json:"model"`
		Usage responseUsage `json:"usage"`
	} `json:"message"`
}

// recordUsage は、最初のゲートから最後のゲートまでに使った費用を記録する。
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
		session, err := countUsage(input.TranscriptPath, from, through)
		if err != nil {
			return err
		}
		if len(session.Agents) == 0 {
			continue
		}
		session.Through = through
		usage.Sessions[input.SessionID] = session
		usage.cost = cost{}
		for _, s := range usage.Sessions {
			usage.add(s.cost)
		}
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

// countUsage は、進行役の記録と、同じ名前のフォルダにある各担当の記録を集計する。
func countUsage(transcript string, from, through time.Time) (sessionUsage, error) {
	session := sessionUsage{Agents: map[string]agentUsage{}}
	files := []string{transcript}
	dir := filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents")
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".jsonl") {
			files = append(files, path)
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return session, err
	}

	// 1回の応答が複数の行に分かれ、同じ使用量が繰り返し書かれるため、応答のIDごとに1回だけ数える。
	responses := map[string]transcriptLine{}
	for _, f := range files {
		err := eachLine(f, func(line []byte) error {
			var l transcriptLine
			// 集計に関係のない行は形式が違うことがあるため、読めなくても止めない。<synthetic>は、APIを呼ばずに作られた応答。
			if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.Message.ID == "" || l.Message.Model == "<synthetic>" {
				return nil
			}
			if !l.Timestamp.Before(from) && !l.Timestamp.After(through) {
				responses[l.Message.ID] = l
			}
			return nil
		})
		if err != nil {
			return session, err
		}
	}

	for _, l := range responses {
		name := l.Agent
		if name == "" && !l.Sidechain {
			name = "main"
		} else if name == "" {
			name = "unknown"
		}
		agent, ok := session.Agents[name]
		if !ok {
			agent.Models = map[string]modelUsage{}
		}
		u := l.Message.Usage
		var c cost
		if usd, ok := responseCost(l.Message.Model, u); ok {
			c.USD = usd
		} else {
			c.Unpriced = 1
		}
		m := agent.Models[l.Message.Model]
		m.add(c)
		m.Calls++
		m.Input += u.Input
		m.CacheRead += u.CacheRead
		m.CacheWrite5m += u.CacheWrite - u.CacheCreation.Hour
		m.CacheWrite1h += u.CacheCreation.Hour
		m.Output += u.Output
		agent.Models[l.Message.Model] = m
		agent.add(c)
		session.Agents[name] = agent
		session.add(c)
	}
	return session, nil
}
