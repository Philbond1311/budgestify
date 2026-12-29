package api

import (
	"context"
	"net/http"
	"strings"
)

// withoutTwoFactor are the private operations of a User who still has to turn Two-factor on: their security settings. A new
// route is closed to them unless added here.
var withoutTwoFactor = map[string]bool{
	"GetMe": true, "GetTwoFactor": true, "StartTwoFactor": true, "ConfirmTwoFactor": true, "ChangePassword": true,
	"ListSessions": true, "EndSession": true, "EndOtherSessions": true, "ListIdentities": true, "UnlinkIdentity": true, "OidcLink": true,
}

// requireTwoFactor answers 403 to a User who has to turn Two-factor on first.
func (s Server) requireTwoFactor(f StrictHandlerFunc, op string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		if u, ok := currentUser(ctx); ok && !publicOperations[op] && !withoutTwoFactor[op] && s.auth.MustTurnOnTwoFactor(u) {
			writeError(w, http.StatusForbidden, "two_factor_required", "turn two-factor on first, in the security settings")
			return nil, nil
		}
		return f(ctx, w, r, req)
	}
}

// twoFactorError is authError for a request whose session is fine: a 401 would send the client to the login screen.
func twoFactorError(ctx context.Context, err error) (int, Error, error) {
	retryAfter(ctx, err)
	code, body, err := authError(err)
	if code == http.StatusUnauthorized {
		code = http.StatusForbidden
	}
	return code, body, err
}

// GetTwoFactor is the state of the current User's Two-factor.
func (s Server) GetTwoFactor(ctx context.Context, _ GetTwoFactorRequestObject) (GetTwoFactorResponseObject, error) {
	u, _ := currentUser(ctx)
	t, err := s.auth.TwoFactorState(ctx, u)
	if err != nil {
		return nil, err
	}
	return GetTwoFactor200JSONResponse{Enabled: t.Enabled, Required: t.Required, RecoveryCodesLeft: t.RecoveryCodesLeft}, nil
}

// StartTwoFactor makes the secret of an authenticator app.
func (s Server) StartTwoFactor(ctx context.Context, req StartTwoFactorRequestObject) (StartTwoFactorResponseObject, error) {
	u, _ := currentUser(ctx)
	secret, uri, err := s.auth.StartTwoFactor(ctx, u, s.sessionToken(ctx), deref(req.Body.CurrentPassword))
	if err != nil {
		code, body, err := twoFactorError(ctx, err)
		return StartTwoFactordefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return StartTwoFactor200JSONResponse{Secret: secret, Uri: uri}, nil
}

// ConfirmTwoFactor turns Two-factor on.
func (s Server) ConfirmTwoFactor(ctx context.Context, req ConfirmTwoFactorRequestObject) (ConfirmTwoFactorResponseObject, error) {
	u, _ := currentUser(ctx)
	codes, err := s.auth.ConfirmTwoFactor(ctx, u, req.Body.Code)
	if err != nil {
		code, body, err := twoFactorError(ctx, err)
		return ConfirmTwoFactordefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return ConfirmTwoFactor200JSONResponse{Codes: codes}, nil
}

// DisableTwoFactor turns Two-factor off.
func (s Server) DisableTwoFactor(ctx context.Context, req DisableTwoFactorRequestObject) (DisableTwoFactorResponseObject, error) {
	u, _ := currentUser(ctx)
	if err := s.auth.DisableTwoFactor(ctx, u, s.sessionToken(ctx), deref(req.Body.CurrentPassword), req.Body.Code); err != nil {
		code, body, err := twoFactorError(ctx, err)
		return DisableTwoFactordefaultJSONResponse{StatusCode: code, Body: body}, err
	}
	return DisableTwoFactor204Response{}, nil
}

// browserName is a browser as the alert of a new login names it, from its User-Agent: "Firefox, Linux".
func browserName(agent string) string {
	pick := func(names ...[2]string) string {
		for _, n := range names {
			if strings.Contains(agent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	// the order matters: most of them also claim to be the next ones
	browser := pick([2]string{"Edg", "Edge"}, [2]string{"OPR/", "Opera"}, [2]string{"Firefox/", "Firefox"}, [2]string{"FxiOS/", "Firefox"},
		[2]string{"CriOS/", "Chrome"}, [2]string{"Chrome/", "Chrome"}, [2]string{"Safari/", "Safari"})
	system := pick([2]string{"iPhone", "iPhone"}, [2]string{"iPad", "iPad"}, [2]string{"Android", "Android"}, [2]string{"Windows", "Windows"},
		[2]string{"Mac OS X", "macOS"}, [2]string{"Linux", "Linux"})
	switch {
	case browser == "" && system == "":
		return "Browser"
	case browser == "" || system == "":
		return browser + system
	}
	return browser + ", " + system
}
