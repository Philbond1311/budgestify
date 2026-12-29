package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/Rombond/budgestify/backend/internal/connector"
)

func TestAnAppLinksABankOnTheProvidersPage(t *testing.T) {
	e, ann, bob := ledgerUsers(t)
	v1 := "/api/v1/connections"
	chq := connector.Account{ID: "chq", Name: "Everyday", Mask: "0001", Type: "depository", Subtype: "checking", Currency: "CAD"}
	e.bank.AddItem("public-1", "item-1", "Example Credit Union", chq)
	last := func() string { return e.bank.LinkTokens[len(e.bank.LinkTokens)-1] }
	start := func(body any) string {
		t.Helper()
		r := e.do(ann, "POST", v1+"/hosted-link", body)
		e.expect(r, 201, "")
		if r.body["url"] != "https://bank.invalid/"+last() || contains(fmtJSON(r.body), "access-") {
			t.Fatalf("hosted link = %v", r.body)
		}
		return v1 + "/hosted-link/" + r.body["id"].(string) + "/finish"
	}

	finish := start(nil)
	if o := e.bank.LinkOpts[0]; o.ReturnTo != "budgestify://banks" {
		t.Fatalf("options = %+v", o)
	}
	r := e.do(ann, "POST", finish, nil)
	e.expect(r, 200, "")
	if r.body["finished"] != false || r.body["connection"] != nil {
		t.Fatalf("still on the page = %v", r.body)
	}
	e.bank.FinishHosted(last(), "public-1")
	// someone else's flow is not theirs to finish
	e.expect(e.do(bob, "POST", finish, nil), 404, "not_found")
	r = e.do(ann, "POST", finish, nil)
	e.expect(r, 200, "")
	conn := r.body["connection"].(map[string]any)["id"].(string)
	// asked again (the answer was lost): the same connection, not a second one
	r = e.do(ann, "POST", finish, nil)
	e.expect(r, 200, "")
	if r.body["connection"].(map[string]any)["id"] != conn || len(e.do(ann, "GET", v1, nil).list) != 1 {
		t.Fatalf("asked twice = %v", r.body)
	}

	// the User gave up
	finish = start(nil)
	e.bank.FinishHosted(last())
	r = e.do(ann, "POST", finish, nil)
	e.expect(r, 200, "")
	if r.body["finished"] != true || r.body["connection"] != nil {
		t.Fatalf("given up = %v", r.body)
	}

	// logging in to the bank again keeps the connection; nobody does it for someone else
	e.expect(e.do(bob, "POST", v1+"/hosted-link", map[string]any{"connectionId": conn}), 404, "not_found")
	finish = start(map[string]any{"connectionId": conn})
	e.bank.FinishHosted(last())
	r = e.do(ann, "POST", finish, nil)
	e.expect(r, 200, "")
	if r.body["connection"].(map[string]any)["id"] != conn {
		t.Fatalf("logged in again = %v", r.body)
	}

	// the phone died before asking: the periodic sync finds the bank
	e.bank.AddItem("public-2", "item-2", "Second Bank", connector.Account{ID: "b", Name: "B", Mask: "0002", Type: "depository", Currency: "CAD"})
	finish = start(nil)
	e.bank.FinishHosted(last(), "public-2")
	e.clock.advance(6 * time.Minute)
	if err := e.conns.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.do(ann, "GET", v1, nil).list); n != 2 {
		t.Fatalf("%d connections after the periodic sync, want 2", n)
	}
	e.clock.advance(7 * time.Hour)
	e.expect(e.do(ann, "POST", finish, nil), 404, "not_found")
}
