//go:build postgres

package app

import "testing"

func TestPGRepositoryTransferRules(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runRepositoryTransferRules(t, st)
}
