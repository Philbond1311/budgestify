package main

import (
	"log/slog"

	"github.com/Rombond/budgestify/backend/internal/config"
	"github.com/Rombond/budgestify/backend/internal/connections"
	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/connector/plaid"
	"github.com/Rombond/budgestify/backend/internal/ledger"
	"github.com/Rombond/budgestify/backend/internal/portfolio"
	"github.com/Rombond/budgestify/backend/internal/secretbox"
	"github.com/Rombond/budgestify/backend/internal/store"
)

// connectors are the bank Connectors the settings turn on, in the order Users see them. A new adapter is added here
// (backend/internal/connector/CLAUDE.md).
func connectors(cfg config.Config) (connector.Set, error) {
	if cfg.FakeConnector {
		slog.Warn("bank connections use the FAKE development connectors: invented banks, no real one (BUDGESTIFY_CONNECTOR=fake)")
		return devConnectors(), nil
	}
	var set connector.Set
	if cfg.Plaid.Enabled() {
		c, err := plaid.New(plaid.Config{ClientID: cfg.Plaid.ClientID, Secret: cfg.Plaid.Secret, Env: cfg.Plaid.Env, CountryCodes: cfg.Plaid.Countries})
		if err != nil {
			return nil, err
		}
		slog.Info("bank connections on", "provider", "plaid", "env", cfg.Plaid.Env, "countries", cfg.Plaid.Countries)
		set = append(set, connector.Entry{Info: connector.Info{ID: "plaid", Name: "Plaid"}, Connector: c})
	}
	return set, set.Validate()
}

// bankConnections is the Bank connections service, or nil (feature off, logged) without any Connector.
func bankConnections(cfg config.Config, led *ledger.Service, st *store.Store, box *secretbox.Box, pf *portfolio.Service) (*connections.Service, error) {
	set, err := connectors(cfg)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		slog.Info("bank connections off: no connector is configured (PLAID_CLIENT_ID and PLAID_SECRET)")
		return nil, nil
	}
	return connections.New(st, led, set, box, connections.Options{Holdings: pf}), nil
}
