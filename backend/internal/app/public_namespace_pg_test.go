//go:build postgres

package app

import "testing"

// The PostgreSQL store refuses a name that cannot be a slug and resolves an
// organization's old name in SQL; a profile address answers as on the file store.
func TestPGPublicNamespace(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runPublicNamespace(t, st)
}
