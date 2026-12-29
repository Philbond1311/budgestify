package ledger

import (
	"context"
	"errors"

	"github.com/Rombond/budgestify/backend/internal/store"
)

// Deleting a User (ADR 0003, addendum of 2026-12-27): what belongs only to them goes, what they shared stays under their name.

// departure is how a User being deleted leaves one of their Households.
type departure struct {
	household string
	alone     bool   // nobody else ever took part in it: it goes with them
	heir      string // who becomes its admin, "" when it keeps one
}

// departures plans how the scope's actor leaves every Household. It refuses what refuses any departure (mayLeave), but
// for a Household with nobody left to settle with.
func (s *Service) departures(ctx context.Context, sc scope) ([]departure, error) {
	disabled, err := s.st.DisabledUsers(ctx)
	if err != nil {
		return nil, err
	}
	var out []departure
	for _, h := range sc.householdIDs() {
		d := departure{household: h}
		if d.alone, err = sc.l.OnlyMember(ctx, h, sc.actor); err != nil {
			return nil, err
		}
		ms, err := sc.l.Members(ctx, h)
		if err != nil {
			return nil, err
		}
		if len(ms) > 1 {
			if err := sc.mayLeave(ctx, h, sc.actor); err != nil {
				return nil, err
			}
			d.heir = heir(ms, sc.actor, disabled)
		}
		out = append(out, d)
	}
	return out, nil
}

// heir is the Member who becomes admin once leaving is gone: the one there for the longest, preferably able to log in. ""
// when an admin stays.
func heir(ms []store.MemberRow, leaving string, disabled map[string]bool) string {
	first, able := "", ""
	for _, m := range ms { // by join date
		switch {
		case m.UserID == leaving:
			continue
		case Role(m.Role) == RoleAdmin:
			return ""
		}
		if first == "" {
			first = m.UserID
		}
		if able == "" && !disabled[m.UserID] {
			able = m.UserID
		}
	}
	if able != "" {
		return able
	}
	return first
}

// MayEraseUser is the error EraseUser would answer because of a Household: ErrBalanceNotSettled or ErrNamedInRule.
func (s *Service) MayEraseUser(ctx context.Context, userID string) error {
	return s.read(ctx, userID, func(sc scope) error {
		_, err := s.departures(ctx, sc)
		return err
	})
}

// EraseUser deletes a disabled User for good, in one transaction: their login, their personal Accounts, lines, plan and
// settings, and the Households nobody else took part in. They leave the others as any Member would (same errors). Shared
// lines and the History keep them as author, by name. The caller checks who may ask, and unlinks their banks first
// (ErrConflict otherwise).
func (s *Service) EraseUser(ctx context.Context, userID string) error {
	return s.write(ctx, userID, func(sc scope) error {
		now := s.now().Unix()
		plan, err := s.departures(ctx, sc)
		if err != nil {
			return err
		}
		if err := sc.l.EraseUser(ctx, userID, now); errors.Is(err, store.ErrNotFound) {
			return conflict("the user is not disabled, or still has a bank linked")
		} else if err != nil {
			return err
		}
		for _, d := range plan {
			if d.alone {
				if err := sc.l.EraseHousehold(ctx, d.household); err != nil {
					return err
				}
				continue
			}
			if d.heir != "" {
				if err := sc.l.UpdateMemberRole(ctx, d.household, d.heir, string(RoleAdmin)); err != nil {
					return err
				}
			}
			if err := sc.l.DeleteMember(ctx, d.household, userID); err != nil {
				return err
			}
			if err := sc.l.EndPeriod(ctx, d.household, userID, now); err != nil {
				return err
			}
			if err := sc.l.RevokeInvitationsBy(ctx, d.household, userID, now); err != nil {
				return err
			}
		}
		return sc.l.EraseLedger(ctx, userID, now)
	})
}
