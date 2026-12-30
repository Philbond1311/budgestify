package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Rombond/budgestify/backend/internal/connections"
	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/money"
)

// A Connector that links by redirection runs beside the one with its own window, which nothing changes for.
func TestABankIsLinkedByRedirectionBesideThePlaidConnector(t *testing.T) {
	v1 := "/api/v1/connections"
	eur := func(minor int64) money.Amount { a, _ := money.New(minor, "EUR"); return a }
	banks := connector.NewFake()
	acc := connector.Account{ID: "cc", Name: "Compte", Mask: "0001", Type: "depository", Subtype: "checking", Currency: "EUR"}
	banks.AddItem("x", "bank-a", "Banque A", acc)
	banks.AddItem("y", "bank-b", "Banque B", connector.Account{ID: "other", Name: "Autre", Type: "depository", Currency: "EUR"})
	banks.Added("bank-a", connector.Transaction{ID: "t1", AccountID: "cc", Amount: eur(-1200), Date: "2026-11-02", Description: "Boulangerie"})
	red := connector.NewFakeRedirect(banks, "FR", connector.Bank{ID: "bank-a", Name: "Banque A"}, connector.Bank{ID: "bank-b", Name: "Banque B"})
	e, ann, bob := connectorUsers(t, connector.Set{
		{Info: connector.Info{ID: "plaid", Name: "Plaid"}, Connector: connector.NewFake()},
		{Info: connector.Info{ID: "red", Name: "Red", Countries: []string{"FR"}}, Connector: red},
	})

	post := func(c *http.Client, path string, body any) resp { return e.fromPage(c, path, body) }
	r := e.do(ann, "GET", "/api/v1/connectors", nil)
	e.expect(r, 200, "")
	if s := fmtJSON(r.list); !contains(s, `"flow":"token"`) || !contains(s, `"flow":"redirect"`) {
		t.Fatalf("connectors = %s", s)
	}
	if r = e.do(ann, "GET", "/api/v1/connectors/red/banks?country=FR", nil); len(r.list) != 2 {
		t.Fatalf("banks = %v", r.list)
	}
	e.expect(e.do(ann, "GET", "/api/v1/connectors/red/banks?country=DE", nil), 400, "bad_request")
	e.expect(e.do(ann, "GET", "/api/v1/connectors/plaid/banks?country=FR", nil), 404, "not_found")
	// a client that names no connector goes on with the first one
	if r = e.do(ann, "POST", v1+"/link-token", nil); r.status != 200 || r.body["connector"] != "plaid" {
		t.Fatalf("link token = %d %v", r.status, r.body)
	}

	// so does one that announces JSON and sends none, as before this route took a parameter
	req, _ := http.NewRequest("POST", e.url+v1+"/link-token", nil)
	req.Header.Set("Content-Type", "application/json")
	if res, err := ann.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("link token without a body = %v %v", res, err)
	} else {
		_ = res.Body.Close()
	}

	// login leaves for the bank and gives the query it comes back with
	login := func(body map[string]any) map[string]any {
		t.Helper()
		r := post(ann, v1+"/bank-logins", body)
		e.expect(r, 201, "")
		back, query, _ := strings.Cut(r.body["url"].(string), "?")
		if back != e.url+connections.ReturnPath {
			t.Fatalf("comes back on %s", back)
		}
		return map[string]any{"query": query}
	}
	e.expect(post(ann, v1+"/bank-logins", map[string]any{"connector": "red"}), 400, "bad_request")
	e.expect(e.do(ann, "POST", v1+"/bank-logins", map[string]any{"connector": "red", "bankId": "bank-a"}), 400, "bad_request") // no Origin: nowhere to come back to

	q := login(map[string]any{"connector": "red", "bankId": "bank-a"})
	e.expect(post(bob, v1+"/bank-logins/finish", q), 404, "not_found") // the state is ann's
	r = post(ann, v1+"/bank-logins/finish", q)
	e.expect(r, 200, "")
	conn := r.body["connection"].(map[string]any)
	id := conn["id"].(string)
	if conn["connector"] != "red" || conn["institutionName"] != "Banque A" {
		t.Fatalf("connection = %v", conn)
	}
	r = post(ann, v1+"/bank-logins/finish", q) // the page was reloaded
	if r.status != 200 || r.body["connection"].(map[string]any)["id"] != id || len(e.do(ann, "GET", v1, nil).list) != 1 {
		t.Fatalf("finished twice = %d %v", r.status, r.body)
	}

	// refused at the bank
	q = login(map[string]any{"connector": "red", "bankId": "bank-b"})
	r = post(ann, v1+"/bank-logins/finish", map[string]any{"query": q["query"].(string) + "&error=access_denied"})
	if r.status != 200 || r.body["finished"] != true || r.body["connection"] != nil {
		t.Fatalf("given up = %d %v", r.status, r.body)
	}

	e.expect(e.do(ann, "PUT", v1+"/"+id+"/accounts", map[string]any{"mappings": []any{map[string]any{"externalId": "cc", "newAccount": map[string]any{}}}}), 200, "")
	if r = e.do(ann, "POST", v1+"/"+id+"/sync", nil); r.status != 200 || r.body["added"] != 1.0 {
		t.Fatalf("sync = %d %v", r.status, r.body)
	}
	// the bank lists the line again, told differently: it is left as it is
	banks.Replace("bank-a", connector.Transaction{ID: "t1", AccountID: "cc", Amount: eur(-9900), Date: "2026-11-09", Description: "Boulangerie"})
	if r = e.do(ann, "POST", v1+"/"+id+"/sync", nil); r.status != 200 || r.body["added"] != 0.0 || r.body["updated"] != 0.0 || r.body["skipped"] != 0.0 {
		t.Fatalf("listed again = %d %v", r.status, r.body)
	}

	// the apps are sent to the web page, by the answer they already know
	e.expect(e.do(ann, "POST", v1+"/hosted-link", map[string]any{"connectionId": id}), 404, "not_found")
	e.expect(post(bob, v1+"/bank-logins", map[string]any{"connectionId": id}), 404, "not_found")

	// logging in again keeps the connection and its account, and revokes the old login
	r = post(ann, v1+"/bank-logins/finish", login(map[string]any{"connectionId": id}))
	e.expect(r, 200, "")
	conn = r.body["connection"].(map[string]any)
	if conn["id"] != id || conn["accounts"].([]any)[0].(map[string]any)["accountId"] == nil || len(red.Removed) != 1 {
		t.Fatalf("logged in again = %v, removed %v", conn, red.Removed)
	}
	if r = e.do(ann, "POST", v1+"/"+id+"/sync", nil); r.status != 200 || r.body["added"] != 0.0 {
		t.Fatalf("sync after the new login = %d %v", r.status, r.body)
	}
	e.expect(e.do(ann, "DELETE", v1+"/"+id, nil), 204, "")
}

// A new login that shows none of the connection's accounts is another customer's: the connection stays as it was.
func TestANewLoginToOtherAccountsIsRefused(t *testing.T) {
	v1 := "/api/v1/connections"
	banks := connector.NewFake()
	account := func(id string) connector.Account {
		return connector.Account{ID: id, Name: id, Type: "depository", Currency: "EUR"}
	}
	banks.AddItem("x", "bank-a", "Banque A", account("mine"))
	red := connector.NewFakeRedirect(banks, "FR", connector.Bank{ID: "bank-a", Name: "Banque A"})
	e, ann, _ := connectorUsers(t, connector.Set{{Info: connector.Info{ID: "red", Name: "Red", Countries: []string{"FR"}}, Connector: red}})
	finish := func(body map[string]any) resp {
		t.Helper()
		r := e.fromPage(ann, v1+"/bank-logins", body)
		e.expect(r, 201, "")
		u, _ := url.Parse(r.body["url"].(string))
		return e.fromPage(ann, v1+"/bank-logins/finish", map[string]any{"query": u.RawQuery})
	}
	r := finish(map[string]any{"connector": "red", "bankId": "bank-a"})
	e.expect(r, 200, "")
	id := r.body["connection"].(map[string]any)["id"].(string)
	banks.AddItem("x", "bank-a", "Banque A", account("theirs"))
	e.expect(finish(map[string]any{"connectionId": id}), 409, "conflict")
	if len(red.Removed) != 1 {
		t.Fatalf("the refused login was not revoked: %v", red.Removed)
	}
	// no connector has a window: a client that asks for one is told so
	e.expect(e.do(ann, "POST", v1+"/link-token", nil), 404, "not_found")
}

// connectorUsers is ledgerUsers on a server that runs these connectors.
func connectorUsers(t *testing.T, set connector.Set) (*env, *http.Client, *http.Client) {
	t.Helper()
	if err := set.Validate(); err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, envCfg{connectors: set})
	ann, bob := e.client(), e.client()
	e.expect(e.do(ann, "POST", "/api/v1/auth/register", reg("ann", "correct horse", "")), 201, "")
	e.expect(e.do(bob, "POST", "/api/v1/auth/register", reg("bob", "correct horse", e.invite(ann, nil))), 201, "")
	return e, ann, bob
}

// fromPage is do for a POST of the web app: with the Origin a browser sends.
func (e *env) fromPage(c *http.Client, path string, body any) resp {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.url+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", e.url)
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	r := resp{status: res.StatusCode, header: res.Header}
	_ = json.NewDecoder(res.Body).Decode(&r.body)
	return r
}
