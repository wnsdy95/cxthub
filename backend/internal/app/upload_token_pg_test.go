//go:build postgres

package app

import "testing"

func TestPGUploadTokens(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runUploadTokens(t, st)
}
