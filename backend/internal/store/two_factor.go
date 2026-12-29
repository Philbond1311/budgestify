package store

import (
	"context"
	"database/sql"
	"errors"
)

// TwoFactor is a User's Two-factor. Secret is sealed; Confirmed is false until a first code was checked.
type TwoFactor struct {
	Secret    string
	Confirmed bool
}

// TwoFactor returns a User's Two-factor, started or on (ErrNotFound for none).
func (s *Store) TwoFactor(ctx context.Context, userID string) (TwoFactor, error) {
	var t TwoFactor
	err := s.read.QueryRowContext(ctx, `SELECT secret, confirmed_at IS NOT NULL FROM two_factors WHERE user_id = ?`, userID).Scan(&t.Secret, &t.Confirmed)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return t, err
}

// StartTwoFactor stores a secret to confirm, replacing one never confirmed. ErrNotFound when Two-factor is on.
func (s *Store) StartTwoFactor(ctx context.Context, userID, secret string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM two_factors WHERE user_id = ? AND confirmed_at IS NULL`, userID); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, `INSERT INTO two_factors (user_id, secret)
			SELECT id, ? FROM users WHERE id = ? AND NOT EXISTS (SELECT 1 FROM two_factors WHERE user_id = ?)`, secret, userID, userID))
	})
}

// ConfirmTwoFactor turns on the Two-factor started with secret and stores its Recovery codes. ErrNotFound when it was
// replaced or confirmed meanwhile.
func (s *Store) ConfirmTwoFactor(ctx context.Context, userID, secret string, step int64, codeHashes []string, now int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := affected(tx.ExecContext(ctx, `UPDATE two_factors SET confirmed_at = ?, last_step = ?
			WHERE user_id = ? AND secret = ? AND confirmed_at IS NULL`, now, step, userID, secret)); err != nil {
			return err
		}
		for _, h := range codeHashes {
			if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// UseTwoFactorStep spends the code of a time step: ErrNotFound when it, or a later one, was already used.
func (s *Store) UseTwoFactorStep(ctx context.Context, userID string, step int64) error {
	return affected(s.write.ExecContext(ctx, `UPDATE two_factors SET last_step = ?
		WHERE user_id = ? AND confirmed_at IS NOT NULL AND last_step < ?`, step, userID, step))
}

// UseRecoveryCode spends a Recovery code (ErrNotFound for an unknown or used one).
func (s *Store) UseRecoveryCode(ctx context.Context, userID, codeHash string) error {
	return affected(s.write.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, userID, codeHash))
}

// RecoveryCodesLeft counts a User's unused Recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ResealTwoFactor replaces a sealed secret by the same one under the current key.
func (s *Store) ResealTwoFactor(ctx context.Context, userID, old, sealed string) error {
	_, err := s.write.ExecContext(ctx, `UPDATE two_factors SET secret = ? WHERE user_id = ? AND secret = ?`, sealed, userID, old)
	return err
}

// DisableTwoFactor turns a User's Two-factor off and forgets their Recovery codes.
func (s *Store) DisableTwoFactor(ctx context.Context, userID string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return deleteTwoFactor(ctx, tx, userID) })
}

func deleteTwoFactor(ctx context.Context, tx *sql.Tx, userID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM two_factors WHERE user_id = ?`, userID)
	return err
}

// HasTwoFactorSecrets reports whether a Two-factor secret is sealed in the database.
func (s *Store) HasTwoFactorSecrets(ctx context.Context) (bool, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT count(*) FROM two_factors`).Scan(&n)
	return n > 0, err
}
