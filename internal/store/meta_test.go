package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMeta(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if v, err := s.Meta(ctx, "page_order"); err != nil || v != "" {
		t.Fatalf("missing key: %q %v", v, err)
	}
	if err := s.SetMeta(ctx, "page_order", "2"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta(ctx, "page_order", "3"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Meta(ctx, "page_order"); v != "3" {
		t.Fatalf("round trip: %q", v)
	}
}

func TestDatabaseIDIsKeptAndNewPerDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "armarium.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.DatabaseID(ctx)
	if err != nil || len(id) != 16 {
		t.Fatalf("database id: %q %v", id, err)
	}
	if again, _ := s.DatabaseID(ctx); again != id {
		t.Fatalf("changed between calls: %q then %q", id, again)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if reopened, _ := s.DatabaseID(ctx); reopened != id {
		t.Fatalf("changed after reopening: %q then %q", id, reopened)
	}
	if other, _ := openTest(t).DatabaseID(ctx); other == id {
		t.Fatal("a new database got the same id")
	}
}
