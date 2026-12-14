package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOwnerPasswordRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if h, err := s.OwnerPassword(ctx); err != nil || h != "" {
		t.Fatalf("unset: %q %v", h, err)
	}
	if err := s.SetOwnerPassword(ctx, "$argon2id$stored"); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.OwnerPassword(ctx); h != "$argon2id$stored" {
		t.Fatalf("read back %q", h)
	}
}

func TestSetOwnerPasswordEndsSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	s.AddSession(ctx, "h1", time.Hour)
	s.AddSession(ctx, "h2", time.Hour)
	if err := s.SetOwnerPassword(ctx, "$argon2id$new"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"h1", "h2"} {
		if ok, _ := s.SessionValid(ctx, h); ok {
			t.Fatalf("session %s survived", h)
		}
	}
	// The start-up check sees the stored hash as already recorded: no second reset.
	s.AddSession(ctx, "h3", time.Hour)
	if changed, _ := s.ResetSessionsIfPasswordChanged(ctx, "$argon2id$new"); changed {
		t.Fatal("start-up reset after SetOwnerPassword")
	}
}

func TestSetOwnerPasswordIfRefusesAStaleExpectation(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SetOwnerPasswordIf(ctx, "", "$first"); err != nil {
		t.Fatalf("initial password: %v", err)
	}
	// A second setup finish, admitted before the first one completed.
	if err := s.SetOwnerPasswordIf(ctx, "", "$second"); !errors.Is(err, ErrPasswordChanged) {
		t.Fatalf("second initial password: %v", err)
	}
	if err := s.SetOwnerPasswordIf(ctx, "$first", "$third"); err != nil {
		t.Fatalf("change from the current password: %v", err)
	}
	if h, _ := s.OwnerPassword(ctx); h != "$third" {
		t.Fatalf("password %q", h)
	}
}

func TestAddSessionForRefusesAReplacedPassword(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SetOwnerPasswordIf(ctx, "", "$old"); err != nil {
		t.Fatal(err)
	}
	// A login verified "$old"; meanwhile the password was reset.
	if err := s.SetOwnerPasswordIf(ctx, "$old", "$new"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSessionFor(ctx, "late", time.Hour, "$old"); !errors.Is(err, ErrPasswordChanged) {
		t.Fatalf("session for the old password: %v", err)
	}
	if ok, _ := s.SessionValid(ctx, "late"); ok {
		t.Fatal("a session for the old password exists")
	}
	if err := s.AddSessionFor(ctx, "fresh", time.Hour, "$new"); err != nil {
		t.Fatalf("session for the current password: %v", err)
	}
	// A config password the start-up check recorded counts the same way.
	if _, err := s.ResetSessionsIfPasswordChanged(ctx, "$fromtoml"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSessionFor(ctx, "toml", time.Hour, "$fromtoml"); err != nil {
		t.Fatalf("session for the recorded config password: %v", err)
	}
}
