//go:build postgres

package app

import "testing"

func TestPGSettingChangeRequests(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runSettingChangeRequests(t, st)
}
