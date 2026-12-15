package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// ErrPasswordChanged means the owner password changed while a request that
// checked the old one was in flight.
var ErrPasswordChanged = errors.New("the owner password changed")

// The owner password set from the browser or `armarium password`. A
// password_hash in the config wins over it.
const ownerPasswordKey = "owner_password_hash"

// OwnerPassword returns the stored argon2id hash, "" when none is set.
func (s *Store) OwnerPassword(ctx context.Context) (string, error) {
	return s.Meta(ctx, ownerPasswordKey)
}

// SetOwnerPassword stores a new hash and ends every owner session, recording
// its fingerprint so the start-up check does not reset them a second time.
func (s *Store) SetOwnerPassword(ctx context.Context, hash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	set := "INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value"
	if _, err := tx.ExecContext(ctx, set, ownerPasswordKey, hash); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM session"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, set, "password", passwordFingerprint(hash)); err != nil {
		return err
	}
	return tx.Commit()
}

func passwordFingerprint(hash string) string {
	sum := sha256.Sum256([]byte(hash))
	return hex.EncodeToString(sum[:])
}

// SetOwnerPasswordIf stores hash only while the stored password is still
// expect ("" for none yet): two setup finishes or password changes that
// both checked the same old password can't both win.
func (s *Store) SetOwnerPasswordIf(ctx context.Context, expect, hash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Writing first takes the write lock before the read, so a concurrent
	// change waits for this one instead of failing on a stale snapshot.
	if _, err := tx.ExecContext(ctx, "DELETE FROM session"); err != nil {
		return err
	}
	var current string
	err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", ownerPasswordKey).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current != expect {
		return ErrPasswordChanged
	}
	set := "INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value"
	if _, err := tx.ExecContext(ctx, set, ownerPasswordKey, hash); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, set, "password", passwordFingerprint(hash)); err != nil {
		return err
	}
	return tx.Commit()
}

// AddSessionFor creates an owner session for a login that checked
// passwordHash, unless the password has changed since: a reset must not be
// outlived by a login that verified the old password.
func (s *Store) AddSessionFor(ctx context.Context, hash string, ttl time.Duration, passwordHash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Inserted before the check, for the write lock (see SetOwnerPasswordIf).
	if err := addSession(ctx, tx, hash, ttl, s.now()); err != nil {
		return err
	}
	var seen string
	err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'password'").Scan(&seen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Nothing recorded yet (the start-up check records it) is no change.
	if seen != "" && seen != passwordFingerprint(passwordHash) {
		return ErrPasswordChanged
	}
	return tx.Commit()
}
