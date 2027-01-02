package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mevarx/Perrin/internal/config"
)

func TestGatewayProxyProvider_Models(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Fatalf("expected path /models, got %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret-key" {
			t.Fatalf("expected auth header Bearer secret-key, got %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"data": [{"id": "auto"}, {"id": "auto/coding"}, {"id": "claude-sonnet-4.5"}]}`)
	}))
	defer server.Close()

	cfg := config.GatewayConfig{
		BaseURL:      server.URL,
		APIKey:       "secret-key",
		DefaultModel: "auto",
	}

	provider := NewGatewayProxyProvider("omniroute", cfg)
	if provider.Name() != "omniroute" {
		t.Fatalf("expected name omniroute, got %s", provider.Name())
	}

	models, err := provider.Models(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models))
	}
	if models[0] != "auto" || models[1] != "auto/coding" || models[2] != "claude-sonnet-4.5" {
		t.Fatalf("unexpected models list: %v", models)
	}
}

func TestInfronChatModels(t *testing.T) {
	catalog := `{"data":[
		{"id":"qwen/qwen3.6-plus","category_type":"LLM","supported_endpoint_types":["openai"],"supports_streaming":true,"supports_function_calling":true},
		{"id":"image","category_type":"Image","supported_endpoint_types":["openai"]},
		{"id":"other","category_type":"LLM","supported_endpoint_types":["decisions"],"supports_streaming":true,"supports_function_calling":true},
		{"id":"old","category_type":"LLM","supported_endpoint_types":["openai"],"supports_streaming":true,"supports_function_calling":true,"deprecated":true},
		{"id":"listed","category_type":"LLM","supported_endpoint_types":["openai"],"supports_streaming":true,"supports_function_calling":true,"is_display_only":true},
		{"id":"no-stream","category_type":"LLM","supported_endpoint_types":["openai"],"supports_function_calling":true},
		{"id":"no-tools","category_type":"LLM","supported_endpoint_types":["openai"],"supports_streaming":true}
	]}`
	got, err := infronChatModels(strings.NewReader(catalog))
	if err != nil || len(got) != 1 || got[0] != "qwen/qwen3.6-plus" {
		t.Fatalf("unexpected Infron model list %v, err %v", got, err)
	}
	if _, err := infronChatModels(strings.NewReader(`{"data":[`)); err == nil {
		t.Fatal("truncated Infron catalog should return an error")
	}
}

func TestInfronChatModelsNoMatches(t *testing.T) {
	// A populated catalog with changed capability fields must not look empty.
	models, err := infronChatModels(strings.NewReader(`{"data":[{"id":"qwen/qwen3.6-plus"}]}`))
	if len(models) != 0 || err == nil || !strings.Contains(err.Error(), "no compatible chat models") {
		t.Fatalf("expected an Infron compatibility error, got %v, %v", models, err)
	}

	models, err = infronChatModels(strings.NewReader(`{"data":[]}`))
	if len(models) != 0 || err != nil {
		t.Fatalf("expected an empty catalog, got %v, %v", models, err)
	}
}

func TestGatewayProxyProvider_UnreachableError(t *testing.T) {
	cfg := config.GatewayConfig{
		BaseURL:      "http://localhost:59999/v1",
		APIKey:       "",
		DefaultModel: "auto",
	}

	provider := NewGatewayProxyProvider("omniroute", cfg)
	_, err := provider.Models(context.Background())
	if err == nil {
		t.Fatal("expected error for unreachable gateway, got nil")
	}

	expectedSubstring := `provider "omniroute" unreachable at http://localhost:59999/v1`
	if !strings.Contains(err.Error(), expectedSubstring) {
		t.Fatalf("expected error containing %q, got %q", expectedSubstring, err.Error())
	}
}

func TestGatewayProxyProvider_Stream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("expected path /chat/completions, got %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"content": "Hello"}}]} `)
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"content": " world"}}]} `)
		fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer server.Close()

	cfg := config.GatewayConfig{
		BaseURL:      server.URL,
		APIKey:       "",
		DefaultModel: "auto",
	}

	provider := NewGatewayProxyProvider("omniroute", cfg)
	ch, err := provider.Stream(context.Background(), "auto", []Message{
		{Role: "user", Content: "hi"},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var text string
	done := false
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("unexpected chunk error: %v", chunk.Err)
		}
		text += chunk.Delta
		if chunk.Done {
			done = true
		}
	}

	if !done {
		t.Fatal("expected stream done flag to be true")
	}
	if text != "Hello world" {
		t.Fatalf("expected 'Hello world', got %q", text)
	}
}

// Non-SSE 200 must surface as error with body, not empty stream.
func TestGatewayProxyProvider_NonSSE200ResponseIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintln(w, `<html><body>quota exceeded</body></html>`)
	}))
	defer server.Close()

	provider := NewGatewayProxyProvider("omniroute", config.GatewayConfig{BaseURL: server.URL})
	_, err := provider.Stream(context.Background(), "auto", []Message{{Role: "user", Content: "hi"}}, nil)
	if err == nil {
		t.Fatal("expected an error for a non-SSE 200 response")
	}
	if !strings.Contains(err.Error(), "non-SSE") || !strings.Contains(err.Error(), "quota exceeded") {
		t.Errorf("error should name the content-type and include the body snippet, got %q", err.Error())
	}
}

// In-band {"error":...} must surface as chunk error, not empty success.
func TestGatewayProxyProvider_InBandErrorPayloadSurfaces(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`)
	}))
	defer server.Close()

	provider := NewGatewayProxyProvider("omniroute", config.GatewayConfig{BaseURL: server.URL})
	ch, err := provider.Stream(context.Background(), "auto", []Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var gotErr error
	for chunk := range ch {
		if chunk.Err != nil {
			gotErr = chunk.Err
		}
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "quota") {
		t.Errorf("expected the in-band error message, got %v", gotErr)
	}
}

// New id at same index starts new call; otherwise args merge/corrupt.
func TestStreamOpenAISSEToolCallIDReset(t *testing.T) {
	body := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"write_file","arguments":"{\"path\":\"a\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_b","function":{"name":"write_file","arguments":"{\"path\":\"b\"}"}}]}}]}`,
		`data: {"choices":[{"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		streamOpenAISSE(context.Background(), strings.NewReader(body), ch, "test")
	}()

	var calls []ToolCall
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("chunk error: %v", chunk.Err)
		}
		calls = append(calls, chunk.ToolCalls...)
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 distinct tool calls, got %d: %+v", len(calls), calls)
	}
	ids := map[string]string{calls[0].ID: string(calls[0].Args), calls[1].ID: string(calls[1].Args)}
	if ids["call_a"] != `{"path":"a"}` || ids["call_b"] != `{"path":"b"}` {
		t.Errorf("arguments were merged or corrupted: %v", ids)
	}
}

// Truncation is a terminal finish, not an error: the loop keeps the partial
// answer and warns the user exactly once.
func TestStreamOpenAISSEFinishReasonLengthIsTruncation(t *testing.T) {
	body := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"partial answer"}}]}`,
		`data: {"choices":[{"finish_reason":"length"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		streamOpenAISSE(context.Background(), strings.NewReader(body), ch, "test")
	}()

	var gotFinish string
	var text string
	var last StreamChunk
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("truncation must not surface as a stream error, got %v", chunk.Err)
		}
		if chunk.FinishReason != "" {
			gotFinish = chunk.FinishReason
		}
		text += chunk.Delta
		last = chunk
	}
	if gotFinish != "length" {
		t.Errorf("expected FinishReason length, got %q", gotFinish)
	}
	if !last.Done {
		t.Errorf("expected a terminal Done chunk, got %+v", last)
	}
	if text != "partial answer" {
		t.Errorf("content chunks must still be delivered before truncation, got %q", text)
	}
}

// Cancel must close channel without leaking goroutine.
func TestStreamOpenAISSECancelAbortsCleanly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := 0; ; i++ {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"chunk%d\"}}]}\n\n", i)
			flusher.Flush()
		}
	}))
	defer server.Close()

	provider := NewGatewayProxyProvider("omniroute", config.GatewayConfig{BaseURL: server.URL})
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := provider.Stream(ctx, "auto", []Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	<-ch // read one chunk
	cancel()

	select {
	case <-time.After(3 * time.Second):
		t.Fatal("stream channel was not closed after cancellation; goroutine leak")
	case <-ch:
		// drain until closed
		for range ch {
		}
	}
}

func TestBuildOpenAIToolsDefaultsNullSchema(t *testing.T) {
	tools := buildOpenAITools([]ToolSpec{{Name: "t", Description: "d", Parameters: nil}})
	if got := string(tools[0].Function.Parameters); !strings.Contains(got, `"type":"object"`) {
		t.Errorf("expected defaulted parameters schema, got %q", got)
	}
}

func TestGatewayProxyProvider_StreamMultipleToolCallsOrdered(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Send fragmented tool calls (deliberately out of order: index 1 first, then index 0)
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"tool_calls": [{"index": 1, "id": "call_b", "function": {"name": "tool_b", "arguments": "{\"b\":"}}]}}]} `)
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"tool_calls": [{"index": 0, "id": "call_a", "function": {"name": "tool_a", "arguments": "{\"a\":"}}]}}]} `)
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"tool_calls": [{"index": 1, "function": {"arguments": "2}"}}]}}]} `)
		fmt.Fprintln(w, `data: {"choices": [{"delta": {"tool_calls": [{"index": 0, "function": {"arguments": "1}"}}]}}]} `)
		fmt.Fprintln(w, `data: {"choices": [{"finish_reason": "tool_calls"}]}`)
		fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer server.Close()

	cfg := config.GatewayConfig{
		BaseURL:      server.URL,
		APIKey:       "",
		DefaultModel: "auto",
	}

	provider := NewGatewayProxyProvider("testprov", cfg)
	ch, err := provider.Stream(context.Background(), "auto", []Message{
		{Role: "user", Content: "call tools"},
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var assembledTools []ToolCall
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("chunk error: %v", chunk.Err)
		}
		if len(chunk.ToolCalls) > 0 {
			assembledTools = append(assembledTools, chunk.ToolCalls...)
		}
	}

	if len(assembledTools) != 2 {
		t.Fatalf("expected 2 assembled tool calls, got %d", len(assembledTools))
	}

	if assembledTools[0].ID != "call_a" || assembledTools[0].Name != "tool_a" {
		t.Errorf("expected tool 0 to be call_a, got %+v", assembledTools[0])
	}
	if string(assembledTools[0].Args) != `{"a":1}` {
		t.Errorf("expected args '{\"a\":1}', got %s", string(assembledTools[0].Args))
	}

	if assembledTools[1].ID != "call_b" || assembledTools[1].Name != "tool_b" {
		t.Errorf("expected tool 1 to be call_b, got %+v", assembledTools[1])
	}
	if string(assembledTools[1].Args) != `{"b":2}` {
		t.Errorf("expected args '{\"b\":2}', got %s", string(assembledTools[1].Args))
	}
}

func TestGatewayFinalResponsePreservesSchemaOrder(t *testing.T) {
	payloads := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		payloads <- payload
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	p := NewGatewayProxyProvider("fixture", config.GatewayConfig{BaseURL: server.URL})
	history := []Message{{Role: "user", Content: "Summarize"}}
	specs := []ToolSpec{{Name: "first", Parameters: json.RawMessage(`{}`)}, {Name: "second", Parameters: json.RawMessage(`{}`)}}
	for _, stream := range []func(context.Context, string, []Message, []ToolSpec) (<-chan StreamChunk, error){p.Stream, p.StreamFinal} {
		ch, err := stream(t.Context(), "m", history, specs)
		if err != nil {
			t.Fatal(err)
		}
		for range ch {
		}
	}
	regular, final := <-payloads, <-payloads
	regularTools, _ := json.Marshal(regular["tools"])
	finalTools, _ := json.Marshal(final["tools"])
	if string(regularTools) != string(finalTools) || regular["tool_choice"] != nil ||
		final["tool_choice"] != "none" || final["max_tokens"] != float64(96) {
		t.Fatalf("unexpected gateway request pair: %+v, %+v", regular, final)
	}
}

func TestStreamOpenAISSEPreservesThoughtSignatureExtraContent(t *testing.T) {
	ch := make(chan StreamChunk, 8)
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"file_read","arguments":"{\"path\":\".\"}"},"extra_content":{"google":{"thought_signature":"sig_abc123"}}}]}}]}`,
		`data: {"choices":[{"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
	}, "\n")

	streamOpenAISSE(context.Background(), strings.NewReader(sse), ch, "gemini")
	close(ch)

	var calls []ToolCall
	for chunk := range ch {
		calls = append(calls, chunk.ToolCalls...)
	}
	if len(calls) != 1 {
		t.Fatalf("got %d tool calls, want 1", len(calls))
	}
	wantExtra := `{"google":{"thought_signature":"sig_abc123"}}`
	if string(calls[0].ExtraContent) != wantExtra {
		t.Fatalf("ExtraContent = %s, want %s", calls[0].ExtraContent, wantExtra)
	}

	msgs := buildOpenAIMessages([]Message{{
		Role:      "assistant",
		ToolCalls: calls,
	}})
	if len(msgs) != 1 || len(msgs[0].ToolCalls) != 1 {
		t.Fatalf("unexpected openAI messages: %+v", msgs)
	}
	if string(msgs[0].ToolCalls[0].ExtraContent) != wantExtra {
		t.Fatalf("round-tripped ExtraContent = %s, want %s", msgs[0].ToolCalls[0].ExtraContent, wantExtra)
	}
}
