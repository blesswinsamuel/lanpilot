package store

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RevokeSession persists a revoked session token hash until its expiry.
func (s *Store) RevokeSession(token string, expiresAt time.Time) error {
	if token == "" {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.Exec(
		`INSERT OR REPLACE INTO revoked_sessions(token_hash, expires_at) VALUES(?, ?)`,
		hashToken(token), expiresAt.Unix(),
	)
	return err
}

// IsSessionRevoked checks whether the given token hash has been revoked and not yet expired.
func (s *Store) IsSessionRevoked(token string, now time.Time) bool {
	if token == "" {
		return false
	}
	var exp int64
	err := s.readDB.QueryRow(
		`SELECT expires_at FROM revoked_sessions WHERE token_hash = ?`,
		hashToken(token),
	).Scan(&exp)
	if err != nil {
		return false
	}
	return now.Unix() < exp
}
