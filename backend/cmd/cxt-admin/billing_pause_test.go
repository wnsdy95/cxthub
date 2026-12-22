//go:build postgres

package main

import (
	"strings"
	"testing"
)

func TestParseBillingPauseOptions(t *testing.T) {
	for args, ok := range map[string]bool{
		"":                                    false,
		"--list":                              true,
		"--list --apply":                      false,
		"--list --id bps_1":                   false,
		"--id bps_1":                          false,
		"--id bps_1 --activate":               true,
		"--id bps_1 --activate --cancel":      false,
		"--id bps_1 --cancel --apply":         true,
		"--id bps_1 --cancel --apply another": false,
	} {
		if _, err := parseBillingPauseOptions(strings.Fields(args)); (err == nil) != ok {
			t.Errorf("%q: %v", args, err)
		}
	}
}
