package agent

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/mevarx/Perrin/internal/provider"
	"github.com/mevarx/Perrin/internal/tools"
)

var (
	ErrTurnDeadline   = errors.New("turn deadline exceeded")
	ErrTurnIncomplete = errors.New("turn ended without a complete response")
	ErrTurnBlocked    = errors.New("turn blocked by an external prerequisite")
)

// TurnProgress describes acknowledged file changes and the latest applicable
// automatic verification. A passing command is evidence about the checks it ran.
type TurnProgress struct {
	ModifiedFiles      []string              `json:"modified_files"`
	VerificationStatus VerificationStatus    `json:"verification_status"`
	Verification       *VerificationEvidence `json:"verification,omitempty"`
	Blocker            *tools.BlockerReport  `json:"blocker,omitempty"`
}

const deadlineSummary = "Time is nearly up. In at most two short sentences, describe the changes already made and what remains unverified or incomplete. Finish now without calling tools."

func (a *AgentLoop) startTurnDeadline(ctx context.Context, m *turnMetrics) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeoutCause(ctx, a.TurnTimeout, ErrTurnDeadline)
	deadline, _ := ctx.Deadline()
	m.finalizeAt = deadline.Add(-min(time.Until(deadline)/3, time.Minute))
	return ctx, cancel
}

func (a *AgentLoop) updateFinalReserve(m *turnMetrics, started, first, finished time.Time, tokens int, content, reasoning string, calls []provider.ToolCall) {
	if tokens <= 0 {
		tokens = estimateTextTokens(content) + estimateTextTokens(reasoning)
		for _, call := range calls {
			tokens += estimateTextTokens(call.Name) + estimateTextTokens(string(call.Args))
		}
	}
	if tokens <= 0 || m.finalizeAt.IsZero() {
		return
	}
	budget := m.budget.deadline.Sub(m.started)
	reserve := estimateFinalReserve(budget, first.Sub(started), finished.Sub(first), tokens)
	m.finalizeAt = m.budget.deadline.Add(-reserve)
}

func estimateFinalReserve(budget, prefill, generation time.Duration, tokens int) time.Duration {
	const summaryTokens = 96
	minimum := min(5*time.Second, budget/3)
	maximum := min(time.Minute, budget/2)
	estimate := float64(prefill+2*time.Second) + float64(generation)*summaryTokens/float64(tokens)
	return time.Duration(min(float64(maximum), max(float64(minimum), estimate)))
}

func (a *AgentLoop) turnProgress(m *turnMetrics) *TurnProgress {
	paths := a.Session.finishTrackingTurnFiles()
	for i, path := range paths {
		if filepath.IsAbs(path) && a.WorkspaceRoot != "" {
			if relative, err := filepath.Rel(a.WorkspaceRoot, path); err == nil {
				paths[i] = filepath.ToSlash(relative)
			}
		}
	}
	slices.Sort(paths)
	return &TurnProgress{ModifiedFiles: paths, VerificationStatus: m.verification, Verification: m.finalVerification, Blocker: m.blocker}
}

func (a *AgentLoop) openDeadlineSummary(ctx context.Context, p provider.Provider, model string, history []provider.Message) (<-chan provider.StreamChunk, error) {
	if p, ok := p.(provider.FinalResponseStreamer); ok {
		return p.StreamFinal(ctx, model, history, a.toolSpecsAsProvider())
	}
	return p.Stream(ctx, model, history, nil)
}
