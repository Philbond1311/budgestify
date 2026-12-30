package connections

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/ledger"
	"github.com/Rombond/budgestify/backend/internal/secretbox"
	"github.com/Rombond/budgestify/backend/internal/store"
)

// A native app cannot run the provider's script (ADR 0008). It opens the provider's own page instead, and asks here for
// the outcome once that page sends it back.

const (
	// HostedReturn is where the provider's page sends the browser at the end: the native apps' own scheme.
	HostedReturn = "budgestify://banks"
	// hostedKept is how long a flow is kept: the provider gives its outcome for six hours.
	hostedKept = 6 * time.Hour
	// hostedGrace is left to the app to ask for the outcome before the periodic sync does.
	hostedGrace = 5 * time.Minute
)

// HostedFlow is a link flow to open at URL.
type HostedFlow struct{ ID, URL, Connector string }

// HostedOutcome is where a HostedFlow stands. Connection is the one it made or updated, nil when it made none.
type HostedOutcome struct {
	Finished   bool
	Connection *Connection
}

// StartHosted starts a link flow on the provider's page: for a new connection, or with id for one of actor's, as
// UpdateLinkToken. ledger.ErrNotFound when the connector has no such page (it links by redirection): the apps then open the
// server's web page, as they do with a server older than them.
func (s *Service) StartHosted(ctx context.Context, actor, id string, addInvestments bool) (HostedFlow, error) {
	access, provider := "", ""
	if id != "" {
		r, err := s.ownActive(ctx, actor, id)
		if err != nil {
			return HostedFlow{}, err
		}
		provider = r.Provider
		if addInvestments && s.investmentsOf(r) == nil {
			return HostedFlow{}, ErrInvestmentsUnavailable
		}
		if access, err = s.token(ctx, r); errors.Is(err, secretbox.ErrOpen) {
			return HostedFlow{}, ErrRelinkRequired
		} else if err != nil {
			return HostedFlow{}, err
		}
	} else {
		if addInvestments {
			return HostedFlow{}, fmt.Errorf("%w: addInvestments: only with connectionId", ledger.ErrInvalid)
		}
		if err := s.roomFor(ctx, actor); err != nil {
			return HostedFlow{}, err
		}
	}
	e, conn, err := s.tokenLinker(provider)
	if err != nil {
		return HostedFlow{}, err
	}
	if !s.links.allow(actor, s.now()) {
		return HostedFlow{}, ErrThrottled
	}
	l, err := conn.HostedLink(ctx, actor, access, connector.LinkOptions{Investments: addInvestments, ReturnTo: HostedReturn})
	if err != nil {
		return HostedFlow{}, providerError("hosted_link", err)
	}
	flow := uuid.Must(uuid.NewV7()).String()
	now := s.now()
	return HostedFlow{ID: flow, URL: l.URL, Connector: e.ID}, s.st.InsertHostedLink(ctx, store.HostedLinkRow{ID: flow, UserID: actor, Provider: e.ID, LinkToken: s.box.Seal(l.Token, flow),
		ConnectionID: id, AddInvestments: addInvestments, CreatedAt: now.Unix()}, now.Add(-hostedKept).Unix())
}

// FinishHosted reads the outcome of one of actor's flows, and stores the connection it made. Asking again gives the same
// answer. A flow that is not finished stays open: the User may still be on the provider's page.
func (s *Service) FinishHosted(ctx context.Context, actor, flow string) (HostedOutcome, error) {
	if !s.lock(flow) {
		return HostedOutcome{}, ErrBusy
	}
	defer s.unlock(flow)
	r, err := s.st.HostedLink(ctx, flow)
	if errors.Is(err, store.ErrNotFound) || err == nil && (r.UserID != actor || r.CreatedAt < s.now().Add(-hostedKept).Unix()) {
		return HostedOutcome{}, ledger.ErrNotFound
	}
	if err != nil {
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
	tok, _, err := s.box.Open(r.LinkToken, r.ID)
	if errors.Is(err, secretbox.ErrOpen) {
		return HostedOutcome{}, ledger.ErrNotFound
	}
	if err != nil {
		return HostedOutcome{}, err
	}
	_, conn, err := s.tokenLinker(r.Provider)
	if err != nil {
		return HostedOutcome{}, err
	}
	res, err := conn.HostedResult(ctx, tok)
	if err != nil {
		return HostedOutcome{}, providerError("hosted_result", err)
	}
	made := r.ConnectionID
	switch {
	case made == "" && len(res.PublicTokens) > 0:
		c, err := s.Create(ctx, actor, r.Provider, res.PublicTokens[0])
		if errors.Is(err, ledger.ErrConflict) || errors.Is(err, ledger.ErrInvalid) { // asking again would not change it
			if cerr := s.st.CloseHostedLink(ctx, flow, ""); cerr != nil {
				return HostedOutcome{}, cerr
			}
		}
		if err != nil {
			return HostedOutcome{}, err
		}
		made = c.ID
	case !res.Finished:
		return HostedOutcome{}, nil
	case r.AddInvestments:
		if _, err := s.EnableInvestments(ctx, actor, made); err != nil {
			return HostedOutcome{}, err
		}
	}
	if err := s.st.CloseHostedLink(ctx, flow, made); err != nil {
		return HostedOutcome{}, err
	}
	return outcome(made)
}

// finishHostedLeft reads the outcome of the flows no app came back for: a bank linked just before the phone died would
// otherwise stay at the provider, unknown here.
func (s *Service) finishHostedLeft(ctx context.Context) {
	now := s.now()
	rows, err := s.st.OpenHostedLinks(ctx, now.Add(-hostedKept).Unix(), now.Add(-hostedGrace).Unix())
	if err != nil {
		slog.Warn("hosted link flows", "err", err)
		return
	}
	for _, r := range rows {
		if _, err := s.FinishHosted(ctx, r.UserID, r.ID); err != nil && ctx.Err() == nil && !errors.Is(err, ErrBusy) {
			slog.Warn("hosted link flow", "code", errorCode(err))
		}
	}
}
