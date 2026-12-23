//go:build postgres

package main

import (
	"strings"
	"testing"
)

// The command never deletes without the handle, an answer or a meeting, and
// the time of the deletion in Firebase, or the day of the first time.
func TestParseAccountOptions(t *testing.T) {
	const first = "--id u_1 --confirm mia --answered 2026-12-20 --sign-in-deleted 2026-12-20T09:00:00Z"
	for args, ok := range map[string]bool{
		"":                                      false,
		"--id u_1":                              true,
		"--username mia":                        true,
		"--id u_1 --username mia":               false,
		"--id u_1 --answered 2026-12-20":        false,
		"--id u_1 --apply":                      false,
		"--id u_1 --confirm mia --apply":        false,
		first:                                   false,
		first + " --apply":                      true,
		first + " --apply more":                 false,
		first + " --done-on 2026-12-20 --apply": false,
		strings.Replace(first, "--answered", "--meeting", 1) + " --apply":   true,
		strings.Replace(first, "--answered 2026-12-20", "", 1) + " --apply": false,
		strings.Replace(first, "T09:00:00Z", "", 1) + " --apply":            false,
		"--username mia --confirm mia --done-on 2026-12-20 --apply":         false,
		"--id u_1 --confirm mia --done-on 2026-12-20 --apply":               true,
	} {
		if _, err := parseAccountOptions(strings.Fields(args)); (err == nil) != ok {
			t.Errorf("%q: %v", args, err)
		}
	}
}
