package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mevarx/Perrin/internal/agent"
	"github.com/mevarx/Perrin/internal/provider"
	"github.com/mevarx/Perrin/internal/tools"
)

// headlessScriptProvider replays one queued chunk slice per Stream call, so a
// test can shape a whole turn without a network provider.
type headlessScriptProvider struct {
	mu            sync.Mutex
	scripts       [][]provider.StreamChunk
	specs         [][]provider.ToolSpec
	systemPrompts []string
}

func TestHeadlessRequestBudgetResetsForTheNextTurn(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{{ID: "first", Name: "file_read", Args: json.RawMessage(`{"path":"first.txt"}`)}}}},
		{{ToolCalls: []provider.ToolCall{{ID: "second", Name: "file_read", Args: json.RawMessage(`{"path":"second.txt"}`)}}}},
		{{Delta: "Second turn answered", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, nil)
	loop.MaxTurnRequests = 2
	loop.TurnBudgetHints = true
	if err := loop.ToolRegistry.Register(&tools.FileReadTool{WorkspaceRoot: loop.WorkspaceRoot}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	in := strings.NewReader("{\"type\":\"user\",\"text\":\"First turn\"}\n{\"type\":\"user\",\"text\":\"Second turn\"}\n")
	if err := runHeadless(t.Context(), in, &out, loop); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{`"status":"budget_exhausted"`, `"status":"completed"`, "Second turn answered"} {
		if !strings.Contains(out.String(), wanted) {
			t.Fatalf("missing %q in transcript:\n%s", wanted, &out)
		}
	}
	if len(p.specs) != 3 {
		t.Fatalf("provider calls = %d, want 3 across two turns", len(p.specs))
	}
	if slices.ContainsFunc(loop.Session.History(), func(m provider.Message) bool {
		return strings.Contains(m.Content, "[Perrin turn budget")
	}) {
		t.Fatal("budget text was persisted in the session")
	}
}

func TestHeadlessLeanProfileSurvivesSessionAndPlanCommands(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)
	loop.PromptProfile = agent.PromptProfileLean
	loop.Session.SetSystemMessage("prompt loaded from the previous run")
	if err := loop.ToolRegistry.Register(&tools.FileReadTool{WorkspaceRoot: loop.WorkspaceRoot}); err != nil {
		t.Fatal(err)
	}
	if err := loop.ToolRegistry.Register(&tools.PlanTool{Store: tools.NewPlanStore()}); err != nil {
		t.Fatal(err)
	}
	var in bytes.Buffer
	for _, input := range []string{"Start", "/clear", "After clear", "/new", "After new", "/plan Review the approach", "/plan apply"} {
		if err := json.NewEncoder(&in).Encode(map[string]string{"type": "user", "text": input}); err != nil {
			t.Fatal(err)
		}
	}
	if err := runHeadless(t.Context(), &in, io.Discard, loop); err != nil {
		t.Fatal(err)
	}
	lean := "You are Perrin, a coding agent."
	wanted := []string{lean, lean, lean, "You are Perrin in read-only planning mode.", lean}
	if len(p.systemPrompts) != len(wanted) {
		t.Fatalf("got %d provider requests, want %d", len(p.systemPrompts), len(wanted))
	}
	for i, prefix := range wanted {
		if !strings.HasPrefix(p.systemPrompts[i], prefix) {
			t.Errorf("request %d system prompt = %q, want prefix %q", i, p.systemPrompts[i], prefix)
		}
		if hasPlanTool := slices.ContainsFunc(p.specs[i], func(spec provider.ToolSpec) bool {
			return spec.Name == "plan"
		}); hasPlanTool != (prefix == lean) {
			t.Errorf("request %d plan tool advertised = %t", i, hasPlanTool)
		}
	}
}

func TestHeadlessPlanDraftAndApply(t *testing.T) {
	for _, applyAllowed := range []bool{true, false} {
		name := "apply allowed"
		if !applyAllowed {
			name = "apply denied by policy"
		}
		t.Run(name, func(t *testing.T) {
			write := provider.ToolCall{ID: "write", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"done"}`)}
			blockedWrite := write
			blockedWrite.ID = "blocked-write"
			read := provider.ToolCall{ID: "read", Name: "file_read", Args: json.RawMessage(`{"path":"source.txt"}`)}
			p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
				{{ToolCalls: []provider.ToolCall{read, blockedWrite}}},
				{{Delta: "Write the agreed result to result.txt.", Done: true}},
				{{ToolCalls: []provider.ToolCall{write}}},
				{{Delta: "Finished.", Done: true}},
			}}
			policy := headlessPolicy{AutoApprove: []string{"file_write"}}
			if !applyAllowed {
				policy.Deny = []string{"file_write"}
			}
			loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(policy))
			if err := os.WriteFile(filepath.Join(loop.WorkspaceRoot, "source.txt"), []byte("workspace evidence"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, tool := range []tools.Tool{
				&tools.FileReadTool{WorkspaceRoot: loop.WorkspaceRoot},
				&tools.FileWriteTool{WorkspaceRoot: loop.WorkspaceRoot},
			} {
				if err := loop.ToolRegistry.Register(tool); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			input := strings.NewReader("{\"type\":\"user\",\"text\":\"/plan Produce a result\"}\n{\"type\":\"user\",\"text\":\"/plan apply\"}\n")
			if err := runHeadless(t.Context(), input, &out, loop); err != nil {
				t.Fatal(err)
			}
			for _, wanted := range []string{"workspace evidence", "tool unavailable in read-only planning mode", "A plan is ready"} {
				if !strings.Contains(out.String(), wanted) {
					t.Fatalf("missing %q from headless transcript:\n%s", wanted, &out)
				}
			}
			if len(p.specs) != 4 || len(p.specs[0]) != 1 || p.specs[0][0].Name != "file_read" {
				t.Fatalf("unexpected planning tool schemas: %+v", p.specs)
			}
			if !slices.ContainsFunc(loop.Session.History(), func(m provider.Message) bool {
				return m.Role == "user" && strings.Contains(m.Content, "Produce a result") && strings.Contains(m.Content, "Write the agreed result")
			}) {
				t.Fatal("implementation turn missing the user's goal or reviewed plan")
			}
			data, err := os.ReadFile(filepath.Join(loop.WorkspaceRoot, "result.txt"))
			if applyAllowed && (err != nil || string(data) != "done") {
				t.Fatalf("approved implementation result = %q, %v", data, err)
			}
			if !applyAllowed && !os.IsNotExist(err) {
				t.Fatalf("a denied write reached the workspace: %v", err)
			}
		})
	}
}

func TestHeadlessPlanCannotApplyInterruptedDraft(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{Delta: "A complete plan", Done: true}},
		{{Delta: "A partial revision", FinishReason: "length", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, nil)
	var out bytes.Buffer
	input := strings.NewReader("{\"type\":\"user\",\"text\":\"/plan Update docs\"}\n{\"type\":\"user\",\"text\":\"Revise the plan\"}\n{\"type\":\"user\",\"text\":\"/plan apply\"}\n")
	if err := runHeadless(t.Context(), input, &out, loop); err != nil {
		t.Fatal(err)
	}
	if len(p.specs) != 2 || !strings.Contains(out.String(), `"status":"incomplete"`) || !strings.Contains(out.String(), "draft a complete plan") {
		t.Fatalf("interrupted draft was not rejected:\n%s", &out)
	}
}

func (p *headlessScriptProvider) Name() string { return "headless-script" }

func (p *headlessScriptProvider) Models(context.Context) ([]string, error) {
	return []string{"test-model"}, nil
}

func (p *headlessScriptProvider) Stream(_ context.Context, _ string, history []provider.Message, specs []provider.ToolSpec) (<-chan provider.StreamChunk, error) {
	p.mu.Lock()
	p.specs = append(p.specs, slices.Clone(specs))
	var systemPrompt string
	if len(history) > 0 && history[0].Role == "system" {
		systemPrompt = history[0].Content
	}
	p.systemPrompts = append(p.systemPrompts, systemPrompt)
	var chunks []provider.StreamChunk
	if len(p.scripts) > 0 {
		chunks = p.scripts[0]
		p.scripts = p.scripts[1:]
	} else {
		chunks = []provider.StreamChunk{{Delta: "done"}, {Done: true}}
	}
	p.mu.Unlock()

	ch := make(chan provider.StreamChunk, len(chunks))
	go func() {
		defer close(ch)
		for _, chunk := range chunks {
			ch <- chunk
		}
	}()
	return ch, nil
}

// headlessFakeTool records every execution so a test can prove a denied call
// never reached Execute.
type headlessFakeTool struct {
	name     string
	requires bool
	output   string

	mu   sync.Mutex
	args []json.RawMessage
}

func (f *headlessFakeTool) Spec() tools.ToolSpec {
	return tools.ToolSpec{
		Name:        f.name,
		Description: "fake " + f.name,
		Parameters:  json.RawMessage(`{"type":"object"}`),
	}
}

func (f *headlessFakeTool) Execute(_ context.Context, args json.RawMessage) (tools.Result, error) {
	f.mu.Lock()
	f.args = append(f.args, append(json.RawMessage(nil), args...))
	f.mu.Unlock()
	return tools.Result{Output: f.output}, nil
}

func (f *headlessFakeTool) RequiresApproval() bool { return f.requires }

func (f *headlessFakeTool) executedArgs() []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]json.RawMessage(nil), f.args...)
}

// newHeadlessLoop builds a real AgentLoop over a scripted provider and the
// given approval gate.
func newHeadlessLoop(t *testing.T, p provider.Provider, gate *tools.ApprovalGate, toolList ...tools.Tool) *agent.AgentLoop {
	t.Helper()

	sess := agent.NewSession("test-model")
	sess.AddMessage(provider.Message{Role: "system", Content: "system prompt"})

	providers := provider.NewRegistry()
	providers.Register(p)

	toolReg := tools.NewRegistry()
	for _, tool := range toolList {
		if err := toolReg.Register(tool); err != nil {
			t.Fatalf("register tool %s: %v", tool.Spec().Name, err)
		}
	}
	if gate == nil {
		gate = tools.NewApprovalGate()
	}

	loop := agent.NewAgentLoop(providers, sess, toolReg, gate)
	loop.WorkspaceRoot = t.TempDir()
	return loop
}

// decodeHeadlessRecords parses stdout as strict JSONL: anything that is not
// one JSON object per line is a protocol violation.
func decodeHeadlessRecords(t *testing.T, raw string) []map[string]any {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	records := make([]map[string]any, 0, len(lines))
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("stdout line %d is not JSON: %v (%q)", i+1, err, line)
		}
		records = append(records, rec)
	}
	return records
}

func countRecords(records []map[string]any, kind string) int {
	n := 0
	for _, rec := range records {
		if rec["type"] == kind {
			n++
		}
	}
	return n
}

// A headless turn streams protocol records only: delta and turn_done, with no
// banner or prompt text mixed into stdout.
func TestRunHeadlessStreamsProtocolOnly(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{{
		{Delta: "hello "},
		{Delta: "world"},
		{Done: true},
	}}}
	loop := newHeadlessLoop(t, p, nil)

	input := strings.Join([]string{
		`{"type":"user","text":"hi"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	raw := out.String()
	if strings.Contains(raw, "Perrin — AI Agent Harness") || strings.Contains(raw, "> ") {
		t.Fatalf("stdout contains human UI text: %q", raw)
	}

	records := decodeHeadlessRecords(t, raw)
	if got := countRecords(records, "delta"); got != 2 {
		t.Errorf("expected 2 delta records, got %d (%q)", got, raw)
	}
	if got := countRecords(records, "turn_done"); got != 1 {
		t.Errorf("expected 1 turn_done record, got %d (%q)", got, raw)
	}

	var text strings.Builder
	for _, rec := range records {
		if rec["type"] == "delta" {
			text.WriteString(rec["text"].(string))
		}
	}
	if text.String() != "hello world" {
		t.Errorf("delta text = %q, want %q", text.String(), "hello world")
	}
}

// EOF without an explicit exit record is a clean shutdown.
func TestRunHeadlessEOFEndsCleanly(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(""), &out, loop); err != nil {
		t.Fatalf("EOF must end cleanly, got %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output for empty input, got %q", out.String())
	}
}

// Slash commands are turns too: their output is a notice and the turn still
// closes with turn_done, without any provider call.
func TestRunHeadlessSlashCommandEmitsNoticeAndTurnDone(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)

	input := strings.Join([]string{
		`{"type":"user","text":"/help"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	records := decodeHeadlessRecords(t, out.String())
	if got := countRecords(records, "notice"); got != 1 {
		t.Errorf("expected one notice record, got %d (%q)", got, out.String())
	}
	if got := countRecords(records, "turn_done"); got != 1 {
		t.Errorf("expected one turn_done record, got %d (%q)", got, out.String())
	}
}

// An unknown request type is a protocol error: the driver gets an error record
// and a non-zero exit.
func TestRunHeadlessUnknownInputTypeFails(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)

	var out bytes.Buffer
	err := runHeadless(context.Background(), strings.NewReader(`{"type":"bogus"}`+"\n"), &out, loop)
	if err == nil {
		t.Fatal("unknown input type must return an error so the process exits non-zero")
	}

	records := decodeHeadlessRecords(t, out.String())
	if got := countRecords(records, "error"); got != 1 {
		t.Fatalf("expected one error record, got %d (%q)", got, out.String())
	}
	if !strings.Contains(records[0]["text"].(string), "unknown input type") {
		t.Errorf("unexpected error text: %q", records[0]["text"])
	}
}

func TestRunHeadlessInvalidInputJSONFails(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader("{not json}\n"), &out, loop); err == nil {
		t.Fatal("malformed request JSON must return an error")
	}
	if got := countRecords(decodeHeadlessRecords(t, out.String()), "error"); got != 1 {
		t.Errorf("expected one error record, got %d", got)
	}
}

// The policy allowlist decides what runs: an allowlisted tool executes, a
// mutating tool outside the allowlist is denied before Execute.
func TestRunHeadlessPolicyDeniesNonAllowlistedTool(t *testing.T) {
	read := &headlessFakeTool{name: "file_read", requires: true, output: "file body"}
	mutate := &headlessFakeTool{name: "file_write", requires: true, output: "written"}

	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{
			{ID: "c1", Name: "file_read", Args: json.RawMessage(`{"path":"a.txt"}`)},
			{ID: "c2", Name: "file_write", Args: json.RawMessage(`{"path":"a.txt"}`)},
		}}},
		{{Delta: "done"}, {Done: true}},
	}}

	policy := headlessPolicy{AutoApprove: []string{"file_read"}}
	loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(policy), read, mutate)

	input := strings.Join([]string{
		`{"type":"user","text":"read then write"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	if got := len(read.executedArgs()); got != 1 {
		t.Errorf("allowlisted read-only tool ran %d times, want 1", got)
	} else if string(read.executedArgs()[0]) != `{"path":"a.txt"}` {
		t.Errorf("read tool executed with args %s", read.executedArgs()[0])
	}
	if got := len(mutate.executedArgs()); got != 0 {
		t.Errorf("non-allowlisted mutating tool executed %d times, want 0", got)
	}

	// The denial is recorded as the tool's result, so the model can see it.
	var denied bool
	for _, msg := range loop.Session.History() {
		if msg.Role == "tool" && strings.Contains(msg.Content, "denied") {
			denied = true
		}
	}
	if !denied {
		t.Error("denial result was not recorded in history")
	}
}

func TestRunHeadlessHidesExplicitlyDeniedTools(t *testing.T) {
	read := &headlessFakeTool{name: "file_read", requires: true, output: "file body"}
	write := &headlessFakeTool{name: "file_write", requires: true}
	symbol := &headlessFakeTool{name: "go_symbol"}
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{
			{ID: "go", Name: "go_symbol", Args: json.RawMessage(`{}`)},
			{ID: "read", Name: "file_read", Args: json.RawMessage(`{"path":"a.go"}`)},
		}}},
	}}
	policy := headlessPolicy{AutoApprove: []string{"file_read", "go_symbol"}, Deny: []string{"go_symbol"}}
	loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(policy), read, write, symbol)

	var out bytes.Buffer
	if err := runHeadless(t.Context(), strings.NewReader(`{"type":"user","text":"read the file"}`+"\n"), &out, loop); err != nil {
		t.Fatal(err)
	}
	if len(p.specs) != 2 {
		t.Fatalf("got %d provider requests, want 2", len(p.specs))
	}
	for i, specs := range p.specs {
		names := make([]string, 0, len(specs))
		for _, spec := range specs {
			names = append(names, spec.Name)
		}
		if !slices.Equal(names, []string{"file_read", "file_write"}) {
			t.Errorf("request %d advertised %v", i+1, names)
		}
	}
	if len(read.executedArgs()) != 1 || len(symbol.executedArgs()) != 0 {
		t.Fatal("execution gate did not enforce headless policy")
	}
	for _, record := range decodeHeadlessRecords(t, out.String()) {
		if record["type"] == "tool_result" && record["tool"] == "go_symbol" &&
			record["is_error"] == true && strings.Contains(record["text"].(string), "denied by permissions configuration") {
			return
		}
	}
	t.Fatal("provider-requested denied tool did not receive the permission error")
}

type headlessDeadlineProvider struct {
	requests    int
	stallFinal  bool
	secondCtx   context.Context
	finalTools  []provider.ToolSpec
	finalPrompt string
}

func (p *headlessDeadlineProvider) Name() string { return "deadline-fixture" }
func (p *headlessDeadlineProvider) Models(context.Context) ([]string, error) {
	return []string{"fixture"}, nil
}

func (p *headlessDeadlineProvider) Stream(ctx context.Context, _ string, history []provider.Message, specs []provider.ToolSpec) (<-chan provider.StreamChunk, error) {
	p.requests++
	ch := make(chan provider.StreamChunk, 1)
	switch p.requests {
	case 1:
		ch <- provider.StreamChunk{ToolCalls: []provider.ToolCall{{
			ID: "patch", Name: "file_patch", Args: json.RawMessage(`{"path":"note.txt","find":"before","replace":"after"}`),
		}}}
	case 2:
		p.secondCtx = ctx
		return ch, nil // No more chunks arrive, even as the caller's context expires.
	case 3:
		p.finalTools = specs
		p.finalPrompt = history[len(history)-1].Content
		if p.stallFinal {
			return ch, nil
		}
		ch <- provider.StreamChunk{Delta: "Updated note.txt.", FinishReason: "stop"}
	default:
		ch <- provider.StreamChunk{Delta: "Next turn."}
	}
	close(ch)
	return ch, nil
}

func TestRunHeadlessDeadlineAfterPatch(t *testing.T) {
	for _, tc := range []struct {
		name, status, verification string
		stallFinal                 bool
	}{
		{"bounded summary", "completed", "passed", false},
		{"silent final provider", "timed_out", "skipped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &headlessDeadlineProvider{stallFinal: tc.stallFinal}
			gate := newHeadlessApprovalGate(headlessPolicy{AutoApprove: []string{"file_patch"}})
			loop := newHeadlessLoop(t, p, gate)
			loop.TurnTimeout = 1500 * time.Millisecond
			if !tc.stallFinal {
				loop.VerifyCommand = "echo verified"
			}
			// Earlier writes, including to the same path, do not contaminate
			// per-turn reporting or prevent seeing a new write to that path.
			path := filepath.Join(loop.WorkspaceRoot, "note.txt")
			if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
				t.Fatal(err)
			}
			loop.Session.TrackModifiedFile(path)
			loop.Session.TrackModifiedFile(filepath.Join(loop.WorkspaceRoot, "earlier.txt"))
			if err := loop.ToolRegistry.Register(&tools.FilePatchTool{
				WorkspaceRoot: loop.WorkspaceRoot,
				OnModified:    loop.Session.TrackModifiedFile,
			}); err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			input := strings.NewReader("{\"type\":\"user\",\"text\":\"Update note.txt\"}\n{\"type\":\"user\",\"text\":\"Continue\"}\n")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := runHeadless(ctx, input, &out, loop); err != nil {
				t.Fatal(err)
			}
			if p.requests != 4 || p.secondCtx == nil || p.secondCtx.Err() != context.DeadlineExceeded ||
				len(p.finalTools) != 0 || !strings.Contains(p.finalPrompt, "Time is nearly up") {
				t.Fatalf("expected a reserved tool-free summary after the stalled request, got %d requests and %d final tools", p.requests, len(p.finalTools))
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "after" {
				t.Fatalf("patch was not preserved: %q, %v", got, err)
			}
			var terminal []map[string]any
			for _, record := range decodeHeadlessRecords(t, out.String()) {
				if record["type"] == "turn_done" {
					terminal = append(terminal, record)
				}
			}
			if len(terminal) != 2 || terminal[0]["status"] != tc.status || terminal[1]["status"] != "completed" {
				t.Fatalf("wrong terminal frames: %+v", terminal)
			}
			progress, ok := terminal[0]["progress"].(map[string]any)
			if !ok || progress["verification_status"] != tc.verification ||
				!slices.Equal(anyStrings(progress["modified_files"]), []string{"note.txt"}) || terminal[0]["metrics"] == nil {
				t.Fatalf("expected patch and verification status: %+v", terminal[0])
			}
			progress, ok = terminal[1]["progress"].(map[string]any)
			if !ok || len(anyStrings(progress["modified_files"])) != 0 || progress["verification_status"] != "skipped" {
				t.Fatalf("unexpected progress in the next turn: %+v", terminal[1])
			}
		})
	}
}

func anyStrings(value any) []string {
	var result []string
	rows, _ := value.([]any)
	for _, row := range rows {
		s, _ := row.(string)
		result = append(result, s)
	}
	return result
}

// A tool omitted from the policy never prompts: headless has no human, so the
// gate hook itself must deny.
func TestHeadlessApprovalGateNeverPrompts(t *testing.T) {
	gate := newHeadlessApprovalGate(headlessPolicy{})

	if gate.IsAutoApproved("file_write") {
		t.Error("empty policy must not auto-approve anything")
	}
	choice, err := gate.OnPresentChoice("file_write", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatalf("OnPresentChoice returned error: %v", err)
	}
	if choice != tools.ApprovalDeny {
		t.Errorf("OnPresentChoice = %v, want ApprovalDeny", choice)
	}

	// Deny wins even when the same tool is allowlisted.
	both := newHeadlessApprovalGate(headlessPolicy{
		AutoApprove: []string{"shell_exec"},
		Deny:        []string{"shell_exec"},
	})
	tool := &headlessFakeTool{name: "shell_exec", requires: true}
	execute, err := both.Prepare(context.Background(), tool, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Prepare returned error: %v", err)
	}
	result, err := execute(context.Background())
	if err != nil {
		t.Fatalf("denied execution returned error: %v", err)
	}
	if !strings.Contains(result.Error, "denied") {
		t.Errorf("denial result = %+v", result)
	}
	if got := len(tool.executedArgs()); got != 0 {
		t.Errorf("denied tool executed %d times, want 0", got)
	}
}

func TestLoadHeadlessPolicy(t *testing.T) {
	dir := t.TempDir()

	valid := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(valid, []byte(`{"auto_approve":["file_read","code_search"],"deny":["shell_exec"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := loadHeadlessPolicy(valid)
	if err != nil {
		t.Fatalf("valid policy failed: %v", err)
	}
	if len(policy.AutoApprove) != 2 || policy.AutoApprove[0] != "file_read" {
		t.Errorf("auto_approve = %v", policy.AutoApprove)
	}
	if len(policy.Deny) != 1 || policy.Deny[0] != "shell_exec" {
		t.Errorf("deny = %v", policy.Deny)
	}

	if empty, err := loadHeadlessPolicy(""); err != nil || len(empty.AutoApprove) != 0 {
		t.Errorf("empty path must mean deny-all, got %+v, %v", empty, err)
	}

	blank := filepath.Join(dir, "blank.json")
	if err := os.WriteFile(blank, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if blankPolicy, err := loadHeadlessPolicy(blank); err != nil || len(blankPolicy.Deny) != 0 {
		t.Errorf("blank policy file must mean deny-all, got %+v, %v", blankPolicy, err)
	}

	invalid := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{"auto_approve":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHeadlessPolicy(invalid); err == nil {
		t.Error("malformed policy must be a startup error")
	}

	if _, err := loadHeadlessPolicy(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("missing policy file must be a startup error")
	}
}

// turn_done carries the turn's metrics: additive, so a driver that ignores the
// object still sees the same record type and every older field.
func TestRunHeadlessTurnDoneCarriesMetrics(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{
			{Delta: "hello"},
			{Usage: &provider.Usage{PromptTokens: 900, CompletionTokens: 30}},
			{Done: true, FinishReason: "stop"},
		},
	}}
	loop := newHeadlessLoop(t, p, nil)

	input := strings.Join([]string{
		`{"type":"user","text":"hi"}`,
		`{"type":"user","text":"again"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	records := decodeHeadlessRecords(t, out.String())
	var turnDone []map[string]any
	for _, rec := range records {
		if rec["type"] == "turn_done" {
			turnDone = append(turnDone, rec)
		}
	}
	if len(turnDone) != 2 {
		t.Fatalf("expected 2 turn_done records, got %d (%q)", len(turnDone), out.String())
	}

	metrics, ok := turnDone[0]["metrics"].(map[string]any)
	if !ok {
		t.Fatalf("turn_done has no metrics object: %#v", turnDone[0])
	}
	if got := metrics["prompt_tokens"]; got != float64(900) {
		t.Errorf("prompt_tokens = %v, want the provider's 900", got)
	}
	if got := metrics["completion_tokens"]; got != float64(30) {
		t.Errorf("completion_tokens = %v, want the provider's 30", got)
	}
	if got := metrics["provider_reported"]; got != true {
		t.Errorf("provider_reported = %v, want true", got)
	}
	if got := metrics["context_tokens"]; got != float64(930) {
		t.Errorf("context_tokens = %v, want prompt+completion 930", got)
	}
	if got, ok := metrics["context_budget"].(float64); !ok || got <= 0 {
		t.Errorf("context_budget = %v, want a resolved budget", metrics["context_budget"])
	}
	if _, ok := metrics["elapsed_ms"].(float64); !ok {
		t.Errorf("elapsed_ms missing or not a number: %#v", metrics["elapsed_ms"])
	}
	if got := metrics["tool_calls"]; got != float64(0) {
		t.Errorf("tool_calls = %v, want 0", got)
	}
	if got := metrics["retries"]; got != float64(0) {
		t.Errorf("retries = %v, want 0", got)
	}

	// The second turn reported no usage: estimates are used and the flag says so.
	second, ok := turnDone[1]["metrics"].(map[string]any)
	if !ok {
		t.Fatalf("second turn_done has no metrics object: %#v", turnDone[1])
	}
	if got := second["provider_reported"]; got != false {
		t.Errorf("provider_reported = %v for a turn without usage, want false", got)
	}
	if got, ok := second["completion_tokens"].(float64); !ok || got < 1 {
		t.Errorf("completion_tokens = %v, want a positive estimate", second["completion_tokens"])
	}
}

// Streamed tool arguments surface as an additive tool_delta frame; the
// complete tool_start record is unchanged.
func TestRunHeadlessEmitsToolDeltaFrame(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{{
		{ToolCallDelta: &provider.ToolCallDelta{Index: 0, ID: "call_1", Name: "probe", ArgsDelta: `{"a":`}},
		{ToolCallDelta: &provider.ToolCallDelta{Index: 0, ID: "call_1", Name: "probe", ArgsDelta: `1}`}},
		{ToolCalls: []provider.ToolCall{{ID: "call_1", Name: "probe", Args: json.RawMessage(`{"a":1}`)}}},
		{Done: true},
	}}}
	tool := &headlessFakeTool{name: "probe", output: "ok"}
	loop := newHeadlessLoop(t, p, nil, tool)

	input := strings.Join([]string{
		`{"type":"user","text":"go"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	records := decodeHeadlessRecords(t, out.String())
	var deltas []map[string]any
	for _, rec := range records {
		if rec["type"] == "tool_delta" {
			deltas = append(deltas, rec)
		}
	}
	if len(deltas) != 2 {
		t.Fatalf("expected 2 tool_delta records, got %d (%q)", len(deltas), out.String())
	}
	if deltas[0]["tool_call_id"] != "call_1" {
		t.Errorf("tool_call_id = %v", deltas[0]["tool_call_id"])
	}
	if deltas[0]["name"] != "probe" {
		t.Errorf("name = %v", deltas[0]["name"])
	}
	if deltas[0]["args_so_far"] != `{"a":` {
		t.Errorf("first args_so_far = %v", deltas[0]["args_so_far"])
	}
	if deltas[1]["args_so_far"] != `{"a":1}` {
		t.Errorf("accumulated args_so_far = %v", deltas[1]["args_so_far"])
	}
	if got := countRecords(records, "tool_start"); got != 1 {
		t.Errorf("tool_start count = %d, want 1", got)
	}
}

// A steer with no turn running is a notice, not a protocol error.
func TestRunHeadlessSteerWithoutTurnIsNotice(t *testing.T) {
	p := &headlessScriptProvider{}
	loop := newHeadlessLoop(t, p, nil)

	input := strings.Join([]string{
		`{"type":"steer","text":"focus"}`,
		`{"type":"exit"}`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := runHeadless(context.Background(), strings.NewReader(input), &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}

	records := decodeHeadlessRecords(t, out.String())
	if got := countRecords(records, "error"); got != 0 {
		t.Errorf("idle steer produced %d error records", got)
	}
	var notice string
	for _, rec := range records {
		if rec["type"] == "notice" {
			notice, _ = rec["text"].(string)
		}
	}
	if notice != headlessSteerIdleNotice {
		t.Errorf("notice = %q, want %q", notice, headlessSteerIdleNotice)
	}
}

// headlessBlockingProvider holds its first round open so a steer record can be
// read and queued while the turn is genuinely running.
type headlessBlockingProvider struct {
	started chan struct{}
	release chan struct{}

	mu        sync.Mutex
	round     int
	histories [][]provider.Message
}

func (p *headlessBlockingProvider) Name() string { return "headless-blocking" }

func (p *headlessBlockingProvider) Models(context.Context) ([]string, error) {
	return []string{"test-model"}, nil
}

func (p *headlessBlockingProvider) Stream(_ context.Context, _ string, history []provider.Message, _ []provider.ToolSpec) (<-chan provider.StreamChunk, error) {
	p.mu.Lock()
	p.round++
	round := p.round
	p.histories = append(p.histories, append([]provider.Message(nil), history...))
	p.mu.Unlock()

	ch := make(chan provider.StreamChunk, 4)
	if round == 1 {
		close(p.started)
		<-p.release
		ch <- provider.StreamChunk{ToolCalls: []provider.ToolCall{{ID: "c1", Name: "probe"}}}
	} else {
		ch <- provider.StreamChunk{Delta: "done"}
		ch <- provider.StreamChunk{Done: true}
	}
	close(ch)
	return ch, nil
}

// A steer record accepted mid-turn is applied at the next round boundary and
// reported as the standard notice frame.
func TestRunHeadlessSteerAppliesMidTurn(t *testing.T) {
	p := &headlessBlockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	tool := &headlessFakeTool{name: "probe", output: "ok"}
	loop := newHeadlessLoop(t, p, nil, tool)

	pr, pw := io.Pipe()
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		_, _ = pw.Write([]byte(`{"type":"user","text":"start"}` + "\n"))
		<-p.started
		_, _ = pw.Write([]byte(`{"type":"steer","text":"focus on tests"}` + "\n"))
		// Wait until the input loop has queued the steer before releasing
		// round 1, so round 2 is guaranteed to drain it (otherwise the steer
		// races the turn's round-2 drain under -race).
		deadline := time.Now().Add(2 * time.Second)
		for loop.PendingSteering() == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		close(p.release)
		_, _ = pw.Write([]byte(`{"type":"exit"}` + "\n"))
		_ = pw.Close()
	}()

	var out bytes.Buffer
	if err := runHeadless(context.Background(), pr, &out, loop); err != nil {
		t.Fatalf("runHeadless returned error: %v", err)
	}
	<-writerDone

	records := decodeHeadlessRecords(t, out.String())
	var steered bool
	for _, rec := range records {
		if rec["type"] == "notice" && rec["text"] == agent.SteeringNotice {
			steered = true
		}
	}
	if !steered {
		t.Errorf("missing steering notice in %q", out.String())
	}

	found := false
	for _, msg := range loop.Session.History() {
		if msg.Role == "user" && msg.Content == "[steering] focus on tests" {
			found = true
		}
	}
	if !found {
		t.Errorf("steering never reached history: %+v", loop.Session.History())
	}
	p.mu.Lock()
	rounds := p.round
	p.mu.Unlock()
	if rounds != 2 {
		t.Errorf("provider rounds = %d, want 2", rounds)
	}
}
