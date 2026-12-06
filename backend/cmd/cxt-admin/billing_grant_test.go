//go:build postgres

package main

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestBillingGrantOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"--space", "ops-space", "--actor", "operator"}, true},
		{[]string{"--enterprise", "group", "--bundles", "2", "--actor", "operator", "--apply"}, true},
		{[]string{"--space", "ops-space", "--list"}, true},
		{[]string{"--revoke", "grant-1", "--actor", "operator", "--apply"}, true},
		{[]string{"--space", "ops-space", "--seats", "5", "--actor", "operator", "--apply"}, true},
		{[]string{"--repository", "ops-space/repo", "--actor", "operator", "--apply"}, true},
		{[]string{"--repository", "ops-space/repo", "--seats", "3", "--actor", "operator"}, true},
		{[]string{"--repository", "ops-space/repo", "--list"}, true},
		{[]string{"--repository", "ops-space/repo", "--bundles", "2", "--actor", "operator"}, false},
		{[]string{"--repository", "ops-space/repo", "--space", "ops-space", "--actor", "operator"}, false},
		{[]string{"--space", "ops-space", "--seats", "-1", "--actor", "operator"}, false},
		{[]string{"--space", "ops-space", "--bundles", "2", "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--seats", "2", "--actor", "operator"}, false},
		{[]string{"--space", "ops-space"}, false},
		{[]string{"--space", "ops-space", "--enterprise", "group", "--actor", "operator"}, false},
		{[]string{"--actor", "operator"}, false},
		{[]string{"--revoke", "grant-1", "--space", "ops-space", "--actor", "operator"}, false},
		{[]string{"--space", "ops-space", "--list", "--apply"}, false},
		{[]string{"--space", "ops-space", "--actor", "operator", "extra"}, false},
	} {
		_, err := parseBillingGrantOptions(tc.args, "")
		if (err == nil) != tc.ok {
			t.Errorf("%v: %v", tc.args, err)
		}
		if err != nil && !strings.Contains(err.Error(), "billing-grant") {
			t.Errorf("%v: error without the command's usage: %v", tc.args, err)
		}
	}
	if _, err := parseBillingGrantOptions([]string{"-h"}, ""); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	o, err := parseBillingGrantOptions([]string{"--space", "ops-space", "--actor", "operator"}, "")
	if err != nil || o.tier != "" || o.seats != 0 || o.bundles != 0 || o.directory != "schemas/db/migrations" || o.apply {
		t.Fatalf("defaults %+v %v", o, err)
	}
}
