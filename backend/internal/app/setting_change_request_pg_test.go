//go:build postgres

package app

import "testing"

func TestPGSettingChangeRequests(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runSettingChangeRequests(t, st)
}

func TestPGSettingChangeLimits(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runSettingChangeLimits(t, st)
}
