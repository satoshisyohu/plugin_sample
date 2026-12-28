package main

import (
	"fmt"
	"regexp"
)

// price は、100万トークンあたりの単価（ドル）。キャッシュへの書き込みは、どのモデルも入力の単価から決まる。
type price struct{ input, cacheRead, output float64 }

// prices は、Claude APIの定価。2026-12-28に次のページで確認した。単価が変わったら、この表と日付を直す。
// https://platform.claude.com/docs/en/about-claude/pricing
var prices = map[string]price{
	"claude-fable-5-2":  {8, 0.20, 40},
	"claude-fable-5-1":  {10, 0.25, 50},
	"claude-fable-5":    {10, 1, 50},
	"claude-opus-5-6":   {4, 0.20, 20},
	"claude-opus-5-5":   {4, 0.20, 20},
	"claude-opus-5":     {5, 0.50, 25},
	"claude-opus-4-8":   {5, 0.50, 25},
	"claude-opus-4-7":   {5, 0.50, 25},
	"claude-opus-4-6":   {5, 0.50, 25},
	"claude-opus-4-5":   {5, 0.50, 25},
	"claude-sonnet-5-6": {2, 0.10, 10},
	"claude-sonnet-5-5": {2, 0.10, 10},
	"claude-sonnet-5":   {2, 0.20, 10},
	"claude-sonnet-4-6": {3, 0.30, 15},
	"claude-sonnet-4-5": {3, 0.30, 15},
	"claude-haiku-5-5":  {0.10, 0.01, 0.50},
	"claude-haiku-4-5":  {1, 0.10, 5},
}

// longPrices は、1回の入力がlongPromptを超えたときの単価。表にないモデルは、長さで単価が変わらない。
var longPrices = map[string]price{"claude-haiku-5-5": {0.50, 0.05, 2.50}}

const longPrompt = 100_000

// fastModels は、高速モードの単価が通常の2倍と決まっているモデル。
var fastModels = map[string]bool{
	"claude-fable-5-2": true, "claude-opus-5-6": true, "claude-opus-5-5": true, "claude-opus-5": true,
}

var modelDate = regexp.MustCompile(`-\d{8}$`)

// dollars は、小数点以下4桁までをJSONに書く。
type dollars float64

func (d dollars) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, "%.4f", float64(d)), nil }

// responseCost は、1回の応答の費用を返す。単価が分からない場合は推測せず、falseを返す。
func responseCost(model string, u responseUsage) (dollars, bool) {
	model = modelDate.ReplaceAllString(model, "")
	p, ok := prices[model]
	if long, exists := longPrices[model]; exists && u.Input+u.CacheRead+u.CacheWrite > longPrompt {
		p = long
	}
	rate := 1.0
	switch u.Speed {
	case "", "standard":
	case "fast":
		rate, ok = 2, ok && fastModels[model]
	default:
		ok = false
	}
	if u.Geo == "us" {
		rate *= 1.1
	}
	if !ok {
		return 0, false
	}
	hour := u.CacheCreation.Hour
	input := float64(u.Input) + 1.25*float64(u.CacheWrite-hour) + 2*float64(hour)
	return dollars(rate * (input*p.input + float64(u.CacheRead)*p.cacheRead + float64(u.Output)*p.output) / 1e6), true
}
