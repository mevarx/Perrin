package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mevarx/Perrin/internal/config"
)

func TestNativeReasoningEffortWireFormat(t *testing.T) {
	for _, tc := range []struct {
		name, provider, model, configured, want string
		final                                   bool
	}{
		{name: "openai dated model", provider: "openai", model: "gpt-5-mini-2025-08-07", configured: "high", want: `"high"`},
		{name: "openai final response", provider: "openai", model: "gpt-5.2", configured: "high", want: `"none"`, final: true},
		{name: "openai legacy", provider: "openai", model: "gpt-4o", configured: "medium"},
		{name: "openai unsupported sibling", provider: "openai", model: "gpt-5-chat-latest", configured: "low"},
		{name: "custom gateway", provider: "custom", model: "gpt-5", configured: "high"},
		{name: "anthropic", provider: "anthropic", model: "claude-sonnet-4-6", configured: "low", want: `{"effort":"low"}`},
		{name: "anthropic omitted", provider: "anthropic", model: "claude-opus-4-6"},
		{name: "anthropic legacy", provider: "anthropic", model: "claude-haiku-4-5", configured: "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := "reasoning_effort"
			if tc.provider == "anthropic" {
				field = "output_config"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if string(body[field]) != tc.want {
					t.Errorf("%s = %s, want %s", field, body[field], tc.want)
				}
				if tc.final && (string(body["max_completion_tokens"]) != "96" || body["max_tokens"] != nil) {
					t.Errorf("final request limit = %s, legacy max_tokens = %s", body["max_completion_tokens"], body["max_tokens"])
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.provider == "anthropic" {
					_, _ = fmt.Fprint(w, sseLine(`{"type":"message_stop"}`))
				} else {
					_, _ = fmt.Fprint(w, sseLine("[DONE]"))
				}
			}))
			defer srv.Close()
			cfg := config.GatewayConfig{BaseURL: srv.URL, APIKey: "test-key", ReasoningEffort: tc.configured}
			var p Provider = NewGatewayProxyProvider(tc.provider, cfg)
			if tc.provider == "anthropic" {
				p = NewAnthropicProvider(cfg)
			}
			stream := p.Stream
			if tc.final {
				stream = p.(FinalResponseStreamer).StreamFinal
			}
			ch, err := stream(t.Context(), tc.model, []Message{{Role: "user", Content: "hi"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			drainChunks(t, ch)
		})
	}
}
