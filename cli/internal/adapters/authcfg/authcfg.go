// Package authcfg keeps the login token of each CXTHub server in
// ~/.cxt/auth.json, readable only by its owner.
//
// `cxt login` saves a token for the server's host and `cxt logout` removes it,
// so one computer can be logged in to several servers at once. A token in
// CXT_TOKEN is used instead for the server of the configured origin or, when
// no origin is configured, for the server that CXT_REMOTE names; that is how
// CI logs in.
package authcfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

func path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cxt", "auth.json"), nil
}

func load() map[string]string {
	p, err := path()
	if err != nil {
		return map[string]string{}
	}
	m := map[string]string{}
	if b, err := providerfs.ReadRegularFile(p); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func save(m map[string]string) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := providerfs.EnsurePrivateDir(filepath.Dir(p)); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return providerfs.WriteRegularFileAtomic(p, b, 0o600)
}

// Token returns the CLI token stored for the host. Returns "" if not found.
func Token(host string) string { return load()[host] }

// Save stores the token for the host.
func Save(host, token string) error {
	m := load()
	m[host] = token
	return save(m)
}

// Delete removes the token for the host (idempotent).
func Delete(host string) error {
	m := load()
	if _, ok := m[host]; !ok {
		return nil
	}
	delete(m, host)
	return save(m)
}

// Hosts are the servers a login is stored for, in order.
func Hosts() []string {
	var out []string
	for host, token := range load() {
		if host != "" && token != "" {
			out = append(out, host)
		}
	}
	sort.Strings(out)
	return out
}
