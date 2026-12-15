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

func TestChangeLibrariesRemovedNameCanComeBack(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	_, ids := seed(t, s, "a.cbz")
	if err := s.SyncLibraries(ctx, []Library{comics, books}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Libraries(ctx)
	// "Comics" removed and its folder added back under the same name, and
	// "Books" renamed to a removed name: removals go first.
	readded := Library{Name: "Comics", Root: "/c", Kind: "comics"}
	err := s.ChangeLibraries(ctx, map[string]string{"Books": "Old"}, []string{"Comics", "Old"}, []Library{readded, {Name: "Old", Root: "/b", Kind: "books"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Item(ctx, ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the removed library's item survived: %v", err)
	}
	after, _ := s.Libraries(ctx)
	idOf := func(libs []Library, name string) int64 {
		for _, l := range libs {
			if l.Name == name {
				return l.ID
			}
		}
		return 0
	}
	if idOf(after, "Comics") == 0 {
		t.Fatalf("Comics should be there again: %+v", after)
	}
	if idOf(after, "Old") != idOf(before, "Books") {
		t.Fatalf("Books should have been renamed to Old: before %+v after %+v", before, after)
	}
}
