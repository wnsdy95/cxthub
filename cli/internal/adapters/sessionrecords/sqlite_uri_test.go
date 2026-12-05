package sessionrecords

import (
	"net/url"
	"testing"
)

func TestSQLiteImmutableURINamesWindowsPathsAsSQLiteReadsThem(t *testing.T) {
	cases := map[string]string{
		`C:\Users\Jane Doe\.codex\state_5.sqlite`:         "file:///C:/Users/Jane%20Doe/.codex/state_5.sqlite?immutable=1",
		`C:\Users\Jos` + "\u00e9" + `\.codex\a#b?.sqlite`: "file:///C:/Users/Jos%C3%A9/.codex/a%23b%3F.sqlite?immutable=1",
	}
	for in, want := range cases {
		if got := sqliteImmutableURI(in, true); got != want {
			t.Errorf("sqliteImmutableURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSQLiteImmutableURIOnUnixIsWhatItAlwaysWas(t *testing.T) {
	for _, database := range []string{"/home/jane/.codex/state_5.sqlite", "/Users/Jane Doe/.codex/a#b?.sqlite", `/odd\name/state.sqlite`} {
		want := (&url.URL{Scheme: "file", Path: database}).String() + "?immutable=1"
		if got := sqliteImmutableURI(database, false); got != want {
			t.Errorf("sqliteImmutableURI(%q) = %q, want %q", database, got, want)
		}
	}
}
