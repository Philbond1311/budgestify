package store

import "context"

// BankLoginRow is a row of bank_logins: a login on a page that sends the browser back. Token is sealed.
type BankLoginRow struct {
	ID, UserID, Provider, BankID, Token, ConnectionID string
	Done                                              bool
	CreatedAt                                         int64
}

// InsertBankLogin stores a login, and forgets those created before olderThan.
func (s *Store) InsertBankLogin(ctx context.Context, r BankLoginRow, olderThan int64) error {
	if _, err := s.write.ExecContext(ctx, `DELETE FROM bank_logins WHERE created_at < ?`, olderThan); err != nil {
		return err
	}
	_, err := s.write.ExecContext(ctx, `INSERT INTO bank_logins (id, user_id, provider, bank_id, token, connection_id, done, created_at)
		VALUES (`+placeholders(8)+`)`, r.ID, r.UserID, r.Provider, r.BankID, r.Token, nullable(r.ConnectionID), r.Done, r.CreatedAt)
	return err
}

// BankLogin is one login.
func (s *Store) BankLogin(ctx context.Context, id string) (BankLoginRow, error) {
	var r BankLoginRow
	err := s.read.QueryRowContext(ctx, `SELECT id, user_id, provider, bank_id, token, COALESCE(connection_id, ''), done, created_at
		FROM bank_logins WHERE id = ?`, id).Scan(&r.ID, &r.UserID, &r.Provider, &r.BankID, &r.Token, &r.ConnectionID, &r.Done, &r.CreatedAt)
	return r, one(err)
}

// CloseBankLogin records that a login's outcome was read, and the connection it made or updated ("" for none).
func (s *Store) CloseBankLogin(ctx context.Context, id, connectionID string) error {
	return affected(s.write.ExecContext(ctx, `UPDATE bank_logins SET done = ?, connection_id = ? WHERE id = ?`, true, nullable(connectionID), id))
}

// ReplaceBankItem gives a connection the Item of a new login to the same bank: it is fine again, and keeps its accounts
// and its cursor. ErrConflict: another connection has that Item.
func (s *Store) ReplaceBankItem(ctx context.Context, id, provider, itemID, sealed string, now int64) error {
	return s.LedgerWrite(ctx, func(l Ledger) error {
		var same int
		if err := l.q.QueryRowContext(ctx, `SELECT count(*) FROM bank_connections WHERE provider = ? AND item_id = ? AND id <> ?`,
			provider, itemID, id).Scan(&same); err != nil {
			return err
		}
		if same > 0 {
			return ErrConflict
		}
		return affected(l.q.ExecContext(ctx, `UPDATE bank_connections SET item_id = ?, access_token = ?, status = 'ok', error_code = '',
			updated_at = ? WHERE id = ?`, itemID, sealed, now, id))
	})
}
