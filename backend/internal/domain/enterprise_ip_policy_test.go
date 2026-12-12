package domain

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestParseIPAllowlistNetwork(t *testing.T) {
	for raw, want := range map[string]string{
		"203.0.113.7":             "203.0.113.7/32",
		" 203.0.113.77/24 ":       "203.0.113.0/24",
		"2001:DB8::1":             "2001:db8::1/128",
		"2001:db8:0:0::/32":       "2001:db8::/32",
		"::ffff:198.51.100.7":     "198.51.100.7/32",
		"::ffff:198.51.100.0/120": "198.51.100.0/24",
		"::ffff:0:0/96":           "0.0.0.0/0",
		"0.0.0.0/0":               "0.0.0.0/0",
		"::/0":                    "::/0",
	} {
		got, err := ParseIPAllowlistNetwork(raw)
		if err != nil || got.String() != want {
			t.Errorf("%q: %v %v, want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "office", "203.0.113.0/33", "fe80::1%eth0", "fe80::/10%eth0", "::ffff:0:0/80", "203.0.113.0/24/1", "https://203.0.113.1", strings.Repeat("1", 65)} {
		if _, err := ParseIPAllowlistNetwork(raw); !errors.Is(err, ErrValidation) {
			t.Errorf("%q accepted: %v", raw, err)
		}
	}
}

func TestNormalizeIPAllowlist(t *testing.T) {
	out, allowAll, err := NormalizeIPAllowlist([]IPAllowlistEntry{{CIDR: "203.0.113.9/24", Label: " HQ "}, {CIDR: "203.0.113.0/24", Label: "again"}, {CIDR: "::ffff:203.0.113.0/120"}, {CIDR: "2001:db8::/32"}})
	if err != nil || allowAll || len(out) != 2 || out[0] != (IPAllowlistEntry{CIDR: "203.0.113.0/24", Label: "HQ"}) || out[1].CIDR != "2001:db8::/32" {
		t.Fatalf("%v %v %v", out, allowAll, err)
	}
	if _, allowAll, err = NormalizeIPAllowlist([]IPAllowlistEntry{{CIDR: "::/0"}}); err != nil || !allowAll {
		t.Fatal("::/0 is not allow-all", allowAll, err)
	}
	many := make([]IPAllowlistEntry, IPAllowlistMaxEntries+1)
	for i := range many {
		many[i] = IPAllowlistEntry{CIDR: "203.0.113.1"}
	}
	if _, _, err = NormalizeIPAllowlist(many); !errors.Is(err, ErrValidation) {
		t.Fatal("more than the cap", err)
	}
	if _, _, err = NormalizeIPAllowlist(many[:IPAllowlistMaxEntries]); err != nil {
		t.Fatal("the cap", err)
	}
	for _, private := range []string{"10.1.0.0/16", "192.168.1.1", "172.16.0.0/12", "100.64.0.0/10", "127.0.0.1", "169.254.0.0/16", "fd00::/8", "fe80::1", "::1", "::ffff:10.0.0.1", "224.0.0.1"} {
		if _, _, err = NormalizeIPAllowlist([]IPAllowlistEntry{{CIDR: private}}); !errors.Is(err, ErrValidation) {
			t.Fatalf("a private network %s: %v", private, err)
		}
	}
	// A network that only partly overlaps a private range is public.
	if _, _, err = NormalizeIPAllowlist([]IPAllowlistEntry{{CIDR: "8.0.0.0/6"}, {CIDR: "2000::/3"}}); err != nil {
		t.Fatal("a public network that holds private ones", err)
	}
	for _, label := range []string{strings.Repeat("x", IPAllowlistMaxLabel+1), "two\nlines"} {
		if _, _, err = NormalizeIPAllowlist([]IPAllowlistEntry{{CIDR: "10.0.0.1", Label: label}}); !errors.Is(err, ErrValidation) {
			t.Fatalf("label %q: %v", label, err)
		}
	}
}

func TestEnterpriseIPPolicyAllows(t *testing.T) {
	p := EnterpriseIPPolicy{Enabled: true, Entries: []IPAllowlistEntry{{CIDR: "203.0.113.0/24"}, {CIDR: "2001:db8::/32"}}}
	for address, want := range map[string]bool{
		"203.0.113.1": true, "::ffff:203.0.113.1": true, "2001:db8::1": true, "203.0.114.1": false, "::ffff:203.0.114.1": false,
		"2001:db9::1": false, "::203.0.113.1": false, "64:ff9b::203.0.113.1": false,
	} {
		if got := p.Allows(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s: %v, want %v", address, got, want)
		}
	}
	if p.Allows(netip.Addr{}) {
		t.Error("an undetermined address is allowed")
	}
	if (EnterpriseIPPolicy{Entries: p.Entries}).Enforced() || !p.Enforced() {
		t.Error("enforced")
	}
}

func TestValidateEnterpriseIPPolicy(t *testing.T) {
	p := EnterpriseIPPolicy{EnterpriseID: "ep_" + strings.Repeat("a", 32), Revision: NewID("ipp_"), Enabled: true, Entries: []IPAllowlistEntry{{CIDR: "203.0.113.0/24"}}, UpdatedBy: "u_1", UpdatedAt: time.Now()}
	if err := ValidateEnterpriseIPPolicy(p); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*EnterpriseIPPolicy){
		"not canonical": func(p *EnterpriseIPPolicy) { p.Entries = []IPAllowlistEntry{{CIDR: "203.0.113.7/24"}} },
		"duplicates":    func(p *EnterpriseIPPolicy) { p.Entries = append(p.Entries, p.Entries[0]) },
		"on and empty":  func(p *EnterpriseIPPolicy) { p.Entries = nil },
		"no revision":   func(p *EnterpriseIPPolicy) { p.Revision = "" },
	} {
		q := p
		q.Entries = append([]IPAllowlistEntry(nil), p.Entries...)
		change(&q)
		if err := ValidateEnterpriseIPPolicy(q); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
