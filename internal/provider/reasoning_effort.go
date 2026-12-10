package provider

import (
	"strings"
	"time"
)

// modelSnapshot recognizes the ID and its dated snapshots while excluding
// siblings with different API capabilities, such as Chat or Responses-only IDs.
func modelSnapshot(model, base string) bool {
	if model == base {
		return true
	}
	date, ok := strings.CutPrefix(model, base+"-")
	if !ok {
		return false
	}
	_, err := time.Parse("2006-01-02", date)
	return err == nil
}

func openAIFinalEffort(model string) string {
	switch {
	case modelSnapshot(model, "gpt-5"), modelSnapshot(model, "gpt-5-mini"), modelSnapshot(model, "gpt-5-nano"):
		return "minimal"
	case modelSnapshot(model, "gpt-5.1"), modelSnapshot(model, "gpt-5.2"):
		return "none"
	default:
		return ""
	}
}

func anthropicSupportsEffort(model string) bool {
	return modelSnapshot(model, "claude-opus-4-5") || modelSnapshot(model, "claude-opus-4-6") || modelSnapshot(model, "claude-sonnet-4-6")
}
