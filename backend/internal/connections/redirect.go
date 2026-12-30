package connections

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/ledger"
	"github.com/Rombond/budgestify/backend/internal/secretbox"
	"github.com/Rombond/budgestify/backend/internal/store"
)

// Linking a bank with a connector.RedirectLinker (ADR 0029): the User picks the bank here, logs in on its page, and comes
// back on ReturnPath of the web app, which hands the query of that URL to FinishLogin.

const (
	// ReturnPath is the page of the web app the bank sends the browser back to; providers ask to declare it.
	ReturnPath = "/settings/connections/return"
	// loginKept is how long a login may take, and how long its outcome is told again.
	loginKept = time.Hour
)

// redirectLinker is the connector id that links by redirection. ErrWrongConnector: it does not run; ledger.ErrNotFound: it
// has its own window.
func (s *Service) redirectLinker(id string) (connector.Entry, connector.RedirectLinker, error) {
	e, runs := s.conns.Get(id)
	if !runs {
		return e, nil, ErrWrongConnector
	}
	l, ok := e.Connector.(connector.RedirectLinker)
	if !ok {
		return e, nil, ledger.ErrNotFound
	}
	return e, l, nil
}

// Banks lists the banks of a country a connector links by redirection.
func (s *Service) Banks(ctx context.Context, id, country string) ([]connector.Bank, error) {
	e, l, err := s.redirectLinker(id)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(e.Countries, country) {
		return nil, fmt.Errorf("%w: country", ledger.ErrInvalid)
	}
	banks, err := l.Banks(ctx, country)
	if err != nil {
		return nil, providerError("banks", err)
	}
	return banks, nil
}

// StartLogin opens a login to bankID with the connector id and gives the page to send the browser to, which comes back on
// ReturnPath of origin.
func (s *Service) StartLogin(ctx context.Context, actor, id, bankID, origin string) (string, error) {
	if err := s.roomFor(ctx, actor); err != nil {
		return "", err
	}
	return s.startLogin(ctx, actor, id, bankID, "", origin)
}

// StartRelogin is StartLogin for one of actor's connections, to its own bank.
func (s *Service) StartRelogin(ctx context.Context, actor, connectionID, origin string) (string, error) {
	r, err := s.ownActive(ctx, actor, connectionID)
	if err != nil {
		return "", err
	}
	return s.startLogin(ctx, actor, r.Provider, r.BankID, connectionID, origin)
}

func (s *Service) startLogin(ctx context.Context, actor, id, bankID, connectionID, origin string) (string, error) {
	e, l, err := s.redirectLinker(id)
	if err != nil {
		return "", err
	}
	if bankID == "" || len(bankID) > 191 {
		return "", fmt.Errorf("%w: bankId", ledger.ErrInvalid)
	}
	if !s.links.allow(actor, s.now()) {
		return "", ErrThrottled
	}
	state := uuid.NewString() // random: it proves that the browser that comes back is the one that left
	login, err := l.StartLogin(ctx, connector.LoginRequest{UserID: actor, BankID: bankID, State: state, ReturnURL: origin + ReturnPath})
	if err != nil {
		return "", providerError("start_login", err)
	}
	now := s.now()
	return login.URL, s.st.InsertBankLogin(ctx, store.BankLoginRow{ID: state, UserID: actor, Provider: e.ID, BankID: bankID,
		Token: s.box.Seal(login.Token, state), ConnectionID: connectionID, CreatedAt: now.Unix()}, now.Add(-loginKept).Unix())
}

// loginOf finds the login a return URL's query speaks of (ledger.ErrNotFound: none of actor's).
func (s *Service) loginOf(ctx context.Context, actor string, query url.Values) (store.BankLoginRow, connector.Entry, connector.RedirectLinker, error) {
	for _, e := range s.conns {
		l, ok := e.Connector.(connector.RedirectLinker)
		if !ok {
			continue
		}
		param := e.StateParam
		if param == "" {
			param = "state"
		}
		state := query.Get(param)
		if state == "" {
			continue
		}
		r, err := s.st.BankLogin(ctx, state)
		if err == nil && r.Provider == e.ID && r.UserID == actor && r.CreatedAt >= s.now().Add(-loginKept).Unix() {
			return r, e, l, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return r, e, nil, err
		}
	}
	return store.BankLoginRow{}, connector.Entry{}, nil, ledger.ErrNotFound
}

// FinishLogin ends the login the query of the return URL speaks of: it stores the connection made, or gives the one that
// asked for a new login its new Item. Asking again gives the same answer. No Connection: the User gave up.
func (s *Service) FinishLogin(ctx context.Context, actor string, query url.Values) (HostedOutcome, error) {
	r, e, l, err := s.loginOf(ctx, actor, query)
	if err != nil {
		return HostedOutcome{}, err
	}
	if !s.lock(r.ID) {
		return HostedOutcome{}, ErrBusy
	}
	defer s.unlock(r.ID)
	if r, err = s.st.BankLogin(ctx, r.ID); err != nil { // it may have been finished meanwhile
		return HostedOutcome{}, err
	}
	outcome := func(id string) (HostedOutcome, error) {
		if id == "" {
			return HostedOutcome{Finished: true}, nil
		}
		c, err := s.Connection(ctx, actor, id)
		return HostedOutcome{Finished: true, Connection: &c}, err
	}
	if r.Done {
		return outcome(r.ConnectionID)
	}
	if r.ConnectionID == "" {
		if err := s.roomFor(ctx, actor); err != nil {
			return HostedOutcome{}, err
		}
	}
	if !s.creates.allow(actor, s.now()) {
		return HostedOutcome{}, ErrThrottled
	}
	tok, _, err := s.box.Open(r.Token, r.ID)
	if errors.Is(err, secretbox.ErrOpen) {
		return HostedOutcome{}, ledger.ErrNotFound
	}
	if err != nil {
		return HostedOutcome{}, err
	}
	item, err := l.FinishLogin(ctx, tok, query)
	switch {
	case errors.Is(err, connector.ErrLoginCancelled):
		if err := s.st.CloseBankLogin(ctx, r.ID, ""); err != nil {
			return HostedOutcome{}, err
		}
		return outcome("")
	case errors.Is(err, connector.ErrBadPublicToken):
		return HostedOutcome{}, fmt.Errorf("%w: query", ledger.ErrInvalid)
	case err != nil:
		return HostedOutcome{}, providerError("finish_login", err)
	}
	made := r.ConnectionID
	if made != "" {
		err = s.renew(ctx, actor, made, e, item)
	} else {
		var c Connection
		c, err = s.keep(ctx, actor, e, item, r.BankID)
		made = c.ID
	}
	if err != nil {
		return HostedOutcome{}, err
	}
	if err := s.st.CloseBankLogin(ctx, r.ID, made); err != nil {
		return HostedOutcome{}, err
	}
	return outcome(made)
}

// renew gives a connection the Item of a new login. The login must show at least one of its accounts: another customer of
// the same bank would leave it with none (ErrConflict, the new Item is removed).
func (s *Service) renew(ctx context.Context, actor, id string, e connector.Entry, item connector.Item) error {
	if !s.lock(id) {
		removeQuietly(e.Connector, item.AccessToken)
		return ErrBusy
	}
	defer s.unlock(id)
	r, err := s.ownActive(ctx, actor, id)
	if err != nil {
		return err
	}
	// some providers give the same Item again: it is then in use, never to be removed
	discard := func() {
		if item.ID != r.ItemID {
			removeQuietly(e.Connector, item.AccessToken)
		}
	}
	accs, err := e.Connector.Accounts(ctx, item.AccessToken)
	if err != nil {
		discard()
		return providerError("accounts", err)
	}
	known := slices.ContainsFunc(accs.List, func(a connector.Account) bool {
		return slices.ContainsFunc(r.Accounts, func(b store.BankAccountRow) bool { return a.ID == b.ExternalID })
	})
	if !known {
		discard()
		return fmt.Errorf("%w: this login shows none of the connection's accounts", ledger.ErrConflict)
	}
	old, oldErr := s.token(ctx, r)
	if err := s.st.ReplaceBankItem(ctx, id, r.Provider, item.ID, s.box.Seal(item.AccessToken, id), s.now().Unix()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return fmt.Errorf("%w: this bank login is already connected", ledger.ErrConflict)
		}
		discard()
		return err
	}
	if oldErr == nil && item.ID != r.ItemID && old != item.AccessToken {
		removeQuietly(e.Connector, old)
	}
	return nil
}
