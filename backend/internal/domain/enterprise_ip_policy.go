package domain

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
)

// An enterprise's IP allowlist: while it is on, repository reads and writes
// on a repository of one of the enterprise's organizations are refused to
// any client whose address is outside the list. Reads that a public
// repository grants to everyone are not restricted: anyone can read them from
// anywhere. The list holds IPv4 and IPv6 networks in CIDR form; a single
// address is a /32 or /128 network. An IPv4 address carried in IPv6 form
// (::ffff:a.b.c.d) is the IPv4 address, in the list and in a request.

var (
	// ErrEnterpriseIPNotAllowed refuses a repository request from an address
	// outside the enterprise's IP allowlist.
	ErrEnterpriseIPNotAllowed = errors.New("this repository's enterprise accepts connections only from its approved networks")
	// ErrIPPolicyUnavailable answers when the server keeps no IP allowlists
	// (the development FS store).
	ErrIPPolicyUnavailable = errors.New("IP allowlists require PostgreSQL")
	// ErrIPPolicyUnreadable refuses a repository request when the list
	// could not be read: it is refused rather than let through unchecked.
	ErrIPPolicyUnreadable = errors.New("the enterprise IP allowlist could not be read; try again")
	// ErrIPPolicyLockout refuses a list that leaves out the saving owner's
	// own address, unless the owner confirms it and holds a recovery path.
	ErrIPPolicyLockout = errors.New("the IP allowlist leaves out your current address")
	// ErrIPPolicyAllowAll refuses a network that matches every address
	// (0.0.0.0/0, ::/0) unless the owner confirms it.
	ErrIPPolicyAllowAll = errors.New("the IP allowlist holds a network that matches every address")
)

const (
	// IPAllowlistMaxEntries bounds the networks of one list.
	IPAllowlistMaxEntries = 100
	// IPAllowlistMaxLabel bounds an entry's description.
	IPAllowlistMaxLabel = 64
	// IPDenialAuditWindow is how often a refused request is recorded in the
	// enterprise audit log for one account and one address.
	IPDenialAuditWindow = 10 * time.Minute
)

// IPAllowlistEntry is one network of the list, with an optional description.
type IPAllowlistEntry struct {
	CIDR  string `json:"cidr"`
	Label string `json:"label,omitempty"`
}

// EnterpriseIPPolicy is the stored list. Revision changes on every save, so a
// stale editor is refused.
type EnterpriseIPPolicy struct {
	EnterpriseID string             `json:"enterprise_id"`
	Revision     string             `json:"revision"`
	Enabled      bool               `json:"enabled"`
	Entries      []IPAllowlistEntry `json:"entries"`
	UpdatedBy    string             `json:"updated_by"`
	UpdatedAt    time.Time          `json:"updated_at"`
}

// ValidateIPPolicyRevision checks a stored revision.
func ValidateIPPolicyRevision(revision string) error {
	return validatePrefixedHexID(revision, "ipp_", 32)
}

// ParseIPAllowlistNetwork reads one network: a CIDR prefix or a single
// address, IPv4 or IPv6, without a zone. An IPv4-mapped IPv6 network
// (::ffff:0:0/96 and longer) is the IPv4 network it maps. Host bits are
// cleared: 10.1.2.3/8 is 10.0.0.0/8.
func ParseIPAllowlistNetwork(raw string) (netip.Prefix, error) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > 64 || strings.Contains(value, "%") {
		return netip.Prefix{}, fmt.Errorf("%w: %q is not an IPv4 or IPv6 network", ErrValidation, raw)
	}
	var prefix netip.Prefix
	if strings.Contains(value, "/") {
		parsed, err := netip.ParsePrefix(value)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%w: %q is not an IPv4 or IPv6 network", ErrValidation, raw)
		}
		prefix = parsed
	} else {
		address, err := netip.ParseAddr(value)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%w: %q is not an IPv4 or IPv6 address", ErrValidation, raw)
		}
		prefix = netip.PrefixFrom(address, address.BitLen())
	}
	if prefix.Addr().Is4In6() {
		if prefix.Bits() < 96 {
			return netip.Prefix{}, fmt.Errorf("%w: %q mixes IPv4-mapped and other IPv6 addresses", ErrValidation, raw)
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), nil
}

// NormalizeIPAllowlist checks a list and answers it in canonical form: each
// network masked and in its shortest notation, duplicates dropped (the first
// description kept), at most IPAllowlistMaxEntries. allowAll reports a
// network that matches every address of its family.
func NormalizeIPAllowlist(entries []IPAllowlistEntry) (out []IPAllowlistEntry, allowAll bool, err error) {
	if len(entries) > IPAllowlistMaxEntries {
		return nil, false, fmt.Errorf("%w: at most %d networks", ErrValidation, IPAllowlistMaxEntries)
	}
	seen := make(map[netip.Prefix]bool, len(entries))
	out = make([]IPAllowlistEntry, 0, len(entries))
	for _, entry := range entries {
		prefix, err := ParseIPAllowlistNetwork(entry.CIDR)
		if err != nil {
			return nil, false, err
		}
		label := strings.TrimSpace(entry.Label)
		if len([]rune(label)) > IPAllowlistMaxLabel || strings.IndexFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil, false, fmt.Errorf("%w: a description is one line of at most %d characters", ErrValidation, IPAllowlistMaxLabel)
		}
		if nonPublicNetwork(prefix) {
			return nil, false, fmt.Errorf("%w: %s is a private, loopback or link-local network; CXTHub sees clients at their public addresses only", ErrValidation, prefix)
		}
		if prefix.Bits() == 0 {
			allowAll = true
		}
		if seen[prefix] {
			continue
		}
		seen[prefix] = true
		out = append(out, IPAllowlistEntry{CIDR: prefix.String(), Label: label})
	}
	return out, allowAll, nil
}

// nonPublicRanges hold no address a client of the public service has.
var nonPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("224.0.0.0/3"),
	netip.MustParsePrefix("::/127"), netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("ff00::/8"),
}

// nonPublicNetwork reports a network wholly inside the ranges no client of
// the public service is seen from: listing one would allow nobody, or, on a
// server whose proxy rule is wrong, the proxy itself.
func nonPublicNetwork(prefix netip.Prefix) bool {
	for _, r := range nonPublicRanges {
		if r.Addr().Is4() == prefix.Addr().Is4() && r.Bits() <= prefix.Bits() && r.Contains(prefix.Addr()) {
			return true
		}
	}
	return false
}

// Allows reports whether the list holds the address. An invalid address (one
// the server could not determine) is never allowed.
func (p EnterpriseIPPolicy) Allows(address netip.Addr) bool {
	if !address.IsValid() {
		return false
	}
	address = address.Unmap().WithZone("")
	for _, entry := range p.Entries {
		prefix, err := ParseIPAllowlistNetwork(entry.CIDR)
		if err == nil && prefix.Contains(address) {
			return true
		}
	}
	return false
}

// Enforced reports whether the list restricts requests.
func (p EnterpriseIPPolicy) Enforced() bool { return p.Enabled && len(p.Entries) > 0 }

// ValidateEnterpriseIPPolicy checks a policy before it is stored.
func ValidateEnterpriseIPPolicy(p EnterpriseIPPolicy) error {
	if err := ValidateEnterpriseID(p.EnterpriseID); err != nil {
		return err
	}
	if err := ValidateIPPolicyRevision(p.Revision); err != nil {
		return err
	}
	if strings.TrimSpace(p.UpdatedBy) == "" || p.UpdatedAt.IsZero() {
		return ErrValidation
	}
	normalized, _, err := NormalizeIPAllowlist(p.Entries)
	if err != nil {
		return err
	}
	if len(normalized) != len(p.Entries) {
		return fmt.Errorf("%w: the list holds duplicate networks", ErrValidation)
	}
	for i := range normalized {
		if normalized[i] != p.Entries[i] {
			return fmt.Errorf("%w: the list is not in canonical form", ErrValidation)
		}
	}
	if p.Enabled && len(p.Entries) == 0 {
		return fmt.Errorf("%w: an IP allowlist that is on holds at least one network", ErrValidation)
	}
	return nil
}

// IPPolicyView is what the settings page shows: the list, whether it is on,
// and the address the server sees for this browser, with whether the list
// holds it.
type IPPolicyView struct {
	Available       bool               `json:"available"`
	Revision        string             `json:"revision"`
	Enabled         bool               `json:"enabled"`
	Entries         []IPAllowlistEntry `json:"entries"`
	UpdatedBy       string             `json:"updated_by,omitempty"`
	UpdatedAt       *time.Time         `json:"updated_at,omitempty"`
	CurrentAddress  string             `json:"current_address"`
	CurrentAllowed  bool               `json:"current_allowed"`
	CanEdit         bool               `json:"can_edit"`
	RecoveryReady   bool               `json:"recovery_ready"`
	RepairUntil     *time.Time         `json:"repair_until,omitempty"`
	MaxEntries      int                `json:"max_entries"`
	AddressResolved bool               `json:"address_resolved"`
}
