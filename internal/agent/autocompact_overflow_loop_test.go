package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/mevarx/Perrin/internal/provider"
)

type boundedLoopOverflowProvider struct {
	mu           sync.Mutex
	overflowLeft int
	realCalls    int
	maxCalls     int
}

func (p *boundedLoopOverflowProvider) Name() string          { return "mock" }
func (p *boundedLoopOverflowProvider) ValidateConfig() error { return nil }
func (p *boundedLoopOverflowProvider) Models(context.Context) ([]string, error) {
	return []string{"m"}, nil
}

func (p *boundedLoopOverflowProvider) Stream(_ context.Context, _ string, messages []provider.Message, tools []provider.ToolSpec) (<-chan provider.StreamChunk, error) {
	isSummary := len(messages) == 1 && messages[0].Role == "user" && strings.Contains(messages[0].Content, "Transcript:")
	p.mu.Lock()
	defer p.mu.Unlock()
	if isSummary {
		ch := make(chan provider.StreamChunk, 2)
		ch <- provider.StreamChunk{Delta: strings.Repeat("summary ", 40)}
		ch <- provider.StreamChunk{Done: true}
		close(ch)
		return ch, nil
	}
	p.realCalls++
	if p.realCalls > p.maxCalls {
		return nil, errors.New("loop breaker: openStream retried unboundedly")
	}
	if p.overflowLeft > 0 {
		p.overflowLeft--
		return nil, errors.New("maximum context length exceeded")
	}
	ch := make(chan provider.StreamChunk, 2)
	ch <- provider.StreamChunk{Delta: "ok"}
	ch <- provider.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func TestOverflowRecoveryDoesNotLoopWhenTruncationDropsTurns(t *testing.T) {
	for _, tc := range []struct {
		name        string
		autoCompact bool
	}{
		{name: "autocompact_disabled", autoCompact: false},
		{name: "autocompact_enabled", autoCompact: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &boundedLoopOverflowProvider{overflowLeft: 99, maxCalls: 8}
			sess := autoCompactSession(100, 3)

			engine := engineWith(p, sess)
			engine.Registry.RegisterContextWindow("m", 100000)
			// Positive MaxTokens causes TruncateReport(a.Session.History()) to drop turns.
			engine.ContextManager = NewContextManager(60)
			engine.ContextManager.AutoCompact = tc.autoCompact
			engine.ContextManager.KeepRecentTokens = 150

			err := engine.RunTurn(context.Background(), "go")
			if err == nil {
				t.Fatal("persistent overflow must fail the turn")
			}
			if p.realCalls > 2 {
				t.Fatalf("openStream looped on persistent overflow: made %d provider requests (want <= 2); err=%v", p.realCalls, err)
			}
		})
	}
}
