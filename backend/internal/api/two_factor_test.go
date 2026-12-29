package api_test

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // the algorithm of authenticator apps
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// appCode is what an authenticator app shows for a secret (RFC 6238), written apart from the server's.
func appCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	h := mac.Sum(nil)
	o := h[19] & 15
	n := (int(h[o])&127)<<24 | int(h[o+1])<<16 | int(h[o+2])<<8 | int(h[o+3])
	return fmt.Sprintf("%06d", n%1000000)
}

const twoFactorPath = "/api/v1/me/two-factor"

// turnOn turns Two-factor on for the User of c.
func (e *env) turnOn(c *http.Client, password string) (secret string, codes []any) {
	e.t.Helper()
	r := e.do(c, "POST", twoFactorPath, map[string]any{"currentPassword": password})
	e.expect(r, 200, "")
	secret = r.body["secret"].(string)
	if uri := r.body["uri"].(string); !strings.HasPrefix(uri, "otpauth://totp/Budgestify:") || !strings.Contains(uri, "secret="+secret) {
		e.t.Fatalf("uri = %s", uri)
	}
	r = e.do(c, "POST", twoFactorPath+"/confirm", map[string]any{"code": appCode(e.t, secret, e.clock.now())})
	e.expect(r, 200, "")
	return secret, r.body["codes"].([]any)
}

func TestAPasswordAloneDoesNotLogInWithTwoFactor(t *testing.T) {
	e, ann, _ := ledgerUsers(t)
	e.expect(e.do(ann, "POST", twoFactorPath, map[string]any{"currentPassword": "not-my-password"}), 403, "invalid_credentials")
	e.expect(e.do(ann, "POST", twoFactorPath+"/confirm", map[string]any{"code": "123456"}), 409, "conflict") // not started
	secret, codes := e.turnOn(ann, testPassword)
	if len(codes) != 10 {
		t.Fatalf("codes = %v", codes)
	}
	e.expect(e.do(ann, "POST", twoFactorPath, map[string]any{"currentPassword": testPassword}), 409, "conflict")

	login := func(password, code string) resp {
		b := map[string]any{"login": "ann", "password": password}
		if code != "" {
			b["code"] = code
		}
		return e.do(e.client(), "POST", "/api/v1/auth/login", b)
	}
	for range 8 { // the right password without a code is not a failure
		e.expect(login(testPassword, ""), 403, "code_required")
	}
	e.expect(login("not-my-password", ""), 401, "invalid_credentials")                    // nothing says that Two-factor is on
	e.expect(login(testPassword, appCode(t, secret, e.clock.now())), 401, "code_invalid") // spent when it was turned on
	e.clock.advance(time.Minute)
	now := appCode(t, secret, e.clock.now())
	e.expect(login(testPassword, now[:3]+" "+now[3:]), 200, "")
	e.expect(login(testPassword, now), 401, "code_invalid") // once
	e.expect(login(testPassword, appCode(t, secret, e.clock.now().Add(-5*time.Minute))), 401, "code_invalid")
	recovery := codes[0].(string)
	e.expect(login(testPassword, strings.ToLower(recovery)), 200, "")
	e.expect(login(testPassword, recovery), 401, "code_invalid")
	if n := e.do(ann, "GET", twoFactorPath, nil).body["recoveryCodesLeft"]; n != float64(9) {
		t.Fatalf("left = %v", n)
	}
	// native apps too
	a := map[string]any{"login": "ann", "password": testPassword, "deviceName": "phone"}
	e.clock.advance(20 * time.Minute)
	e.expect(e.do(e.client(), "POST", "/api/v1/auth/app/login", a), 403, "code_required")
	a["code"] = appCode(t, secret, e.clock.now())
	e.expect(e.do(e.client(), "POST", "/api/v1/auth/app/login", a), 200, "")
}

func TestTwoFactorCodesCannotBeGuessed(t *testing.T) {
	e, ann, _ := ledgerUsers(t)
	secret, _ := e.turnOn(ann, testPassword)
	refused := 0
	for range 30 { // over hours: the limit of the login alone would forget
		e.clock.advance(10 * time.Minute)
		r := e.do(e.client(), "POST", "/api/v1/auth/login", map[string]any{"login": "ann", "password": testPassword, "code": "WRONG"})
		if r.status == 429 {
			refused++
		}
	}
	if refused != 10 {
		t.Fatalf("refused = %d", refused)
	}
	r := e.do(e.client(), "POST", "/api/v1/auth/login", map[string]any{"login": "ann", "password": testPassword, "code": appCode(t, secret, e.clock.now())})
	e.expect(r, 429, "rate_limited")
}

// An Admin who resets a password still does not get in, and the User is told.
func TestAPasswordResetLeavesTwoFactorOn(t *testing.T) {
	e, ann, bob := ledgerUsers(t)
	secret, _ := e.turnOn(bob, testPassword)
	id := e.do(bob, "GET", "/api/v1/me", nil).body["id"].(string)
	e.expect(e.do(bob, "POST", "/api/v1/notifications/channels", map[string]any{"kind": "ntfy", "target": "bobs-topic-1234", "enabled": true}), 201, "")
	r := e.do(ann, "POST", "/api/v1/users/"+id+"/password-reset", nil)
	e.expect(r, 201, "")
	e.notify.Wait()
	if got := e.out.take(); len(got) != 1 || !strings.Contains(got[0], "password_reset_created") {
		t.Fatalf("alerts = %v", got)
	}
	e.expect(e.do(e.client(), "POST", "/api/v1/auth/password-reset", map[string]any{"token": r.body["token"], "password": pw2}), 204, "")
	in := map[string]any{"login": "bob", "password": pw2}
	e.expect(e.do(e.client(), "POST", "/api/v1/auth/login", in), 403, "code_required")
	e.clock.advance(time.Minute)
	in["code"] = appCode(t, secret, e.clock.now())
	c := e.client()
	e.expect(e.do(c, "POST", "/api/v1/auth/login", in), 200, "")
	// turned off: the password is enough again
	off := map[string]any{"currentPassword": pw2, "code": "000000"}
	e.expect(e.do(c, "POST", twoFactorPath+"/disable", off), 403, "code_invalid")
	e.clock.advance(time.Minute)
	off["code"] = appCode(t, secret, e.clock.now())
	e.expect(e.do(c, "POST", twoFactorPath+"/disable", off), 204, "")
	e.expect(e.do(e.client(), "POST", "/api/v1/auth/login", map[string]any{"login": "bob", "password": pw2}), 200, "")
}

func TestAServerCanRequireTwoFactor(t *testing.T) {
	e := newEnvWith(t, envCfg{oidc: true, autoCreate: true, requireTwoFactor: true})
	ann := e.client()
	e.expect(e.do(ann, "POST", "/api/v1/auth/register", reg("ann", testPassword, "")), 201, "")
	for _, path := range []string{"/accounts", "/transactions", "/households", "/users", "/connections", "/net-worth"} {
		e.expect(e.do(ann, "GET", "/api/v1"+path, nil), 403, "two_factor_required")
	}
	e.expect(e.do(ann, "GET", "/api/v1/me", nil), 200, "")
	e.expect(e.do(ann, "GET", "/api/v1/me/sessions", nil), 200, "")
	e.turnOn(ann, testPassword)
	e.expect(e.do(ann, "GET", "/api/v1/accounts", nil), 200, "")
}
