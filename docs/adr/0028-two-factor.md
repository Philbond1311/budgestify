# 0028 — Two-factor: authenticator app codes for password logins

**Status:** accepted (2026-12-28). Extends 0003 and 0023.

## Context

A server open to the Internet guards bank data with a password alone, and an Admin can reset anyone's. OIDC brings the
provider's second factor, but not everyone has an account there.

## Decision

- **Two-factor** is TOTP (RFC 6238, SHA-1, 6 digits, 30 s: what every authenticator app assumes), one step of clock drift
  either way, plus 10 **Recovery codes** of 80 bits. The secret is sealed with the server's key; Recovery codes are stored hashed.
- The login sends the code with the password. Without it, the right password answers 403 `code_required` and the client asks
  for the code: no half-open session to keep. It is not a 401, which tools like fail2ban count as a failure.
- A code works once. Wrong ones count in the login's limits, and at most 20 per User and day: enough for a person, hopeless
  for guessing 6 digits.
- **A password reset leaves it on**: an Admin who resets a password does not get in. Only `budgestify reset-password`, on the
  server, turns it off, for someone who lost both the phone and the Recovery codes.
- An OIDC login does not ask for it: the provider has its own.
- `BUDGESTIFY_REQUIRE_TWO_FACTOR=on` asks it of every User who has a password. Until then they only reach their security
  settings (an allowlist: a new route is closed). It follows the password, not the login used: a password is a way in even for
  someone who usually comes through the provider.
- The User is told of every login, browsers included, and of a reset link made for them, at its creation: its use turns
  their channels off.

## Alternatives

- Codes by e-mail: the server would need to send mail, and whoever has the mailbox has the account.
- Passkeys: better against phishing, but they need work in three clients and tie each self-hosted domain to the apps. Later, maybe.
- A setting that turns passwords off: people without an account at the provider could not log in.

## Consequences

Linking an identity or changing the password asks for the password, not a code: it takes an open session already. The apps
log in with a code; turning Two-factor on or off is done in the web app.
