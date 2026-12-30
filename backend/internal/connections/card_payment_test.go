package connections_test

import (
	"testing"
	"time"

	"github.com/Rombond/budgestify/backend/internal/connections"
	"github.com/Rombond/budgestify/backend/internal/connector"
	"github.com/Rombond/budgestify/backend/internal/ledger"
	"github.com/Rombond/budgestify/backend/internal/portfolio"
)

// Paying a card from a chequing account must leave no Drift behind on either (ADR 0018). Synthetic data only.

type cardFixture struct {
	*fixture
	chq, card ledger.Account
	conn      connections.Connection
}

// newCardFixture is a chequing account holding 1000.00 and a card owing 500.00, both agreeing with the bank.
func newCardFixture(t *testing.T) *cardFixture {
	f := newFixture(t)
	open := func(name string, typ ledger.AccountType, minor int64) ledger.Account {
		return ok[ledger.Account](t)(f.led.CreateAccount(ctx, "ann", ledger.AccountInput{Name: name, Type: typ,
			Currency: "CAD", OpeningBalance: cad(minor)}))
	}
	c := &cardFixture{fixture: f, chq: open("Everyday", ledger.Checking, 100000), card: open("Card", ledger.CreditCard, -50000)}
	f.bank.AddItem("public-pay", "pay", "Example Credit Union",
		connector.Account{ID: "chq", Name: "Everyday", Type: "depository", Currency: "CAD", Balance: bal(100000)},
		connector.Account{ID: "card", Name: "Card", Type: "credit", Currency: "CAD", Balance: bal(-50000)})
	c.conn = ok[connections.Connection](t)(f.svc.Create(ctx, "ann", "", "public-pay"))
	c.conn = ok[connections.Connection](t)(f.svc.MapAccounts(ctx, "ann", c.conn.ID, []connections.Mapping{
		{ExternalID: "chq", AccountID: c.chq.ID}, {ExternalID: "card", AccountID: c.card.ID}}))
	c.syncs()
	return c
}

// syncs runs enough syncs, over enough time, for a Drift to be flagged.
func (c *cardFixture) syncs() {
	c.t.Helper()
	for range 3 {
		ok[connections.SyncResult](c.t)(c.sync("ann", c.conn.ID))
		c.advance(13 * time.Hour)
	}
}

func (c *cardFixture) day() string { return c.clock().Format(time.DateOnly) }

func (c *cardFixture) check(id string, drift int64, flagged bool) {
	c.t.Helper()
	got := c.acct("ann", id)
	if got.Bank == nil || got.Bank.Drift.Minor() != drift || got.Bank.Persistent != flagged {
		c.t.Errorf("%s: balance %d, bank %+v; want drift %d flagged %v", got.Name, got.Balance.Minor(), got.Bank, drift, flagged)
	}
}

func TestATypedCardPaymentIsAdoptedWhateverTheBankCallsIt(t *testing.T) {
	c := newCardFixture(t)
	day := c.day()
	tr := ok[ledger.Transfer](t)(c.led.Transfer(ctx, "ann", ledger.TransferInput{FromAccountID: c.chq.ID, ToAccountID: c.card.ID,
		Amount: cad(50000), Date: ledger.Date(day), Description: "Paiement carte"}))
	posted := c.clock().AddDate(0, 0, 3).Format(time.DateOnly)
	c.bank.Added("pay", tx("out", "chq", -50000, day, "BILL PYMT 0042"), tx("in", "card", 50000, posted, "PAYMENT THANK YOU"))
	c.bank.SetBalance("pay", "chq", bal(50000))
	c.bank.SetBalance("pay", "card", bal(0))
	c.advance(72 * time.Hour)
	c.syncs()
	c.check(c.chq.ID, 0, false)
	c.check(c.card.ID, 0, false)
	for _, id := range []string{c.chq.ID, c.card.ID} {
		if ls := c.lines("ann", id); len(ls) != 1 || ls[0].TransferID != tr.ID {
			t.Errorf("lines = %+v, want only the typed leg", ls)
		}
	}
}

func TestACardPaymentTheBankCountsBeforePostingItIsInTheBalance(t *testing.T) {
	c := newCardFixture(t)
	day := c.day()
	p := tx("p-in", "card", 50000, day, "PAYMENT THANK YOU")
	p.Pending = true
	buy := tx("p-buy", "card", -1200, day, "CAFE")
	buy.Pending = true
	c.bank.Added("pay", p, buy)
	ok[connections.SyncResult](t)(c.sync("ann", c.conn.ID))
	// the bank does not count them yet: neither does the balance
	if got := c.acct("ann", c.card.ID); got.Balance.Minor() != -50000 {
		t.Errorf("balance %d before the bank counts the payment", got.Balance.Minor())
	}

	c.bank.SetBalance("pay", "card", bal(0))
	c.syncs()
	c.check(c.card.ID, 0, false)
	if got := c.acct("ann", c.card.ID); got.Balance.Minor() != 0 || got.Bank.AlignOpening.Minor() != -50000 {
		t.Errorf("balance %d, aligning would set %d", got.Balance.Minor(), got.Bank.AlignOpening.Minor())
	}
	worth := portfolio.New(c.st, c.led, portfolio.Options{Now: c.clock})
	if nw := ok[portfolio.NetWorth](t)(worth.NetWorth(ctx, "ann", "", "", "CAD")); nw.Liabilities.Minor() != 0 || nw.Total.Minor() != 100000 {
		t.Errorf("net worth = %+v", nw)
	}
	if err := c.led.AlignBalance(ctx, "ann", c.card.ID); err != nil {
		t.Fatal(err)
	}

	// a line typed today, that the bank does not know yet, does not take the payment back out
	typed := ok[ledger.Transaction](t)(c.led.Record(ctx, "ann", ledger.TransactionInput{AccountID: c.card.ID, Amount: cad(-700),
		Date: ledger.Date(c.day()), Description: "Lunch"}))
	c.check(c.card.ID, -700, false)
	if err := c.led.Delete(ctx, "ann", typed.ID); err != nil {
		t.Fatal(err)
	}

	// posted: counted once
	c.bank.RemovedTx("pay", "p-in")
	c.bank.Added("pay", tx("in", "card", 50000, day, "PAYMENT THANK YOU"))
	ok[connections.SyncResult](t)(c.sync("ann", c.conn.ID))
	c.check(c.card.ID, 0, false)
	if got := c.acct("ann", c.card.ID); got.Balance.Minor() != 0 || got.OpeningBalance.Minor() != -50000 {
		t.Errorf("once posted: balance %d, opening %d", got.Balance.Minor(), got.OpeningBalance.Minor())
	}
}

func TestADifferenceThePendingLinesDoNotExplainIsStillFlagged(t *testing.T) {
	c := newCardFixture(t)
	p := tx("p-in", "card", 50000, c.day(), "PAYMENT THANK YOU")
	p.Pending = true
	c.bank.Added("pay", p)
	c.bank.SetBalance("pay", "card", bal(-300))
	c.syncs()
	c.check(c.card.ID, -49700, true)
}

func TestACardPaymentPostedOnOneSideOnlyIsNotFlaggedForAFewDays(t *testing.T) {
	c := newCardFixture(t)
	c.bank.Added("pay", tx("out", "chq", -50000, c.day(), "BILL PYMT 0042"))
	c.bank.SetBalance("pay", "chq", bal(50000))
	c.bank.SetBalance("pay", "card", bal(0)) // the card already counts it, its line comes later
	c.syncs()
	c.check(c.chq.ID, 0, false)
	c.check(c.card.ID, -50000, false)

	// aligning meanwhile keeps the payment out of the opening balance, or its line would make a new Drift
	if err := c.led.AlignBalance(ctx, "ann", c.card.ID); err != nil {
		t.Fatal(err)
	}
	if got := c.acct("ann", c.card.ID); got.OpeningBalance.Minor() != -50000 || got.Bank.AlignOpening.Minor() != -50000 {
		t.Errorf("aligned during the payment: opening %d, would set %d", got.OpeningBalance.Minor(), got.Bank.AlignOpening.Minor())
	}

	// the line never comes: after the wait it is a real Drift
	c.advance(6 * 24 * time.Hour)
	c.syncs()
	c.check(c.card.ID, -50000, true)
}

func TestATypedCardPaymentIsNotMistakenForAPurchase(t *testing.T) {
	c := newCardFixture(t)
	day := c.day()
	ok[ledger.Transfer](t)(c.led.Transfer(ctx, "ann", ledger.TransferInput{FromAccountID: c.chq.ID, ToAccountID: c.card.ID,
		Amount: cad(50000), Date: ledger.Date(day), Description: "Paiement carte"}))
	shop := tx("tv", "chq", -50000, day, "ELECTRONICS SHOP")
	shop.CategoryPrimary, shop.CategoryDetailed = "GENERAL_MERCHANDISE", "GENERAL_MERCHANDISE_ELECTRONICS"
	c.bank.Added("pay", shop)
	ok[connections.SyncResult](t)(c.sync("ann", c.conn.ID))
	if ls := c.lines("ann", c.chq.ID); len(ls) != 2 {
		t.Errorf("a purchase took the place of the payment: %+v", ls)
	}
}
