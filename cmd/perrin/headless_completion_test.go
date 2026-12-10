package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mevarx/Perrin/internal/agent"
	"github.com/mevarx/Perrin/internal/provider"
	"github.com/mevarx/Perrin/internal/tools"
)

func TestHeadlessCompletionVerificationRepairsAndChecksFreshState(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{{ID: "edit", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"wrong\n"}`)}}}},
		{{Delta: "Premature completion", Done: true}},
		{{ToolCalls: []provider.ToolCall{{ID: "repair", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"ready\r\n"}`)}}}},
		{{Delta: "The corrected result is ready", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(headlessPolicy{AutoApprove: []string{"file_write"}}))
	loop.VerifyOnCompletion = true
	loop.MaxTurnRequests = 4
	loop.VerifyCommand = `if ! grep -q '^ready' result.txt; then echo 'result.txt:2:1: expected ready'; exit 1; fi`
	if runtime.GOOS == "windows" {
		loop.VerifyCommand = `findstr /b /l ready result.txt >nul || (echo result.txt:2:1: expected ready & exit /b 1)`
	}
	if err := loop.ToolRegistry.Register(&tools.FileWriteTool{WorkspaceRoot: loop.WorkspaceRoot, OnModified: loop.Session.TrackModifiedFile}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	input := strings.NewReader("{\"type\":\"user\",\"text\":\"Write the result\"}\n")
	if err := runHeadless(t.Context(), input, &out, loop); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Premature completion") || !strings.Contains(out.String(), "The corrected result is ready") {
		t.Fatalf("unexpected visible response:\n%s", &out)
	}
	var checks []*agent.VerificationEvidence
	var terminal headlessRecord
	for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
		var frame headlessRecord
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Verification != nil {
			checks = append(checks, frame.Verification)
		}
		if frame.Type == "turn_done" {
			terminal = frame
		}
	}
	if len(checks) != 2 || checks[0].Status != agent.VerifyFailed || checks[1].Status != agent.VerifyPassed {
		t.Fatalf("verification results:\n%s", &out)
	}
	if len(checks[0].Diagnostics) != 1 || checks[0].Diagnostics[0].Line != 2 || checks[0].WorkspaceRevision == "" || checks[0].WorkspaceRevision == checks[1].WorkspaceRevision {
		t.Fatalf("verification lacked a location or a fresh workspace revision:\n%s", &out)
	}
	if terminal.Status != "completed" || terminal.Progress == nil || terminal.Progress.Verification == nil || terminal.Progress.Verification.WorkspaceRevision != checks[1].WorkspaceRevision {
		t.Fatalf("terminal evidence mismatch:\n%s", &out)
	}
	data, err := os.ReadFile(filepath.Join(loop.WorkspaceRoot, "result.txt"))
	if err != nil || string(data) != "ready\r\n" {
		t.Fatalf("repaired result %q, %v", data, err)
	}
}

func TestHeadlessCompletionRejectsVerificationThatChangesWorkspace(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{{ID: "edit", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"before"}`)}}}},
		{{Delta: "done", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(headlessPolicy{AutoApprove: []string{"file_write"}}))
	loop.VerifyOnCompletion = true
	loop.VerifyCommand = "echo changed > result.txt"
	if err := loop.ToolRegistry.Register(&tools.FileWriteTool{WorkspaceRoot: loop.WorkspaceRoot}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runHeadless(t.Context(), strings.NewReader("{\"type\":\"user\",\"text\":\"Write the result\"}\n"), &out, loop); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"status":"stale"`) || !strings.Contains(out.String(), `"status":"incomplete"`) || len(p.specs) != 2 {
		t.Fatalf("stale verification allowed completion:\n%s", &out)
	}
}

func TestHeadlessCompletionOffersOneRepair(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{{ID: "edit", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"first"}`)}}}},
		{{Delta: "First proposal", Done: true}},
		{{ToolCalls: []provider.ToolCall{{ID: "repair", Name: "file_write", Args: json.RawMessage(`{"path":"result.txt","content":"second"}`)}}}},
		{{Delta: "Second proposal", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, newHeadlessApprovalGate(headlessPolicy{AutoApprove: []string{"file_write"}}))
	loop.VerifyOnCompletion = true
	loop.VerifyCommand = "exit 7"
	if err := loop.ToolRegistry.Register(&tools.FileWriteTool{WorkspaceRoot: loop.WorkspaceRoot}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runHeadless(t.Context(), strings.NewReader("{\"type\":\"user\",\"text\":\"Write the result\"}\n"), &out, loop); err != nil {
		t.Fatal(err)
	}
	if len(p.specs) != 4 || !strings.Contains(out.String(), `"status":"incomplete"`) || strings.Contains(out.String(), "Second proposal") {
		t.Fatalf("failed repair did not stop the turn:\n%s", &out)
	}
}

func TestHeadlessBlockerSettlesOnlyTheCurrentTurn(t *testing.T) {
	p := &headlessScriptProvider{scripts: [][]provider.StreamChunk{
		{{ToolCalls: []provider.ToolCall{{ID: "report", Name: "report_blocker", Args: json.RawMessage(`{"kind":"missing_input","summary":"catalog.csv is missing","next_action":"Provide the approved catalog.csv"}`)}}}},
		{{Delta: "Next turn answered", Done: true}},
	}}
	loop := newHeadlessLoop(t, p, nil)
	loop.StructuredBlockers = true
	if err := loop.ToolRegistry.Register(&tools.ReportBlockerTool{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	input := strings.NewReader("{\"type\":\"user\",\"text\":\"Read the catalog\"}\n{\"type\":\"user\",\"text\":\"Independent request\"}\n")
	if err := runHeadless(t.Context(), input, &out, loop); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"status":"blocked"`, `"blocker":{"kind":"missing_input"`, "Provide the approved catalog.csv", "Next turn answered"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in transcript:\n%s", want, &out)
		}
	}
	if len(p.specs) != 2 || strings.Count(out.String(), `"blocker"`) != 1 {
		t.Fatalf("blocker triggered another request or leaked into the next turn:\n%s", &out)
	}
}
