package connector

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// Info describes a Connector to the server and its Users.
type Info struct {
	// ID is stored with every connection and in every imported line's id: it never changes.
	ID string
	// Name is the provider's own, as Users read it.
	Name string
	// Countries are the ISO 3166-1 alpha-2 codes a RedirectLinker has banks in.
	Countries []string
	// StateParam is the query parameter of the return URL that brings LoginRequest.State back (default "state").
	StateParam string
	// SyncInterval is the time between two periodic syncs of a connection (0: the server's default), for a provider that
	// counts the reads made without the User.
	SyncInterval time.Duration
}

// Entry is a Connector the server runs.
type Entry struct {
	Info
	Connector Connector
}

// Set is every Connector the server runs, in the order Users see them.
type Set []Entry

var (
	idFormat      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	countryFormat = regexp.MustCompile(`^[A-Z]{2}$`)
)

// Validate reports a mistake in the way the Set was put together.
func (s Set) Validate() error {
	seen := map[string]bool{}
	for _, e := range s {
		_, token := e.Connector.(TokenLinker)
		_, redirect := e.Connector.(RedirectLinker)
		switch {
		case !idFormat.MatchString(e.ID):
			return fmt.Errorf("connector %q: the id must be lowercase letters, digits and dashes, 32 at most", e.ID)
		case seen[e.ID]:
			return fmt.Errorf("connector %q is declared twice", e.ID)
		case e.Name == "":
			return fmt.Errorf("connector %q has no name", e.ID)
		case token == redirect:
			return fmt.Errorf("connector %q must be exactly one of TokenLinker and RedirectLinker", e.ID)
		case redirect && len(e.Countries) == 0:
			return fmt.Errorf("connector %q has no countries", e.ID)
		case slices.ContainsFunc(e.Countries, func(c string) bool { return !countryFormat.MatchString(c) }):
			return fmt.Errorf("connector %q: countries are two capital letters", e.ID)
		}
		seen[e.ID] = true
	}
	return nil
}

// Get is the Connector of that id.
func (s Set) Get(id string) (Entry, bool) {
	for _, e := range s {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// IDs lists the Connectors' ids.
func (s Set) IDs() []string {
	out := make([]string, 0, len(s))
	for _, e := range s {
		out = append(out, e.ID)
	}
	return out
}

// Bank is a bank of a RedirectLinker. ID is the adapter's own and says everything StartLogin needs, the country included
// (191 characters at most).
type Bank struct {
	ID, Name string
}

// LoginRequest is a login to open. State is to be carried by the provider and brought back in ReturnURL's query.
type LoginRequest struct {
	UserID, BankID, State, ReturnURL string
}

// Login is a login to finish on the bank's page at URL. Token is what FinishLogin needs to know of it ("" when the query
// is enough); it is stored sealed.
type Login struct {
	URL, Token string
}
