package api_test

import (
	"testing"
	"time"

	"github.com/Rombond/budgestify/backend/internal/connector"
)

func TestARuleSharesALineBecauseOfItsCategory(t *testing.T) {
	e, ann, _ := ledgerUsers(t)
	v1 := "/api/v1"
	hh := e.do(ann, "POST", v1+"/households", map[string]any{"name": "Home", "referenceCurrency": "CAD"}).body["id"].(string)
	category := func(body map[string]any) string {
		t.Helper()
		r := e.do(ann, "POST", v1+"/categories", body)
		e.expect(r, 201, "")
		return r.body["id"].(string)
	}
	food := category(map[string]any{"name": "My food"})
	market := category(map[string]any{"name": "My market", "parentId": food})
	fun := category(map[string]any{"name": "My fun"})
	home := category(map[string]any{"name": "Home food", "householdId": hh})
	rule := func(body map[string]any) resp { return e.do(ann, "POST", v1+"/categorisation-rules", body) }

	// it is a condition of rules that share, on one's own categories
	e.expect(rule(map[string]any{"name": "x", "fromCategoryId": food, "categoryId": fun}), 400, "bad_request")
	e.expect(rule(map[string]any{"name": "x", "fromCategoryId": home, "categoryId": home, "shareWithHouseholdId": hh}), 400, "bad_request")
	r := rule(map[string]any{"name": "food is ours", "fromCategoryId": food, "categoryId": home, "shareWithHouseholdId": hh})
	e.expect(r, 201, "")
	if r.body["fromCategoryId"] != food {
		t.Fatalf("rule = %v", r.body)
	}
	e.expect(rule(map[string]any{"name": "market", "contains": "MARKET", "categoryId": market}), 201, "")

	e.expect(e.do(ann, "PUT", v1+"/categorisation/settings", map[string]any{"autoApply": "off"}), 200, "")
	e.bank.AddItem("public-1", "item-1", "Example Credit Union", connector.Account{ID: "chq", Name: "Everyday", Mask: "0001", Type: "depository", Currency: "CAD"})
	conn := e.do(ann, "POST", v1+"/connections", map[string]any{"publicToken": "public-1"}).body["id"].(string)
	r = e.do(ann, "PUT", v1+"/connections/"+conn+"/accounts", map[string]any{"mappings": []any{map[string]any{"externalId": "chq", "newAccount": map[string]any{}}}})
	e.expect(r, 200, "")
	acc := r.body["accounts"].([]any)[0].(map[string]any)["accountId"].(string)
	e.bank.Added("item-1", bankTx(t, "t1", "chq", -5000, "2026-11-01", "MARKET NORTH"), bankTx(t, "t2", "chq", -900, "2026-11-02", "ZZQX"), bankTx(t, "t3", "chq", -800, "2026-11-03", "ZZQY"))
	e.clock.advance(2 * time.Minute)
	e.expect(e.do(ann, "POST", v1+"/connections/"+conn+"/sync", nil), 200, "")
	check := func(description string, shared bool, category any) map[string]any {
		t.Helper()
		l := lines(t, e, ann, acc)[description]
		if l["shared"] != shared || l["categoryId"] != category {
			t.Fatalf("%s = %v", description, l)
		}
		return l
	}
	// imported: a rule gave it a category under the one that is shared
	check("MARKET NORTH", true, home)

	// one line chosen by hand, one with several at once, whose run puts it back
	put := func(l map[string]any, category any, shared bool) {
		t.Helper()
		e.expect(e.do(ann, "PUT", v1+"/transactions/"+l["id"].(string), map[string]any{"accountId": acc, "amount": l["amount"], "date": l["date"],
			"description": l["description"], "categoryId": category, "shared": shared}), 200, "")
	}
	one := check("ZZQX", false, nil)
	put(one, food, false)
	one = check("ZZQX", true, home)
	r = e.do(ann, "POST", v1+"/categorisation/runs", map[string]any{"mode": "lines", "transactionIds": []any{check("ZZQY", false, nil)["id"]}, "categoryId": food})
	e.expect(r, 200, "")
	check("ZZQY", true, home)
	e.expect(e.do(ann, "POST", v1+"/categorisation/runs/"+r.body["runId"].(string)+"/undo", nil), 200, "")
	check("ZZQY", false, nil)

	// taken back by its User, in that very category: it stays private
	r = e.do(ann, "POST", v1+"/categorisation/runs", map[string]any{"mode": "share", "transactionIds": []any{one["id"]}, "categoryId": food})
	e.expect(r, 200, "")
	one = check("ZZQX", false, food)
	put(one, food, false)
	check("ZZQX", false, food)
}

func TestATransferLegTakesANoteAndTagsOfItsOwn(t *testing.T) {
	e, ann, bob := ledgerUsers(t)
	v1 := "/api/v1"
	hh := e.do(ann, "POST", v1+"/households", map[string]any{"name": "Home", "referenceCurrency": "EUR"}).body["id"].(string)
	e.expect(e.do(ann, "POST", v1+"/households/"+hh+"/invitations", map[string]any{"login": "bob"}), 202, "")
	inv := e.do(bob, "GET", v1+"/me/household-invitations", nil).list[0].(map[string]any)["id"].(string)
	e.expect(e.do(bob, "POST", v1+"/me/household-invitations/"+inv+"/accept", nil), 200, "")
	account := func(body map[string]any) string {
		body["type"], body["currency"], body["openingBalance"] = "checking", "EUR", eurJSON("0")
		r := e.do(ann, "POST", v1+"/accounts", body)
		e.expect(r, 201, "")
		return r.body["id"].(string)
	}
	mine, joint := account(map[string]any{"name": "Mine"}), account(map[string]any{"name": "Joint", "householdId": hh})
	r := e.do(ann, "POST", v1+"/transfers", map[string]any{"fromAccountId": mine, "toAccountId": joint, "amount": eurJSON("20000"), "date": "2026-11-12", "description": "top-up"})
	e.expect(r, 201, "")
	out, in := r.body["out"].(map[string]any)["id"].(string), r.body["in"].(map[string]any)["id"].(string)
	body := func(more map[string]any) map[string]any {
		b := map[string]any{"accountId": mine, "amount": eurJSON("-20000"), "date": "2026-11-12", "description": "top-up", "shared": false,
			"note": "for the present", "tags": []any{"gift"}}
		for k, v := range more {
			b[k] = v
		}
		return b
	}
	r = e.do(ann, "PUT", v1+"/transactions/"+out, body(nil))
	e.expect(r, 200, "")
	if r.body["note"] != "for the present" || len(r.body["tags"].([]any)) != 1 || r.body["transferId"] == nil {
		t.Fatalf("leg = %v", r.body)
	}
	// what ann wrote on her side is not told on the joint one
	r = e.do(bob, "GET", v1+"/transactions/"+in, nil)
	e.expect(r, 200, "")
	if r.body["note"] != "" || len(r.body["tags"].([]any)) != 0 || r.body["transferId"] == nil {
		t.Fatalf("other leg = %v", r.body)
	}
	for _, more := range []map[string]any{{"amount": eurJSON("-19999")}, {"date": "2026-11-13"}, {"description": "other"}, {"accountId": joint}, {"shared": true, "householdId": hh}} {
		e.expect(e.do(ann, "PUT", v1+"/transactions/"+out, body(more)), 409, "conflict")
	}
	e.expect(e.do(bob, "PUT", v1+"/transactions/"+out, body(nil)), 404, "not_found")
}
