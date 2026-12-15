package store

import (
	"context"
	"errors"
	"testing"
)

func TestChangeLibrariesIsOneUnit(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	_, ids := seed(t, s, "a.cbz")
	if err := s.SyncLibraries(ctx, []Library{comics, books}); err != nil {
		t.Fatal(err)
	}
	// A failing rename must leave the removal undone too.
	err := s.ChangeLibraries(ctx, map[string]string{"Missing": "X"}, []string{"Comics"}, []Library{books}, false)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := s.Item(ctx, ids[0]); err != nil {
		t.Fatalf("a refused change deleted an item: %v", err)
	}
	// A dry run checks the whole change and writes nothing.
	if err := s.ChangeLibraries(ctx, nil, []string{"Comics", "Comics"}, []Library{books}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Item(ctx, ids[0]); err != nil {
		t.Fatalf("a dry run deleted an item: %v", err)
	}
	renamed := Library{Name: "Books2", Root: "/b", Kind: "books"}
	if err := s.ChangeLibraries(ctx, map[string]string{"Books": "Books2"}, []string{"Comics", "Comics"}, []Library{renamed}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Item(ctx, ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed library's item survived: %v", err)
	}
	if libs, _ := s.Libraries(ctx); len(libs) != 1 || libs[0].Name != "Books2" {
		t.Fatalf("libraries %+v", libs)
	}
}
