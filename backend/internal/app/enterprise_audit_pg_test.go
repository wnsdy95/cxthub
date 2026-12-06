//go:build postgres

package app

import "testing"

func TestPGEnterpriseAuditPages(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runEnterpriseAuditPages(t, st)
}
