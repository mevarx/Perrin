package tools

import (
	"context"
	"encoding/json"
	"strings"
)

type BlockerReport struct {
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	NextAction string `json:"next_action"`
}

// ReportBlockerTool reports a missing prerequisite without changing the workspace.
type ReportBlockerTool struct{}

func (*ReportBlockerTool) Spec() ToolSpec {
	return ToolSpec{
		Name:        "report_blocker",
		Description: "End the turn when an external prerequisite prevents completion. Explain the verified blocker and what would unblock it. Call it alone.",
		Parameters: json.RawMessage(`{
			"type":"object","required":["kind","summary","next_action"],"additionalProperties":false,
			"properties":{
				"kind":{"type":"string","enum":["missing_input","permission","dependency","external"]},
				"summary":{"type":"string","description":"The specific prerequisite that is missing"},
				"next_action":{"type":"string","description":"What would allow work to resume"}
			}
		}`),
	}
}

func (*ReportBlockerTool) RequiresApproval() bool { return false }

func (*ReportBlockerTool) ReadOnly() bool { return true }

func (*ReportBlockerTool) Execute(_ context.Context, args json.RawMessage) (Result, error) {
	var report BlockerReport
	decoder := json.NewDecoder(strings.NewReader(string(args)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil || !json.Valid(args) {
		return Result{Error: "invalid blocker report"}, nil
	}
	switch report.Kind {
	case "missing_input", "permission", "dependency", "external":
	default:
		return Result{Error: "unknown blocker kind"}, nil
	}
	report.Summary = strings.TrimSpace(report.Summary)
	report.NextAction = strings.TrimSpace(report.NextAction)
	if report.Summary == "" || report.NextAction == "" || len(report.Summary) > 1000 || len(report.NextAction) > 1000 {
		return Result{Error: "summary and next_action must each be between 1 and 1000 bytes"}, nil
	}
	report.Summary, _ = RedactToolOutput(report.Summary)
	report.NextAction, _ = RedactToolOutput(report.NextAction)
	data, err := json.Marshal(report)
	if err != nil {
		return Result{}, err
	}
	return Result{Output: "Blocked: " + report.Summary + "\nNext action: " + report.NextAction, Data: data, SkipVerification: true}, nil
}
