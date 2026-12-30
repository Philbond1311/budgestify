package connector_test

import (
	"testing"
	"time"

	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/money"
)

func TestWindowReadsTheHistoryThenOverlaps(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct{ cursor, from string }{
		{"", "2026-08-20"},
		{"2026-11-10", "2026-11-03"},
		{"2025-01-01", "2026-08-20"}, // away for long: never before what the bank gives
	} {
		from, to, next, err := connector.Window(c.cursor, now, 90, 7)
		if err != nil || from != c.from || to != "2026-11-18" || next != to {
			t.Errorf("Window(%q) = %s %s %s %v, want from %s", c.cursor, from, to, next, err, c.from)
		}
	}
	if _, _, _, err := connector.Window("nope", now, 90, 7); err == nil {
		t.Error("want an error for a cursor that is not a date")
	}
}

func TestFillIDsTellsTwinsApartAndIsStable(t *testing.T) {
	eur := func(minor int64) money.Amount { a, _ := money.New(minor, "EUR"); return a }
	lines := func() []connector.Transaction {
		coffee := connector.Transaction{AccountID: "a", Date: "2026-11-02", Amount: eur(-250), Description: "Coffee"}
		return []connector.Transaction{coffee, {ID: "given", AccountID: "a", Date: "2026-11-02", Amount: eur(-250), Description: "Coffee"}, coffee}
	}
	a, b := lines(), lines()
	connector.FillIDs(a)
	b = append([]connector.Transaction{{AccountID: "a", Date: "2026-11-03", Amount: eur(-100), Description: "Newer"}}, b...)
	connector.FillIDs(b)
	if a[0].ID == "" || a[0].ID == a[2].ID || a[1].ID != "given" {
		t.Fatalf("ids = %q %q %q", a[0].ID, a[1].ID, a[2].ID)
	}
	if a[0].ID != b[1].ID || a[2].ID != b[3].ID {
		t.Fatal("a line's id changed when another one came")
	}
}

func TestSetRefusesAConnectorPutTogetherWrong(t *testing.T) {
	fake := connector.NewFake()
	red := connector.NewFakeRedirect(fake, "FR")
	good := connector.Entry{Info: connector.Info{ID: "a", Name: "A"}, Connector: fake}
	if err := (connector.Set{good}).Validate(); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]connector.Set{
		"twice":        {good, good},
		"id":           {{Info: connector.Info{ID: "a:b", Name: "A"}, Connector: fake}},
		"no name":      {{Info: connector.Info{ID: "a"}, Connector: fake}},
		"no countries": {{Info: connector.Info{ID: "a", Name: "A"}, Connector: red}},
		"country":      {{Info: connector.Info{ID: "a", Name: "A", Countries: []string{"fr"}}, Connector: red}},
	} {
		if s.Validate() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
