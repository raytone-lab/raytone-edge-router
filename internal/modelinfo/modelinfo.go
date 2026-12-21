package modelinfo

import (
	"encoding/json"
	"regexp"
)

type Fields struct {
	ContextWindow    json.RawMessage `json:"context_window"`
	ContextLength    json.RawMessage `json:"context_length"`
	MaxInputTokens   json.RawMessage `json:"max_input_tokens"`
	MaxContextWindow json.RawMessage `json:"max_context_window"`
	Reasoning        json.RawMessage `json:"reasoning"`
	Levels           json.RawMessage `json:"supported_reasoning_levels"`
	FlatLevels       json.RawMessage `json:"reasoning_levels"`
	DefaultLevel     json.RawMessage `json:"default_reasoning_level"`
}

type Source struct {
	ID string `json:"id"`
	Fields
}

type Level struct {
	Effort string `json:"effort"`
}

type Capabilities struct {
	ContextWindow    int     `json:"context_window,omitempty"`
	MaxContextWindow int     `json:"max_context_window,omitempty"`
	Reasoning        *bool   `json:"reasoning,omitempty"`
	Levels           []Level `json:"supported_reasoning_levels,omitempty"`
	DefaultLevel     string  `json:"default_reasoning_level,omitempty"`
}

type Model struct {
	ID     string `json:"id"`
	Object string `json:"object"`
	Capabilities
}

func positiveSize(fields ...json.RawMessage) int {
	for _, f := range fields {
		var size int
		if json.Unmarshal(f, &size) == nil && size > 0 && size <= 1<<31-1 {
			return size
		}
	}
	return 0
}

var effortName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (f Fields) Capabilities() Capabilities {
	c := Capabilities{ContextWindow: positiveSize(f.ContextWindow, f.ContextLength, f.MaxInputTokens), MaxContextWindow: positiveSize(f.MaxContextWindow)}
	if c.MaxContextWindow < c.ContextWindow {
		c.MaxContextWindow = 0
	}
	if json.Unmarshal(f.Reasoning, &c.Reasoning) != nil {
		c.Reasoning = nil
	}
	if c.Reasoning != nil && !*c.Reasoning {
		return c
	}
	var levels []json.RawMessage
	if json.Unmarshal(f.Levels, &levels) != nil || len(levels) == 0 {
		if json.Unmarshal(f.FlatLevels, &levels) != nil {
			return c
		}
	}
	seen := make(map[string]bool)
	for _, raw := range levels {
		var level Level
		if json.Unmarshal(raw, &level) != nil && json.Unmarshal(raw, &level.Effort) != nil {
			continue
		}
		if effortName.MatchString(level.Effort) && !seen[level.Effort] {
			c.Levels = append(c.Levels, level)
			seen[level.Effort] = true
		}
	}
	var def string
	if json.Unmarshal(f.DefaultLevel, &def) == nil && seen[def] {
		c.DefaultLevel = def
	}
	return c
}
