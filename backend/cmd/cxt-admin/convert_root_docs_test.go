//go:build postgres

package main

import (
	"errors"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const convertTestRef = "sha256:" + "1111111111111111111111111111111111111111111111111111111111111111" + ":sha256:" + "2222222222222222222222222222222222222222222222222222222222222222"

func TestParseConvertRootDocsOptions(test *testing.T) {
	none := func(string) string { return "" }
	options, err := parseConvertRootDocsOptions(nil, none)
	if err != nil || options.apply || options.limit != 0 || options.pause != time.Second || options.wait != 15*time.Minute || options.maxDatabase != 18_000_000_000 || options.directory != "schemas/db/migrations" {
		test.Fatalf("the defaults: %+v %v", options, err)
	}
	options, err = parseConvertRootDocsOptions([]string{"--apply", "--limit", "3", "--only", convertTestRef, "--pause", "5s"}, none)
	if err != nil || !options.apply || options.limit != 3 || options.pause != 5*time.Second || !strings.HasSuffix(string(options.onlyRoot), "2222") || !strings.HasSuffix(string(options.onlyRepo), "1111") {
		test.Fatalf("the arguments: %+v %v", options, err)
	}
	// The job's image has no shell: every option comes from its variable too,
	// and an argument wins over it.
	environment := map[string]string{"CONVERT_APPLY": "true", "CONVERT_LIMIT": "50", "CONVERT_AFTER": convertTestRef, "CONVERT_MAX_DB_BYTES": "17000000000", "CXT_MIGRATIONS_DIR": "/app/migrations"}
	options, err = parseConvertRootDocsOptions([]string{"--limit", "7"}, func(name string) string { return environment[name] })
	if err != nil || !options.apply || options.limit != 7 || options.afterRepo == "" || options.maxDatabase != 17_000_000_000 || options.directory != "/app/migrations" {
		test.Fatalf("the variables: %+v %v", options, err)
	}
	if _, err := parseConvertRootDocsOptions([]string{"--help"}, none); !errors.Is(err, flag.ErrHelp) {
		test.Fatalf("help: %v", err)
	}
	for name, args := range map[string][]string{
		"a word":               {"now"},
		"an unknown option":    {"--force"},
		"a negative limit":     {"--limit", "-1"},
		"no wait":              {"--wait", "0s"},
		"a document by itself": {"--only", "sha256:2222222222222222222222222222222222222222222222222222222222222222"},
		"not a hash":           {"--after", "repo:root"},
	} {
		if _, err := parseConvertRootDocsOptions(args, none); err == nil {
			test.Fatalf("%s was taken", name)
		}
	}
	for name, value := range map[string]string{"CONVERT_APPLY": "yes please", "CONVERT_LIMIT": "many", "CONVERT_PAUSE": "1"} {
		if _, err := parseConvertRootDocsOptions(nil, func(key string) string {
			if key == name {
				return value
			}
			return ""
		}); err == nil {
			test.Fatalf("%s=%s was taken", name, value)
		}
	}
}

// The conversion's connections take its settings over those the address
// gives, whichever way the address is written, and keep the rest of it.
func TestConvertRootDocsDSNTakesTheConversionsSettings(test *testing.T) {
	for _, dsn := range []string{
		"postgresql://runtime:secret@db.internal:5432/cxthub?sslmode=require&pool_max_conns=20&work_mem=64MB&search_path=public",
		"host=db.internal port=5432 dbname=cxthub user=runtime password=secret pool_max_conns=20 work_mem=64MB",
	} {
		rewritten, err := convertRootDocsDSN(dsn)
		if err != nil {
			test.Fatal(err)
		}
		config, err := pgx.ParseConfig(rewritten)
		if err != nil {
			test.Fatal(err)
		}
		if config.Host != "db.internal" || config.Database != "cxthub" || config.User != "runtime" || config.Password != "secret" {
			test.Fatalf("the address changed: %+v", config)
		}
		for key, want := range map[string]string{"work_mem": "4MB", "lock_timeout": "5s", "application_name": "cxthub-convert-root-docs", "idle_in_transaction_session_timeout": "60s"} {
			if got := config.RuntimeParams[key]; got != want {
				test.Fatalf("%s is %q in %s", key, got, rewritten)
			}
		}
		if strings.Contains(dsn, "search_path") && config.RuntimeParams["search_path"] != "public" {
			test.Fatal("a setting the conversion does not set was dropped")
		}
		if pool, err := pgxpool.ParseConfig(rewritten); err != nil || pool.MaxConns != 3 || pool.MinConns != 0 {
			test.Fatalf("the pool: %v %v", pool, err)
		}
	}
	if _, err := convertRootDocsDSN("postgresql://%zz"); err == nil {
		test.Fatal("a broken address was taken")
	}
}
