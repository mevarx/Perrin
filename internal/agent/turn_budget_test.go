package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mevarx/Perrin/internal/provider"
)

func TestBudgetSnapshotRefreshesAtThresholdsWithoutChangingHistory(t *testing.T) {
	start := time.Unix(0, 0)
	budget := turnBudget{hints: true, limit: 6, deadline: start.Add(time.Minute)}
	history := []provider.Message{{Role: "system", Content: "stable prefix"}, {Role: "user", Content: "actual task"}}
	cm := NewContextManager(4096)
	first := budget.requestHistory(history, start, start, cm)
	if first[0].Content != "stable prefix" || first[1].Content != "actual task" {
		t.Fatalf("snapshot modified the existing prompt: %+v", first)
	}
	for _, part := range []string{"elapsed 0s", "60s until the hard deadline", "6 of 6 provider requests left", "estimated history headroom"} {
		if !strings.Contains(first[2].Content, part) {
			t.Errorf("first snapshot %q lacks %q", first[2].Content, part)
		}
	}
	stable := budget.requestHistory(history, start, start.Add(4*time.Second), cm)
	if stable[2].Content != first[2].Content {
		t.Fatalf("snapshot changed before crossing a threshold: %q", stable[2].Content)
	}
	for range 4 {
		if err := budget.beginRequest(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	updated := budget.requestHistory(history, start, start.Add(45*time.Second), cm)
	if !strings.Contains(updated[2].Content, "2 of 6 provider requests left") ||
		!strings.Contains(updated[2].Content, "15s until the hard deadline") || len(history) != 2 {
		t.Fatalf("unexpected updated request: %+v", updated)
	}
}

func TestCompactionLeavesTheLastRequestForTheAgent(t *testing.T) {
	budget := turnBudget{limit: 2}
	p := &verifyProvider{}
	compact := compactionBudgetProvider{Provider: p, budget: &budget}
	stream, err := compact.Stream(t.Context(), "model", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range stream {
	}
	if _, err := compact.Stream(t.Context(), "model", nil, nil); !errors.Is(err, ErrTurnRequestBudget) {
		t.Fatalf("compaction received the last request: %v", err)
	}
	if budget.used != 1 || p.callCount() != 1 {
		t.Fatalf("compaction requests = %d, counted %d", p.callCount(), budget.used)
	}
	if err := budget.beginRequest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := budget.beginRequest(t.Context()); !errors.Is(err, ErrTurnRequestBudget) {
		t.Fatalf("request cap allowed a third call: %v", err)
	}
}

func TestAdaptiveFinalReserveStaysInsideTheTurnDeadline(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		budget, prefill, generation, want time.Duration
	}{
		{"fast", 180 * time.Second, time.Second, 0, 5 * time.Second},
		{"observed rate", 180 * time.Second, 8 * time.Second, 20 * time.Second, 30 * time.Second},
		{"maximum", 180 * time.Second, time.Minute, time.Minute, time.Minute},
		{"short hard limit", 12 * time.Second, time.Minute, time.Minute, 6 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := estimateFinalReserve(tc.budget, tc.prefill, tc.generation, 96); got != tc.want {
				t.Fatalf("reserve = %s, want %s", got, tc.want)
			}
		})
	}
}
