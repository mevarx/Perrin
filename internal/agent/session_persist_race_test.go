package agent

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mevarx/Perrin/internal/provider"
	"github.com/mevarx/Perrin/internal/session"
)

func TestSessionClearDropsPendingDebouncedMessages(t *testing.T) {
	st, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	if _, err := st.CreateSession("s1", "Session 1", "mock", "m"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	sess := NewSessionWithStore("s1", "mock", "m", st)
	sess.AddMessage(provider.Message{Role: "user", Content: "before clear"})
	// Clear within the 33ms debounce window before persistTimer fires.
	sess.Clear()

	// Wait past persistDebounce and explicitly flush any remaining queue.
	time.Sleep(persistDebounce + 30*time.Millisecond)
	sess.FlushMessages()

	rec, err := st.GetSession("s1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if len(rec.Messages) != 0 {
		t.Fatalf("cleared session resurrected %d message(s) in SQLite: %+v", len(rec.Messages), rec.Messages)
	}
}

func TestSessionSetIDDoesNotLeakDebouncedMessagesAcrossSessions(t *testing.T) {
	st, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	if _, err := st.CreateSession("s1", "Session 1", "mock", "m"); err != nil {
		t.Fatalf("CreateSession s1: %v", err)
	}
	if _, err := st.CreateSession("s2", "Session 2", "mock", "m"); err != nil {
		t.Fatalf("CreateSession s2: %v", err)
	}

	sess := NewSessionWithStore("s1", "mock", "m", st)
	sess.AddMessage(provider.Message{Role: "user", Content: "belongs to s1"})
	// Switch session ID while the debounced write for s1 is still queued.
	sess.SetID("s2")

	time.Sleep(persistDebounce + 30*time.Millisecond)
	sess.FlushMessages()

	rec1, err := st.GetSession("s1")
	if err != nil {
		t.Fatalf("GetSession s1: %v", err)
	}
	rec2, err := st.GetSession("s2")
	if err != nil {
		t.Fatalf("GetSession s2: %v", err)
	}
	if len(rec1.Messages) != 1 || rec1.Messages[0].Content != "belongs to s1" {
		t.Fatalf("s1 messages = %+v, want [belongs to s1]", rec1.Messages)
	}
	if len(rec2.Messages) != 0 {
		t.Fatalf("s2 leaked %d message(s) from s1: %+v", len(rec2.Messages), rec2.Messages)
	}
}

func TestSessionClearSerializesWithInFlightFlush(t *testing.T) {
	st, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	if _, err := st.CreateSession("s1", "Session 1", "mock", "m"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	sess := NewSessionWithStore("s1", "mock", "m", st)
	for round := 0; round < 10; round++ {
		for i := 0; i < 8; i++ {
			sess.AddMessage(provider.Message{Role: "user", Content: "pre-clear"})
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			sess.FlushMessages()
		}()
		sess.Clear()
		<-done
		sess.FlushMessages()

		rec, err := st.GetSession("s1")
		if err != nil {
			t.Fatalf("round %d GetSession: %v", round, err)
		}
		if len(rec.Messages) != 0 {
			t.Fatalf("round %d: Clear raced with in-flight FlushMessages and left %d message(s) in SQLite", round, len(rec.Messages))
		}
	}
}
