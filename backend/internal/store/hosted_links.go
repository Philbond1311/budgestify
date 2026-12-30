package store

import "context"

// HostedLinkRow is a row of hosted_links: a link flow on the provider's own page. LinkToken is sealed.
type HostedLinkRow struct {
	ID, UserID, Provider, LinkToken, ConnectionID string
	AddInvestments, Done                          bool
	CreatedAt                                     int64
}

const hostedLinkCols = `id, user_id, provider, link_token, COALESCE(connection_id, ''), add_investments, done, created_at`

func scanHostedLink(row interface{ Scan(...any) error }) (HostedLinkRow, error) {
	var r HostedLinkRow
	err := row.Scan(&r.ID, &r.UserID, &r.Provider, &r.LinkToken, &r.ConnectionID, &r.AddInvestments, &r.Done, &r.CreatedAt)
	return r, one(err)
}

// InsertHostedLink stores a flow, and forgets those created before olderThan.
func (s *Store) InsertHostedLink(ctx context.Context, r HostedLinkRow, olderThan int64) error {
	if _, err := s.write.ExecContext(ctx, `DELETE FROM hosted_links WHERE created_at < ?`, olderThan); err != nil {
		return err
	}
	_, err := s.write.ExecContext(ctx, `INSERT INTO hosted_links (id, user_id, provider, link_token, connection_id, add_investments, done, created_at)
		VALUES (`+placeholders(8)+`)`, r.ID, r.UserID, r.Provider, r.LinkToken, nullable(r.ConnectionID), r.AddInvestments, r.Done, r.CreatedAt)
	return err
}

// HostedLink is one flow.
func (s *Store) HostedLink(ctx context.Context, id string) (HostedLinkRow, error) {
	return scanHostedLink(s.read.QueryRowContext(ctx, `SELECT `+hostedLinkCols+` FROM hosted_links WHERE id = ?`, id))
}

// OpenHostedLinks are the flows created in [from, to] whose outcome was not read, of Users who are not disabled.
func (s *Store) OpenHostedLinks(ctx context.Context, from, to int64) ([]HostedLinkRow, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+hostedLinkCols+` FROM hosted_links WHERE done = ? AND created_at >= ? AND created_at <= ?
		AND user_id IN (SELECT id FROM users WHERE disabled_at IS NULL) ORDER BY created_at, id`, false, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []HostedLinkRow
	for rows.Next() {
		r, err := scanHostedLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CloseHostedLink records that a flow's outcome was read, and the connection it made or updated ("" for none).
func (s *Store) CloseHostedLink(ctx context.Context, id, connectionID string) error {
	return affected(s.write.ExecContext(ctx, `UPDATE hosted_links SET done = ?, connection_id = ? WHERE id = ?`, true, nullable(connectionID), id))
}
