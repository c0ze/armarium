package store

import (
	"context"
	"strings"
)

// ChangeLibraries removes and renames libraries, then syncs libs as
// SyncLibraries does, all in one transaction: a Settings save either lands
// whole or changes nothing. A removal of a library that isn't there is a
// no-op, so a name listed twice deletes once. dryRun rolls back at the end,
// to check a change before the config is written.
func (s *Store) ChangeLibraries(ctx context.Context, renames map[string]string, removals []string, libs []Library, dryRun bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Removals first, so a rename or a new library may take a removed name.
	for _, name := range removals {
		if _, err := tx.ExecContext(ctx, "DELETE FROM library WHERE name = ?", name); err != nil {
			return err
		}
	}
	for from, to := range renames {
		res, err := tx.ExecContext(ctx, "UPDATE library SET name = ? WHERE name = ?", to, from)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
	}
	names := make([]any, 0, len(libs))
	for _, l := range libs {
		names = append(names, l.Name)
		if _, err := tx.ExecContext(ctx, `INSERT INTO library (name, root, kind) VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET root = excluded.root, kind = excluded.kind`,
			l.Name, l.Root, l.Kind); err != nil {
			return err
		}
	}
	q := "SELECT name FROM library"
	if len(names) > 0 {
		q += " WHERE name NOT IN (?" + strings.Repeat(",?", len(names)-1) + ")"
	}
	rows, err := tx.QueryContext(ctx, q+" ORDER BY name", names...)
	if err != nil {
		return err
	}
	var unconfigured []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		unconfigured = append(unconfigured, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(unconfigured) > 0 {
		return &UnconfiguredError{Names: unconfigured}
	}
	if dryRun {
		return nil
	}
	return tx.Commit()
}
