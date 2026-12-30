package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// Helpers for a provider that lists the transactions of a period and tells no changes (most of European open banking).

// Window is the period to read after cursor, as YYYY-MM-DD, and the cursor to give back once it was read whole. The first
// one goes back history days. The next ones start overlap days before the last one ended, since a bank may post a line
// late: give the lines in SyncPage.Listed.
func Window(cursor string, now time.Time, history, overlap int) (from, to, next string, err error) {
	to = now.UTC().Format(time.DateOnly)
	start := now.UTC().AddDate(0, 0, -history)
	if cursor != "" {
		last, err := time.Parse(time.DateOnly, cursor)
		if err != nil {
			return "", "", "", &Error{Code: "INVALID_CURSOR"}
		}
		if last = last.AddDate(0, 0, -overlap); last.After(start) {
			start = last
		}
	}
	return start.Format(time.DateOnly), to, to, nil
}

// FillIDs gives an ID to the transactions whose bank gives none, made of what the line says and, for equal lines of one
// day, their rank. Call it once on a whole Window, never page by page: the rank would start again.
func FillIDs(txs []Transaction) {
	rank := map[string]int{}
	for i, t := range txs {
		if t.ID != "" {
			continue
		}
		said := t.OriginalDescription
		if said == "" {
			said = t.Description
		}
		line := fmt.Sprintf("%q %s %d %s %q", t.AccountID, t.Date, t.Amount.Minor(), t.Amount.Currency().Code(), said)
		rank[line]++
		h := sha256.Sum256(fmt.Appendf(nil, "%s %d", line, rank[line]))
		txs[i].ID = "h-" + hex.EncodeToString(h[:16])
	}
}
