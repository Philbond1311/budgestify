package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/Rombond/budgestify/backend/internal/connections"
	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/ledger"
)

// Bank connections: map JSON to internal/connections; every rule lives there (ADR 0008).

var errUnavailable = errors.New("bank connections are not configured")

func connError(err error) (int, Error, error) {
	switch {
	case errors.Is(err, errUnavailable):
		return http.StatusServiceUnavailable, Error{Code: "connector_unavailable", Message: "bank connections are not configured on this server"}, nil
	case errors.Is(err, connections.ErrLoginRequired):
		return http.StatusConflict, Error{Code: "login_required", Message: "log in to the bank again"}, nil
	case errors.Is(err, connections.ErrRateLimited):
		return http.StatusTooManyRequests, Error{Code: "rate_limited", Message: "the bank data provider asks to wait"}, nil
	case errors.Is(err, connections.ErrWrongConnector):
		return http.StatusConflict, Error{Code: "connector_mismatch", Message: "this bank connection belongs to another connector than the one the server runs"}, nil
	case errors.Is(err, connections.ErrRelinkRequired):
		return http.StatusConflict, Error{Code: "relink_required", Message: "unlink this bank and link it again"}, nil
	case errors.Is(err, connections.ErrAlreadyLinked):
		return http.StatusConflict, Error{Code: "account_already_linked", Message: "this account already receives another bank connection's transactions"}, nil
	case errors.Is(err, connections.ErrInvestmentsUnavailable):
		return http.StatusConflict, Error{Code: "investments_unavailable", Message: "Plaid Investments is not enabled for this server's Plaid client"}, nil
	case errors.Is(err, connections.ErrSyncTimeout):
		return http.StatusServiceUnavailable, Error{Code: "sync_timeout", Message: "the sync took too long; it will continue in the background"}, nil
	case errors.Is(err, connections.ErrBusy):
		return http.StatusConflict, Error{Code: "sync_in_progress", Message: "this connection is syncing already"}, nil
	case errors.Is(err, connections.ErrThrottled):
		return http.StatusTooManyRequests, Error{Code: "rate_limited", Message: "too many requests, try again later"}, nil
	case errors.Is(err, connections.ErrProvider):
		return http.StatusBadGateway, Error{Code: "connector_failed", Message: "the bank data provider failed"}, nil
	}
	return ledgerError(err)
}

func (s Server) connsOrErr() (*connections.Service, error) {
	if s.conns == nil {
		return nil, errUnavailable
	}
	return s.conns, nil
}

func connectionJSON(c connections.Connection) BankConnection {
	out := BankConnection{Id: c.ID, Connector: ptr(c.Connector), InstitutionName: c.InstitutionName, Status: BankConnectionStatus(c.Status),
		ErrorCode: ptr(c.ErrorCode), CreatedAt: c.CreatedAt, Accounts: []BankConnectionAccount{}, Skipped: c.Skipped,
		SkipReason: ptr(c.SkipReason)}
	if c.Attention != "" {
		a := BankConnectionAttention(c.Attention)
		out.Attention = &a
	}
	inv := InvestmentsState{Enabled: c.Investments.Enabled, Status: InvestmentsStateStatus(c.Investments.Status),
		ErrorCode: ptr(c.Investments.ErrorCode), SkipReason: ptr(c.Investments.SkipReason)}
	if c.Investments.Skipped > 0 {
		n := c.Investments.Skipped
		inv.Skipped = &n
	}
	if !c.Investments.SyncedAt.IsZero() {
		t := c.Investments.SyncedAt
		inv.SyncedAt = &t
	}
	out.Investments = &inv
	if c.Resyncing {
		t := true
		out.Resyncing = &t
	}
	if !c.LastSyncAt.IsZero() {
		t := c.LastSyncAt
		out.LastSyncAt = &t
	}
	for _, a := range c.Accounts {
		out.Accounts = append(out.Accounts, BankConnectionAccount{ExternalId: a.ExternalID, Name: a.Name, Mask: ptr(a.Mask),
			Type: a.Type, Subtype: ptr(a.Subtype), Currency: ptr(a.Currency), AccountId: ptr(a.AccountID), Ignored: a.Ignored,
			SharedAccountId: ptr(a.SharedAccountID)})
	}
	return out
}

// ListConnections lists the User's Bank connections.
func (s Server) ListConnections(ctx context.Context, _ ListConnectionsRequestObject) (ListConnectionsResponseObject, error) {
	c, err := s.connsOrErr()
	if err != nil {
		code, body, err := connError(err)
		return ListConnectionsdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	cs, err := c.Connections(ctx, actor(ctx))
	if err != nil {
		return nil, err
	}
	out := ListConnections200JSONResponse{}
	for _, x := range cs {
		out = append(out, connectionJSON(x))
	}
	return out, nil
}

// CreateLinkToken starts a link flow.
func (s Server) CreateLinkToken(ctx context.Context, req CreateLinkTokenRequestObject) (CreateLinkTokenResponseObject, error) {
	c, err := s.connsOrErr()
	var flow connections.LinkFlow
	if err == nil {
		flow, err = c.LinkToken(ctx, actor(ctx), str(req.Params.Connector))
	}
	if err != nil {
		code, body, err := connError(err)
		return CreateLinkTokendefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return CreateLinkToken200JSONResponse{LinkToken: flow.Token, Connector: LinkTokenConnector(flow.Connector)}, nil
}

// CreateUpdateLinkToken starts an update-mode link flow.
func (s Server) CreateUpdateLinkToken(ctx context.Context, req CreateUpdateLinkTokenRequestObject) (CreateUpdateLinkTokenResponseObject, error) {
	c, err := s.connsOrErr()
	var flow connections.LinkFlow
	if err == nil {
		flow, err = c.UpdateLinkToken(ctx, actor(ctx), req.ConnectionId, req.Body != nil && flag(req.Body.AddInvestments))
	}
	if err != nil {
		code, body, err := connError(err)
		return CreateUpdateLinkTokendefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return CreateUpdateLinkToken200JSONResponse{LinkToken: flow.Token, Connector: LinkTokenConnector(flow.Connector)}, nil
}

// StartHostedLink starts a link flow on the provider's own page.
func (s Server) StartHostedLink(ctx context.Context, req StartHostedLinkRequestObject) (StartHostedLinkResponseObject, error) {
	c, err := s.connsOrErr()
	var flow connections.HostedFlow
	if err == nil {
		id, investments := "", false
		if req.Body != nil {
			id, investments = str(req.Body.ConnectionId), flag(req.Body.AddInvestments)
		}
		flow, err = c.StartHosted(ctx, actor(ctx), id, investments)
	}
	if err != nil {
		code, body, err := connError(err)
		return StartHostedLinkdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return StartHostedLink201JSONResponse{Id: flow.ID, Url: flow.URL, Connector: HostedLinkConnector(flow.Connector)}, nil
}

// FinishHostedLink reads the outcome of a hosted link flow.
func (s Server) FinishHostedLink(ctx context.Context, req FinishHostedLinkRequestObject) (FinishHostedLinkResponseObject, error) {
	c, err := s.connsOrErr()
	var res connections.HostedOutcome
	if err == nil {
		res, err = c.FinishHosted(ctx, actor(ctx), req.LinkId)
	}
	if err != nil {
		code, body, err := connError(err)
		return FinishHostedLinkdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	out := FinishHostedLink200JSONResponse{Finished: res.Finished}
	if res.Connection != nil {
		j := connectionJSON(*res.Connection)
		out.Connection = &j
	}
	return out, nil
}

// ListConnectors lists the connectors a bank can be linked with.
func (s Server) ListConnectors(_ context.Context, _ ListConnectorsRequestObject) (ListConnectorsResponseObject, error) {
	c, err := s.connsOrErr()
	if err != nil {
		code, body, err := connError(err)
		return ListConnectorsdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	out := ListConnectors200JSONResponse{}
	for _, e := range c.Connectors() {
		_, investments := e.Connector.(connector.Investments)
		x := ConnectorInfo{Id: e.ID, Name: e.Name, Flow: Token, Countries: []string{}, Investments: investments}
		if _, ok := e.Connector.(connector.RedirectLinker); ok {
			x.Flow, x.Countries = Redirect, e.Countries
		}
		out = append(out, x)
	}
	return out, nil
}

// ListConnectorBanks lists the banks of a country a connector links by redirection.
func (s Server) ListConnectorBanks(ctx context.Context, req ListConnectorBanksRequestObject) (ListConnectorBanksResponseObject, error) {
	c, err := s.connsOrErr()
	var banks []connector.Bank
	if err == nil {
		banks, err = c.Banks(ctx, req.ConnectorId, req.Params.Country)
	}
	if err != nil {
		code, body, err := connError(err)
		return ListConnectorBanksdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	out := ListConnectorBanks200JSONResponse{}
	for _, b := range banks {
		out = append(out, Bank{Id: b.ID, Name: b.Name})
	}
	return out, nil
}

// StartBankLogin opens a login on the bank's page. It comes back to the origin the request came from, which checkOrigin
// has compared with this server's.
func (s Server) StartBankLogin(ctx context.Context, req StartBankLoginRequestObject) (StartBankLoginResponseObject, error) {
	c, err := s.connsOrErr()
	_, r := rawHTTP(ctx)
	origin, page := r.Header.Get("Origin"), ""
	switch {
	case err != nil:
	case origin == "" || (req.Body.ConnectionId == nil) == (req.Body.Connector == nil || req.Body.BankId == nil):
		err = ledger.ErrInvalid
	case req.Body.ConnectionId != nil:
		page, err = c.StartRelogin(ctx, actor(ctx), *req.Body.ConnectionId, origin)
	default:
		page, err = c.StartLogin(ctx, actor(ctx), *req.Body.Connector, *req.Body.BankId, origin)
	}
	if err != nil {
		code, body, err := connError(err)
		return StartBankLogindefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return StartBankLogin201JSONResponse{Url: page}, nil
}

// FinishBankLogin ends a login once the bank has sent the browser back.
func (s Server) FinishBankLogin(ctx context.Context, req FinishBankLoginRequestObject) (FinishBankLoginResponseObject, error) {
	c, err := s.connsOrErr()
	var res connections.HostedOutcome
	if err == nil {
		query, perr := url.ParseQuery(req.Body.Query)
		if perr != nil {
			err = ledger.ErrInvalid
		} else {
			res, err = c.FinishLogin(ctx, actor(ctx), query)
		}
	}
	if err != nil {
		code, body, err := connError(err)
		return FinishBankLogindefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	out := FinishBankLogin200JSONResponse{Finished: res.Finished}
	if res.Connection != nil {
		j := connectionJSON(*res.Connection)
		out.Connection = &j
	}
	return out, nil
}

// CreateConnection finishes a link flow.
func (s Server) CreateConnection(ctx context.Context, req CreateConnectionRequestObject) (CreateConnectionResponseObject, error) {
	c, err := s.connsOrErr()
	var conn connections.Connection
	if err == nil {
		conn, err = c.Create(ctx, actor(ctx), str(req.Body.Connector), req.Body.PublicToken)
	}
	if err != nil {
		code, body, err := connError(err)
		return CreateConnectiondefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return CreateConnection201JSONResponse(connectionJSON(conn)), nil
}

// GetConnection reads one Bank connection.
func (s Server) GetConnection(ctx context.Context, req GetConnectionRequestObject) (GetConnectionResponseObject, error) {
	c, err := s.connsOrErr()
	var conn connections.Connection
	if err == nil {
		conn, err = c.Connection(ctx, actor(ctx), req.ConnectionId)
	}
	if err != nil {
		code, body, err := connError(err)
		return GetConnectiondefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return GetConnection200JSONResponse(connectionJSON(conn)), nil
}

// DeleteConnection unlinks a bank.
func (s Server) DeleteConnection(ctx context.Context, req DeleteConnectionRequestObject) (DeleteConnectionResponseObject, error) {
	c, err := s.connsOrErr()
	if err == nil {
		err = c.Delete(ctx, actor(ctx), req.ConnectionId)
	}
	if err != nil {
		code, body, err := connError(err)
		return DeleteConnectiondefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return DeleteConnection204Response{}, nil
}

// MapConnectionAccounts decides where the connection's accounts go.
func (s Server) MapConnectionAccounts(ctx context.Context, req MapConnectionAccountsRequestObject) (MapConnectionAccountsResponseObject, error) {
	c, err := s.connsOrErr()
	var conn connections.Connection
	if err == nil {
		ms := make([]connections.Mapping, 0, len(req.Body.Mappings))
		for _, m := range req.Body.Mappings {
			mp := connections.Mapping{ExternalID: m.ExternalId, AccountID: str(m.AccountId), Ignore: flag(m.Ignore)}
			if n := m.NewAccount; n != nil {
				mp.New = &connections.NewAccount{HouseholdID: str(n.HouseholdId), Name: str(n.Name)}
				if n.Type != nil {
					mp.New.Type = ledger.AccountType(*n.Type)
				}
			}
			ms = append(ms, mp)
		}
		conn, err = c.MapAccounts(ctx, actor(ctx), req.ConnectionId, ms)
	}
	if err != nil {
		code, body, err := connError(err)
		return MapConnectionAccountsdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return MapConnectionAccounts200JSONResponse(connectionJSON(conn)), nil
}

// RefreshConnection schedules a full re-sync of the connection's history.
func (s Server) RefreshConnection(ctx context.Context, req RefreshConnectionRequestObject) (RefreshConnectionResponseObject, error) {
	c, err := s.connsOrErr()
	if err == nil {
		err = c.Refresh(ctx, actor(ctx), req.ConnectionId)
	}
	if err != nil {
		code, body, err := connError(err)
		return RefreshConnectiondefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return RefreshConnection202Response{}, nil
}

// SyncConnection imports the connection's changes now.
func (s Server) SyncConnection(ctx context.Context, req SyncConnectionRequestObject) (SyncConnectionResponseObject, error) {
	c, err := s.connsOrErr()
	var res connections.SyncResult
	if err == nil {
		res, err = c.Sync(ctx, actor(ctx), req.ConnectionId)
	}
	if err != nil {
		code, body, err := connError(err)
		return SyncConnectiondefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	skipped, _ := res.SkippedTotal()
	return SyncConnection200JSONResponse{Connection: connectionJSON(res.Connection), Added: res.Added,
		Updated: res.Updated, Removed: res.Removed, Adopted: res.Adopted, Categorised: res.Categorised, Settled: res.Settled,
		Transfers: res.Transfers, Skipped: skipped}, nil
}

// EnableConnectionInvestments records the opt-in after the consent link and takes a first Holdings snapshot.
func (s Server) EnableConnectionInvestments(ctx context.Context, req EnableConnectionInvestmentsRequestObject) (EnableConnectionInvestmentsResponseObject, error) {
	c, err := s.connsOrErr()
	var conn connections.Connection
	if err == nil {
		conn, err = c.EnableInvestments(ctx, actor(ctx), req.ConnectionId)
	}
	if err != nil {
		code, body, err := connError(err)
		return EnableConnectionInvestmentsdefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return EnableConnectionInvestments200JSONResponse(connectionJSON(conn)), nil
}
