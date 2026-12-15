package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
)

// Meta returns a stored value: one-time job markers and fingerprints. A
// missing key is "".
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// DatabaseID returns a random id made once for this database and kept in it.
// Item ids start from 1 again in a new database, so HTTP validators that name
// an item carry this id too: a browser's copy of another database's item 5
// must not pass for this one's.
func (s *Store) DatabaseID(ctx context.Context) (string, error) {
	if id, err := s.Meta(ctx, "database_id"); err != nil || id != "" {
		return id, err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	// The first caller's id wins; a racing one keeps it.
	if _, err := s.DB.ExecContext(ctx, "INSERT OR IGNORE INTO meta (key, value) VALUES ('database_id', ?)", hex.EncodeToString(b)); err != nil {
		return "", err
	}
	return s.Meta(ctx, "database_id")
}

// SetMeta stores a value, replacing any previous one.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx,
		"INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	return err
}
