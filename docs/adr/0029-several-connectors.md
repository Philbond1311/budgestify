# 0029 — Several Connectors, and banks linked by redirection

**Status:** accepted (2026-12-30). Extends 0008.

## Context

Plaid was the only aggregator, and a server ran one Connector. People in Europe ask for others: Plaid's Trial plan is for
the US and Canada. European open banking also works another way: the User picks the bank first, logs in on its page and comes
back with a code; the consent expires and is given again; most providers list a period instead of telling changes. Someone
must be able to add a provider without knowing the rest of the code.

## Decision

- **A server runs a `connector.Set`**: every Connector whose credentials are set. A Bank connection keeps the one it was
  made through (`provider`, there since 0008); one that no longer runs leaves its connections untouched, as before.
- **Small interfaces.** `Connector` is what all do (accounts, sync, remove). `TokenLinker` (Plaid) or `RedirectLinker` says how a
  bank is linked, `Investments` whether holdings are read. The service asks for the capability, never for a name.
- **Redirection:** `POST /connections/bank-logins` gives the bank's page; it comes back on `/settings/connections/return`, whose
  page posts the query to `/connections/bank-logins/finish`. The state is random, kept an hour, and only its User can finish
  it: nobody can be made to link someone else's bank. A GET still changes nothing (0003). The return address is the
  `Origin` of the request, already checked against the server's own: no setting to get wrong.
- **A new login replaces the Item** of the connection, which keeps its accounts, mappings and cursor. One that shows none of
  its accounts is refused, and the old login is revoked.
- **`Listed` lines** come from a period read again at each sync. They are imported once and then left alone: otherwise each sync
  would undo what a User changed, and count again what they deleted.
- **Plaid's words stay the common ones** for account types and categories: the ledger, the suggestions and stored data use them.
- `PLAID_COUNTRY_CODES` sets the countries Plaid Link offers (default `CA,US`, as before).

## Compatibility

Nothing changes for a server with Plaid alone: same routes, same requests to Plaid, same line ids; a request that names no
Connector gets the first with a window. Migration 064 only adds. The installed apps know nothing of `redirect`: the server answers
404 `not_found` to `hosted-link`, which they already take as "open the server's web page".

## Alternatives

- Plugins, or a sidecar per provider: another thing to install and secure, for adapters of a few hundred lines.
- A bank picker in the native apps: nicer, but it needs the return to reach the app. The web page works meanwhile.

## Consequences

- `backend/internal/connector/CLAUDE.md` tells how to add a provider.
- In an app, linking or renewing such a bank asks to log in to the web page first.
- A joint account is recognised between Members (0021) by what the providers tell of it, which two providers may tell differently.
