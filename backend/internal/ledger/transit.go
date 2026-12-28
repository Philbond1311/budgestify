package ledger

import (
	"context"
	"time"

	"github.com/Rombond/budgestify/backend/internal/money"
	"github.com/Rombond/budgestify/backend/internal/store"
)

// PaymentDays is how long the two sides of a payment between two Accounts may take to be posted: a card payment often
// lowers what the bank says is owed days before its line comes.
const PaymentDays = 5

// inTransit reports whether a payment on its way explains why an Account's balance (ledger) differs from its Bank
// balance (bank), so the Drift is only timing (ADR 0018). Either:
//   - the bank already counts lines it still announces as pending: all of them, those going one way, or one;
//   - a card payment is posted on the other Account only, and the bank already counts it here;
//   - a leg of a Transfer typed by hand is not posted by the bank yet.
//
// The last two only hold for PaymentDays.
func (s *Service) inTransit(ctx context.Context, sc scope, acc Account, ledger, bank money.Amount) (bool, error) {
	gap, err := bank.Sub(ledger)
	if err != nil || gap.Minor() == 0 {
		return false, err
	}
	if ok, err := s.pendingExplains(ctx, sc, acc.ID, gap); ok || err != nil {
		return ok, err
	}
	today := sc.clock.in(acc.HouseholdID)
	day, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return false, err
	}
	from := day.AddDate(0, 0, -PaymentDays).Format(time.DateOnly)

	missing, err := money.MulRatio(gap, -1, 1)
	if err != nil {
		return false, err
	}
	typed, err := sc.l.AdoptionCandidates(ctx, acc.ID, missing.Minor(), from, today, nil)
	if err != nil {
		return false, err
	}
	for _, t := range typed {
		said, err := sc.l.ConnectorDescription(ctx, t.ID)
		if err != nil {
			return false, err
		}
		if typedLeg(t, said) {
			return true, nil
		}
	}

	rows, err := sc.l.Accounts(ctx, sc.actor, sc.householdIDs())
	if err != nil {
		return false, err
	}
	var pool []string
	for _, a := range rows {
		card := acc.Type == CreditCard || a.Type == string(CreditCard)
		if card && a.DeletedAt == 0 && sc.seesAccount(a.OwnerUserID, a.HouseholdID) {
			pool = append(pool, a.ID)
		}
	}
	others, err := sc.l.TransferCandidates(ctx, sc.actor, pool, acc.ID, gap.Minor(), gap.Currency().Code(), from, today)
	if err != nil {
		return false, err
	}
	for _, o := range others {
		said, err := sc.l.ConnectorDescription(ctx, o.ID)
		if err != nil {
			return false, err
		}
		if said == "" {
			continue // typed: says nothing of what a bank posted
		}
		kind, err := moves(ctx, sc.l, o)
		if err != nil {
			return false, err
		}
		if kind != movesNot {
			return true, nil
		}
	}
	return false, nil
}

// pendingExplains: gap is what the Account's pending lines add up to, all of them, those going one way, or one alone.
func (s *Service) pendingExplains(ctx context.Context, sc scope, accountID string, gap money.Amount) (bool, error) {
	rows, err := sc.l.Pending(ctx, []string{accountID}, pendingSince(s.now()))
	if err != nil {
		return false, err
	}
	zero, err := money.New(0, gap.Currency().Code())
	if err != nil {
		return false, err
	}
	all, in, out := zero, zero, zero
	for _, r := range rows {
		amt, err := money.New(r.AmountMinor, r.Currency)
		if err != nil {
			return false, err
		}
		if amt == gap {
			return true, nil
		}
		way := &in
		if amt.Minor() < 0 {
			way = &out
		}
		if *way, err = way.Add(amt); err != nil {
			return false, err
		}
		if all, err = all.Add(amt); err != nil {
			return false, err
		}
	}
	return gap == all || gap == in || gap == out, nil
}

// typedLeg: t is a live leg of a Transfer, typed by hand, that no bank line was matched to yet (said is the description
// a Connector gave it, "" when none did).
func typedLeg(t store.TransactionRow, said string) bool {
	return t.DeletedAt == 0 && t.TransferID != "" && t.CreatedBy != "" && said == ""
}
