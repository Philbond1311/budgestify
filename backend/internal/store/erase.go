package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// EraseLedger deletes what belongs only to a User from the ledger and the portfolio. Their memberships must be over and the
// Households that were theirs alone gone (EraseHousehold): what is Shared stays, on Accounts reduced to an empty shell.
//
// A line of theirs that something Shared still points to is kept without its text: the other leg of a Transfer with a joint
// Account, or the payment of a Settlement or of a Shared charge. Member balances are computed from it.
func (l Ledger) EraseLedger(ctx context.Context, userID string, now int64) error {
	const mine = `(SELECT id FROM accounts WHERE owner_user_id = ?)`
	const charges = `(SELECT id FROM recurring_charges WHERE owner_user_id = ?)`
	const securities = `(SELECT id FROM securities WHERE owner_user_id = ?)`
	// the private lines nothing Shared points to
	const lines = `(SELECT t.id FROM transactions t WHERE t.owner_user_id = ?
		AND NOT EXISTS (SELECT 1 FROM transactions leg WHERE leg.transfer_id = t.transfer_id AND leg.id <> t.id
			AND (leg.owner_user_id IS NULL OR leg.owner_user_id <> t.owner_user_id))
		AND NOT EXISTS (SELECT 1 FROM settlements s WHERE t.id IN (s.transaction_id, s.paid_transaction_id))
		AND NOT EXISTS (SELECT 1 FROM due_items d WHERE d.transaction_id = t.id))`
	return l.each(ctx, userID, now,
		// the plan of the User: charges first, so that their Due items hold no line back
		`DELETE FROM due_items WHERE charge_id IN `+charges,
		`DELETE FROM split_rules WHERE scope = 'charge' AND scope_id IN `+charges,
		`DELETE FROM audit_log WHERE entity_type = 'recurring_charge' AND entity_id IN `+charges,
		`DELETE FROM recurring_charges WHERE owner_user_id = ?`,
		`UPDATE recurring_charges SET account_id = NULL WHERE account_id IN `+mine,
		`DELETE FROM audit_log WHERE entity_type = 'scenario' AND entity_id IN (SELECT id FROM scenarios WHERE owner_user_id = ?)`,
		`DELETE FROM scenarios WHERE owner_user_id = ?`,
		`DELETE FROM audit_log WHERE entity_type = 'cap' AND entity_id IN (SELECT id FROM categories WHERE owner_user_id = ?)`,
		`DELETE FROM caps WHERE owner_user_id = ?`,
		`DELETE FROM categorisation_rules WHERE owner_user_id = ?`,
		`DELETE FROM categorisation_settings WHERE owner_user_id = ?`,
		`DELETE FROM categorisation_runs WHERE actor_id = ?`,
		// lines
		`DELETE FROM transaction_payers WHERE transaction_id IN `+lines,
		`DELETE FROM split_rules WHERE scope = 'transaction' AND scope_id IN `+lines,
		`DELETE FROM audit_log WHERE entity_type = 'transaction' AND entity_id IN (SELECT id FROM transactions WHERE owner_user_id = ?)`,
		`DELETE FROM transactions WHERE id IN `+lines,
		`DELETE FROM transaction_details WHERE transaction_id IN (SELECT id FROM transactions WHERE owner_user_id = ?)`,
		`UPDATE transactions SET description = '', note = '', tags = '[]', category_id = NULL, category_source = NULL, merchant_key = '',
			connector_description = NULL, search_text = NULL, hands_off = TRUE, no_match = TRUE WHERE owner_user_id = ?`,
		`DELETE FROM categories WHERE owner_user_id = ?`,
		// investments, then the Accounts nothing is on any more
		`DELETE FROM investment_operations WHERE account_id IN `+mine,
		`DELETE FROM positions WHERE account_id IN `+mine,
		`DELETE FROM investment_feeds WHERE account_id IN `+mine,
		`DELETE FROM account_value_snapshots WHERE account_id IN `+mine,
		`DELETE FROM security_price_backfills WHERE security_id IN `+securities,
		`DELETE FROM security_prices WHERE security_id IN `+securities,
		`DELETE FROM securities WHERE owner_user_id = ?`,
		`DELETE FROM contribution_room WHERE user_id = ?`,
		`DELETE FROM hosted_links WHERE user_id = ?`,
		`DELETE FROM net_worth_snapshots WHERE scope = 'user' AND scope_id = ?`,
		`DELETE FROM account_bank_balances WHERE account_id IN `+mine,
		`DELETE FROM pending_lines WHERE account_id IN `+mine,
		`DELETE FROM audit_log WHERE entity_type = 'account' AND entity_id IN `+mine,
		`DELETE FROM accounts WHERE owner_user_id = ? AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.account_id = accounts.id)`,
		`UPDATE accounts SET name = '', opening_balance_minor = 0, deleted_at = COALESCE(deleted_at, {now}), updated_at = {now}
			WHERE owner_user_id = ?`,
	)
}

// EraseHousehold deletes a Household with everything recorded in it. Only for one that never had another Member (OnlyMember).
func (l Ledger) EraseHousehold(ctx context.Context, id string) error {
	const joint = `(SELECT id FROM accounts WHERE household_id = ?)`
	const charges = `(SELECT id FROM recurring_charges WHERE household_id = ?)`
	const lines = `(SELECT id FROM transactions WHERE household_id = ?)`
	const securities = `(SELECT id FROM securities WHERE household_id = ?)`
	return l.each(ctx, id, 0,
		`DELETE FROM settlements WHERE household_id = ?`,
		`DELETE FROM due_items WHERE charge_id IN `+charges,
		`DELETE FROM due_items WHERE transaction_id IN `+lines,
		`DELETE FROM audit_log WHERE entity_type = 'recurring_charge' AND entity_id IN `+charges,
		`DELETE FROM recurring_charges WHERE household_id = ?`,
		`UPDATE recurring_charges SET account_id = NULL WHERE account_id IN `+joint,
		`DELETE FROM audit_log WHERE entity_type = 'scenario' AND entity_id IN (SELECT id FROM scenarios WHERE household_id = ?)`,
		`DELETE FROM audit_log WHERE entity_type = 'cap' AND entity_id IN (SELECT id FROM categories WHERE household_id = ?)`,
		`DELETE FROM audit_log WHERE entity_type = 'household_sharing' AND entity_id = ?`,
		`DELETE FROM transaction_payers WHERE household_id = ?`,
		`DELETE FROM audit_log WHERE entity_type = 'transaction' AND entity_id IN `+lines,
		`DELETE FROM transactions WHERE household_id = ?`,
		`DELETE FROM investment_operations WHERE account_id IN `+joint,
		`DELETE FROM positions WHERE account_id IN `+joint,
		`DELETE FROM investment_feeds WHERE account_id IN `+joint,
		`DELETE FROM security_price_backfills WHERE security_id IN `+securities,
		`DELETE FROM security_prices WHERE security_id IN `+securities,
		`DELETE FROM net_worth_snapshots WHERE scope = 'household' AND scope_id = ?`,
		`DELETE FROM account_bank_balances WHERE account_id IN `+joint,
		`DELETE FROM audit_log WHERE entity_type = 'account' AND entity_id IN `+joint,
		`DELETE FROM accounts WHERE household_id = ?`,
		`DELETE FROM households WHERE id = ?`,
	)
}

// OnlyMember reports whether a User is the only one who ever took part in a Household: no other Member, now or before, and
// no line or charge of someone else in it. Guests do not count.
func (l Ledger) OnlyMember(ctx context.Context, householdID, userID string) (bool, error) {
	var n int
	err := l.q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM members WHERE household_id = ? AND user_id <> ?)
		+ (SELECT count(*) FROM member_periods p WHERE p.household_id = ? AND p.member_id <> ?
			AND NOT EXISTS (SELECT 1 FROM household_guests g WHERE g.id = p.member_id))
		+ (SELECT count(*) FROM transactions t JOIN accounts a ON a.id = t.account_id WHERE t.household_id = ?
			AND (a.owner_user_id <> ? OR t.owner_user_id <> ? OR a.household_id <> t.household_id))
		+ (SELECT count(*) FROM transactions t JOIN accounts a ON a.id = t.account_id WHERE a.household_id = ?
			AND (t.household_id IS NULL OR t.household_id <> a.household_id))
		+ (SELECT count(*) FROM recurring_charges WHERE household_id = ? AND owner_user_id <> ?)`,
		householdID, userID, householdID, userID, householdID, userID, userID, householdID, householdID, userID).Scan(&n)
	return n == 0, err
}

// EraseUser deletes the login of a disabled User and everything about them but their name. ErrNotFound for any other
// User, or while a bank is linked.
func (l Ledger) EraseUser(ctx context.Context, userID string, now int64) error {
	// the login is free again: ':' is in no login, so nobody can take this one
	if err := affected(l.q.ExecContext(ctx, `UPDATE users SET login = 'deleted:' || id, login_key = 'deleted:' || id, password_hash = NULL,
		is_admin = FALSE, locale = 'en', currency = NULL, timezone = NULL, deleted_at = ?, updated_at = ?
		WHERE id = ? AND disabled_at IS NOT NULL AND deleted_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM bank_connections c WHERE c.user_id = users.id)`, now, now, userID)); err != nil {
		return err
	}
	return l.each(ctx, userID, now,
		`DELETE FROM app_login_codes WHERE user_id = ?`,
		`DELETE FROM password_resets WHERE user_id = ?`,
		`DELETE FROM recovery_codes WHERE user_id = ?`,
		`DELETE FROM two_factors WHERE user_id = ?`,
		`DELETE FROM oidc_flows WHERE link_user_id = ?`,
		`DELETE FROM identities WHERE user_id = ?`,
		`DELETE FROM push_devices WHERE user_id = ?`,
		`DELETE FROM push_subscriptions WHERE user_id = ?`,
		`DELETE FROM notification_channels WHERE user_id = ?`,
		`DELETE FROM notification_prefs WHERE user_id = ?`,
		`DELETE FROM notification_muted_households WHERE user_id = ?`,
		`DELETE FROM sent_alerts WHERE user_id = ?`,
		`DELETE FROM sessions WHERE user_id = ?`,
		`DELETE FROM idempotency_keys WHERE user_id = ?`,
		`DELETE FROM review_ignored WHERE user_id = ?`,
		`DELETE FROM subcategory_dismissals WHERE user_id = ?`,
		`DELETE FROM charge_suggestion_dismissals WHERE user_id = ?`,
		`DELETE FROM household_invitations WHERE invitee_user_id = ?`,
	)
}

// each runs statements in order: every ? is the id, {now} the time.
func (l Ledger) each(ctx context.Context, id string, now int64, statements ...string) error {
	for _, q := range statements {
		args := make([]any, strings.Count(q, "?"))
		for i := range args {
			args[i] = id
		}
		if _, err := l.q.ExecContext(ctx, strings.ReplaceAll(q, "{now}", strconv.FormatInt(now, 10)), args...); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(strings.Fields(q)[:4], " "), err)
		}
	}
	return nil
}
