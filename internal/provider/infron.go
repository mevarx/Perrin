package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// Infron lists media and embedding models alongside chat models. Offer only
// active OpenAI-compatible LLMs that can stream a turn and call Perrin tools.
func infronChatModels(r io.Reader) ([]string, error) {
	var catalog struct {
		Data []struct {
			ID          string   `json:"id"`
			Category    string   `json:"category_type"`
			Endpoints   []string `json:"supported_endpoint_types"`
			Streaming   bool     `json:"supports_streaming"`
			ToolCalls   bool     `json:"supports_function_calling"`
			Deprecated  bool     `json:"deprecated"`
			DisplayOnly bool     `json:"is_display_only"`
		} `json:"data"`
	}
	if err := json.NewDecoder(r).Decode(&catalog); err != nil {
		return nil, fmt.Errorf("failed to decode Infron models: %w", err)
	}

	models := make([]string, 0, len(catalog.Data))
	for _, m := range catalog.Data {
		if m.ID != "" && m.Category == "LLM" && !m.Deprecated && !m.DisplayOnly &&
			m.Streaming && m.ToolCalls && slices.Contains(m.Endpoints, "openai") {
			models = append(models, m.ID)
		}
	}
	if len(catalog.Data) > 0 && len(models) == 0 {
		return nil, fmt.Errorf("received %d entries from Infron but no compatible chat models. Check the catalog for active OpenAI-compatible models with streaming and tool calling", len(catalog.Data))
	}
	return models, nil
}
