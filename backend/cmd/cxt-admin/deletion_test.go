//go:build postgres

package main

import (
	"strings"
	"testing"
)

// The command refuses anything but its three forms: it never deletes
// without the name, the meeting and who asked.
func TestParseDeletionOptions(t *testing.T) {
	for args, ok := range map[string]bool{
		"":                                  false,
		"--list":                            true,
		"--id del_1":                        true,
		"--list --id del_1":                 false,
		"--list --apply":                    false,
		"--id del_1 --apply":                false,
		"--id del_1 --confirm acme --apply": false,
		"--id del_1 --confirm acme --meeting 2026-12-22 --apply":                     false,
		"--id del_1 --confirm acme --meeting 2026-12-22 --asked-by u_1":              true,
		"--id del_1 --confirm acme --meeting 2026-12-22 --asked-by u_1 --apply":      true,
		"--id del_1 --confirm acme --meeting 2026-12-22 --asked-by u_1 --apply more": false,
	} {
		if _, err := parseDeletionOptions(strings.Fields(args)); (err == nil) != ok {
			t.Errorf("%q: %v", args, err)
		}
	}
}
