package models

import (
	"errors"
	"regexp"
	"time"
)

// ClaudeUsage is the running total of the owner's Claude Code usage. There is
// one record. The nightly job on the owner's machine reads it, adds what is new
// since UpdatedAt and stores it back.
type ClaudeUsage struct {
	UpdatedAt        time.Time              `bson:"updated_at" json:"updatedAt"`
	FirstSessionDate time.Time              `bson:"first_session_date" json:"firstSessionDate"`
	Totals           UsageTotals            `bson:"totals" json:"totals"`
	Models           map[string]ModelTokens `bson:"models" json:"models"`
	Daily            []UsageDay             `bson:"daily" json:"daily"`
}

type UsageTotals struct {
	Tokens   int64 `bson:"tokens" json:"tokens"` // always the sum of Models, set by the server
	Sessions int64 `bson:"sessions" json:"sessions"`
	Messages int64 `bson:"messages" json:"messages"`
}

type ModelTokens struct {
	Input      int64 `bson:"input" json:"inputTokens"`
	Output     int64 `bson:"output" json:"outputTokens"`
	CacheRead  int64 `bson:"cache_read" json:"cacheReadInputTokens"`
	CacheWrite int64 `bson:"cache_write" json:"cacheCreationInputTokens"`
}

func (t ModelTokens) covers(old ModelTokens) bool {
	return t.Input >= old.Input && t.Output >= old.Output &&
		t.CacheRead >= old.CacheRead && t.CacheWrite >= old.CacheWrite
}

type UsageDay struct {
	Date          string           `bson:"date" json:"date"` // YYYY-MM-DD, India time
	Messages      int64            `bson:"messages" json:"messages"`
	Sessions      int64            `bson:"sessions" json:"sessions"`
	ToolCalls     int64            `bson:"tool_calls" json:"toolCalls"`
	TokensByModel map[string]int64 `bson:"tokens_by_model" json:"tokensByModel"`
}

func (d UsageDay) covers(old UsageDay) bool {
	for model, tokens := range old.TokensByModel {
		if d.TokensByModel[model] < tokens {
			return false
		}
	}
	return d.Messages >= old.Messages && d.Sessions >= old.Sessions && d.ToolCalls >= old.ToolCalls
}

var (
	usageDate   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	errNegative = errors.New("counts cannot be negative")
)

// Validate checks that the record is complete and adds up.
func (u ClaudeUsage) Validate() error {
	if u.UpdatedAt.IsZero() || len(u.Models) == 0 || len(u.Daily) == 0 {
		return errors.New("updatedAt, models and daily are required")
	}
	if u.Totals.Sessions < 0 || u.Totals.Messages < 0 {
		return errNegative
	}
	for _, tokens := range u.Models {
		if !tokens.covers(ModelTokens{}) {
			return errNegative
		}
	}
	var daily int64
	previous := ""
	for _, day := range u.Daily {
		if !usageDate.MatchString(day.Date) || day.Date <= previous {
			return errors.New("daily must hold each YYYY-MM-DD date once, in order")
		}
		previous = day.Date
		if !day.covers(UsageDay{}) {
			return errNegative
		}
		for _, tokens := range day.TokensByModel {
			if tokens < 0 {
				return errNegative
			}
			daily += tokens
		}
	}
	if daily != u.TotalTokens() {
		return errors.New("tokens per day and tokens per model do not add up to the same total")
	}
	return nil
}

func (u ClaudeUsage) TotalTokens() int64 {
	var total int64
	for _, t := range u.Models {
		total += t.Input + t.Output + t.CacheRead + t.CacheWrite
	}
	return total
}

// Covers reports whether u keeps everything old already counted.
func (u ClaudeUsage) Covers(old ClaudeUsage) bool {
	if !u.UpdatedAt.After(old.UpdatedAt) ||
		u.Totals.Sessions < old.Totals.Sessions || u.Totals.Messages < old.Totals.Messages {
		return false
	}
	for model, tokens := range old.Models {
		if !u.Models[model].covers(tokens) {
			return false
		}
	}
	days := make(map[string]UsageDay, len(u.Daily))
	for _, day := range u.Daily {
		days[day.Date] = day
	}
	for _, day := range old.Daily {
		if now, ok := days[day.Date]; !ok || !now.covers(day) {
			return false
		}
	}
	return true
}
