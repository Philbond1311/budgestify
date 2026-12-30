package config

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestPlaidCountries(t *testing.T) {
	t.Setenv("BUDGESTIFY_ENV_FILE", filepath.Join(t.TempDir(), "none"))
	for _, c := range []struct {
		env  string
		want []string // nil: refused
	}{{"", []string{"CA", "US"}}, {"fr, DE", []string{"FR", "DE"}}, {"France", nil}, {"FR,", nil}} {
		t.Setenv("PLAID_COUNTRY_CODES", c.env)
		got, err := Load()
		if (err != nil) != (c.want == nil) || (err == nil && !slices.Equal(got.Plaid.Countries, c.want)) {
			t.Errorf("%q = %v, %v; want %v", c.env, got.Plaid.Countries, err, c.want)
		}
	}
}
