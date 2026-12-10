package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mevarx/Perrin/internal/provider"
)

var ErrTurnRequestBudget = errors.New("turn provider request budget exhausted")

type turnBudget struct {
	limit    int
	used     int
	hints    bool
	deadline time.Time
	last     budgetThresholds
	snapshot string
}

type budgetThresholds struct {
	time     int
	requests int
	context  int
}

func (b *turnBudget) beginRequest(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.limit > 0 {
		if b.used >= b.limit {
			return ErrTurnRequestBudget
		}
		b.used++
	}
	return nil
}

func budgetThreshold(remaining, total float64) int {
	switch {
	case remaining <= total/10:
		return 4
	case remaining <= total/4:
		return 3
	case remaining <= total/2:
		return 2
	case remaining <= total*3/4:
		return 1
	default:
		return 0
	}
}

func (b *turnBudget) requestHistory(history []provider.Message, start, now time.Time, cm *ContextManager) []provider.Message {
	if !b.hints {
		return history
	}
	var thresholds budgetThresholds
	parts := []string{fmt.Sprintf("elapsed %ds", int(now.Sub(start)/time.Second))}
	if !b.deadline.IsZero() {
		remaining := max(0, b.deadline.Sub(now))
		thresholds.time = budgetThreshold(float64(remaining), float64(b.deadline.Sub(start)))
		parts = append(parts, fmt.Sprintf("%ds until the hard deadline", int(remaining/time.Second)))
	}
	if b.limit > 0 {
		remaining := b.limit - b.used
		thresholds.requests = budgetThreshold(float64(remaining), float64(b.limit))
		if remaining <= 3 {
			thresholds.requests = 8 - remaining
		}
		parts = append(parts, fmt.Sprintf("%d of %d provider requests left, including this request", remaining, b.limit))
	}
	if cm != nil && cm.MaxTokens > 0 {
		remaining := max(0, cm.MaxTokens-cm.estimateHistoryTokens(history))
		thresholds.context = budgetThreshold(float64(remaining), float64(cm.MaxTokens))
		parts = append(parts, fmt.Sprintf("estimated history headroom %d of %d tokens", remaining, cm.MaxTokens))
	}
	if b.snapshot == "" || b.last != thresholds {
		b.last = thresholds
		b.snapshot = "[Perrin turn budget when last updated: " + strings.Join(parts, ", ") + ".]"
	}
	return append(slices.Clone(history), provider.Message{Role: "user", Content: b.snapshot})
}

// Compaction shares the turn's request budget. Keep the final available request
// for the agent and allow the existing local compaction fallback instead.
type compactionBudgetProvider struct {
	provider.Provider
	budget *turnBudget
}

func (p compactionBudgetProvider) Stream(ctx context.Context, model string, history []provider.Message, tools []provider.ToolSpec) (<-chan provider.StreamChunk, error) {
	if p.budget.limit-p.budget.used <= 1 {
		return nil, errors.New("automatic summarization requires a spare provider request")
	}
	if err := p.budget.beginRequest(ctx); err != nil {
		return nil, err
	}
	return p.Provider.Stream(ctx, model, history, tools)
}
