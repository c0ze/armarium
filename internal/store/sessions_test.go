package store

import (
	"context"
	"testing"
	"time"
)

func TestSessionsEndWhenThePasswordChanges(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.AddSession(ctx, "h1", time.Hour)
	// The first run after an upgrade only records the password: nobody is logged out.
	if changed, err := s.ResetSessionsIfPasswordChanged(ctx, "hashA"); err != nil || changed {
		t.Fatalf("first run: %v %v", changed, err)
	}
	if ok, _ := s.SessionValid(ctx, "h1"); !ok {
		t.Fatal("the first run must keep sessions")
	}
	if changed, _ := s.ResetSessionsIfPasswordChanged(ctx, "hashB"); !changed {
		t.Fatal("a new password must report a change")
	}
	if ok, _ := s.SessionValid(ctx, "h1"); ok {
		t.Fatal("a session survived the password change")
	}
	s.AddSession(ctx, "h2", time.Hour)
	if changed, _ := s.ResetSessionsIfPasswordChanged(ctx, "hashB"); changed {
		t.Fatal("the same password is not a change")
	}
	if ok, _ := s.SessionValid(ctx, "h2"); !ok {
		t.Fatal("a session was lost without a change")
	}
}

func TestEndSessionsKeepsTokens(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.AddSession(ctx, "h1", time.Hour)
	s.AddSession(ctx, "h2", time.Hour)
	if _, err := s.AddToken(ctx, "phone", "t1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EndSessions(ctx); err != nil || n != 2 {
		t.Fatalf("ended %d: %v", n, err)
	}
	if ok, _ := s.SessionValid(ctx, "h1"); ok {
		t.Fatal("a session survived")
	}
	if ok, _ := s.TokenValid(ctx, "t1"); !ok {
		t.Fatal("the API token was lost")
	}
}
