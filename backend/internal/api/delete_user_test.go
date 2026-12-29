package api_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rombond/budgestify/backend/internal/connector"
)

// holds reports which of words the database still holds anywhere: a backup is written afresh, without freed pages.
func (e *env) holds(words ...string) []string {
	e.t.Helper()
	file := filepath.Join(e.t.TempDir(), "copy.db")
	if err := e.st.Backup(context.Background(), file); err != nil {
		e.t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, w := range words {
		if bytes.Contains(raw, []byte(w)) {
			out = append(out, w)
		}
	}
	return out
}

func TestDeletingAUserKeepsWhatTheyShared(t *testing.T) {
	h := newSharingHome(t)
	e := h.e
	post := func(path string, body map[string]any) string {
		t.Helper()
		r := e.do(h.bob, "POST", v1+path, body)
		e.expect(r, 201, "")
		id, _ := r.body["id"].(string)
		return id
	}
	// what is bob's alone
	private := post("/transactions", map[string]any{"accountId": h.bobAcc, "amount": eurJSON("-1234"), "date": "2026-11-10",
		"description": "zzprivateline", "note": "zzprivatenote"})
	e.expect(e.do(h.bob, "PUT", v1+"/transactions/"+private, map[string]any{"accountId": h.bobAcc, "amount": eurJSON("-1234"),
		"date": "2026-11-10", "description": "zzrenamedline"}), 200, "")
	second := h.account(t, h.bob, "", "zzsecondaccount", "EUR")
	post("/transfers", map[string]any{"fromAccountId": h.bobAcc, "toAccountId": second, "amount": eurJSON("300"), "date": "2026-11-10",
		"description": "zzowntransfer"})
	post("/categories", map[string]any{"name": "zzcategory", "kind": "expense"})
	solo := e.do(h.bob, "POST", v1+"/households", map[string]any{"name": "zzsolohome", "referenceCurrency": "EUR"})
	e.expect(solo, 201, "")
	soloAcc := h.account(t, h.bob, solo.body["id"].(string), "zzsolojoint", "EUR")
	post("/transactions", map[string]any{"accountId": soloAcc, "amount": eurJSON("-50"), "date": "2026-11-10", "description": "zzsololine"})
	post("/transfers", map[string]any{"fromAccountId": second, "toAccountId": soloAcc, "amount": eurJSON("20"), "date": "2026-11-10",
		"description": "zzsolotransfer"})
	e.bank.AddItem("p", "item-bob", "zzbank", connector.Account{ID: "a", Name: "zzbankaccount", Type: "depository", Currency: "EUR"})
	post("/connections", map[string]any{"publicToken": "p"})
	inv := h.invAccount(t, h.bob, "", "zzinvest", "tfsa", "CAD")
	sec := post("/securities", map[string]any{"symbol": "ZZSEC", "name": "zzsecurity", "currency": "CAD", "kind": "etf"})
	e.expect(e.do(h.bob, "POST", v1+"/accounts/"+inv+"/operations", map[string]any{"kind": "buy", "securityId": sec, "quantity": "10",
		"price": "10", "date": "2026-11-10"}), 201, "")

	// what is Shared: a line on bob's own Account, and one of ann's
	shared := h.shared(t, h.bob, h.bobAcc, "-1000", "2026-11-18")
	h.shared(t, h.ann, h.annAcc, "-600", "2026-11-18")
	h.wantNets(t, "-200", "200")

	bob := v1 + "/users/" + h.bobID
	e.expect(e.do(h.bob, "DELETE", bob, nil), 403, "forbidden")
	e.expect(e.do(h.ann, "DELETE", bob, nil), 409, "conflict") // not disabled
	e.expect(e.do(h.ann, "PUT", bob, map[string]any{"disabled": true}), 200, "")
	r := e.do(h.ann, "DELETE", bob, nil)
	e.expect(r, 409, "balance_not_settled")
	if strings.Contains(r.body["message"].(string), "2.00") {
		t.Fatalf("the refusal tells the balance: %v", r.body)
	}
	if len(e.bank.Removed) != 0 {
		t.Fatal("a refused deletion unlinked the bank")
	}
	e.expect(e.do(h.ann, "PUT", bob, map[string]any{"disabled": false}), 200, "")
	e.expect(e.do(h.bob, "POST", v1+"/auth/login", map[string]any{"login": "bob", "password": testPassword}), 200, "")
	// the joint Account pays bob back: a Transfer whose other leg is private, and which the balances still need afterwards
	post("/transfers", map[string]any{"fromAccountId": h.joint, "toAccountId": h.bobAcc, "amount": eurJSON("400"), "date": "2026-11-18",
		"description": "zzpaidback"})
	h.wantNets(t, "0", "0")

	e.clock.advance(24 * time.Hour) // whoever leaves does not count for the lines of that day
	e.expect(e.do(h.ann, "PUT", bob, map[string]any{"disabled": true}), 200, "")
	e.expect(e.do(h.ann, "DELETE", bob, nil), 204, "")
	e.expect(e.do(h.ann, "DELETE", bob, nil), 404, "not_found")
	e.expect(e.do(h.ann, "PUT", bob, map[string]any{"disabled": false}), 404, "not_found")

	if len(e.bank.Removed) != 1 {
		t.Fatalf("removed at the bank = %v", e.bank.Removed)
	}
	if left := e.holds("zzprivateline", "zzprivatenote", "zzrenamedline", "zzsecondaccount", "zzowntransfer", "zzcategory", "zzsolohome",
		"zzsolojoint", "zzsololine", "zzsolotransfer", "zzbank", "zzinvest", "zzsecurity", "ZZSEC"); left != nil {
		t.Fatalf("still in the database: %v", left)
	}
	if n := len(e.do(h.ann, "GET", v1+"/users", nil).list); n != 1 {
		t.Fatalf("users = %d", n)
	}
	// the Household still reads: the line, its author's name, and the same balances
	e.expect(e.do(h.ann, "GET", v1+"/transactions/"+shared, nil), 200, "")
	if nets, _ := h.nets(t, h.ann); nets[h.annID] != "0" {
		t.Fatalf("balances moved: %v", nets)
	}
	if name, err := e.st.LedgerRead().UserName(context.Background(), h.bobID); err != nil || name != "bob" {
		t.Fatalf("author = %q, %v", name, err)
	}
	if n := len(e.do(h.ann, "GET", v1+"/households/"+h.hh+"/members", nil).list); n != 1 {
		t.Fatalf("members = %d", n)
	}
	// the login is free again, for someone who gets none of it
	e.expect(e.do(e.client(), "POST", v1+"/auth/login", map[string]any{"login": "bob", "password": testPassword}), 401, "invalid_credentials")
	other := e.client()
	e.expect(e.do(other, "POST", v1+"/auth/register", reg("bob", testPassword, e.invite(h.ann, nil))), 201, "")
	if n := len(e.do(other, "GET", v1+"/accounts", nil).list); n != 0 {
		t.Fatalf("the new bob has %d accounts", n)
	}
	if err := e.portfolio.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingTheOnlyAdminOfAHouseholdLeavesItOne(t *testing.T) {
	h := newSharingHome(t)
	e := h.e
	// bob's own Household, where ann is a plain Member
	r := e.do(h.bob, "POST", v1+"/households", map[string]any{"name": "Cabin", "referenceCurrency": "EUR"})
	e.expect(r, 201, "")
	cabin := v1 + "/households/" + r.body["id"].(string)
	e.expect(e.do(h.bob, "POST", cabin+"/invitations", map[string]any{"login": "ann"}), 202, "")
	inv := e.do(h.ann, "GET", v1+"/me/household-invitations", nil).list[0].(map[string]any)["id"].(string)
	e.expect(e.do(h.ann, "POST", v1+"/me/household-invitations/"+inv+"/accept", nil), 200, "")
	e.expect(e.do(h.ann, "PUT", v1+"/users/"+h.bobID, map[string]any{"disabled": true}), 200, "")
	e.expect(e.do(h.ann, "DELETE", v1+"/users/"+h.bobID, nil), 204, "")
	ms := e.do(h.ann, "GET", cabin+"/members", nil).list
	if len(ms) != 1 || ms[0].(map[string]any)["role"] != "admin" {
		t.Fatalf("members = %v", ms)
	}
}
