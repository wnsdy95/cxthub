//go:build postgres

package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The job of render-publications.yaml runs the command with no arguments: its
// image has no shell, so every option comes from its PUBLICATIONS_ variable.
func TestPublicationsTakesItsOptionsFromTheJobsVariables(test *testing.T) {
	test.Setenv("CXT_POSTGRES_DSN", "")
	test.Setenv("PUBLICATIONS_BY", "branch-push")
	test.Setenv("PUBLICATIONS_REOPEN", "true")
	var stdout, stderr bytes.Buffer
	if err := runPublications(context.Background(), nil, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "CXT_POSTGRES_DSN is required") {
		test.Fatalf("the job's variables did not make a command: %v", err)
	}
	test.Setenv("PUBLICATIONS_REOPEN", "yes please")
	if err := runPublications(context.Background(), nil, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "PUBLICATIONS_REOPEN must be true or false") {
		test.Fatalf("a switch that is not true or false: %v", err)
	}
}

// The job runs, from inside Render's network, the command of this release's
// cxt-admin as the account cxthub-api uses, and as it is it changes nothing
// and prints what fits a job log.
func TestPublicationsJobRunsTheCommandAsTheAPIsAccount(test *testing.T) {
	read := func(name string) string {
		test.Helper()
		raw, err := os.ReadFile(filepath.Join("../../../deploy", name))
		if err != nil {
			test.Fatal(err)
		}
		return string(raw)
	}
	image, operator := read("publications.Dockerfile"), read("Dockerfile.migrate")
	from := regexp.MustCompile(`(?m)^FROM .*$`)
	if got, want := from.FindAllString(image, -1), from.FindAllString(operator, -1); len(got) != 2 || !slices.Equal(got, want) {
		test.Errorf("the job's image is not built from the operator image's bases: %q, want %q", got, want)
	}
	for _, line := range []string{
		"RUN cd backend && CGO_ENABLED=0 go build -tags postgres -o /out/cxt-admin ./cmd/cxt-admin",
		"COPY schemas/db/migrations/ /app/migrations/",
		"ENV CXT_MIGRATIONS_DIR=/app/migrations",
		"USER nonroot:nonroot",
		`ENTRYPOINT ["/app/cxt-admin", "publications"]`,
	} {
		if !strings.Contains(image, "\n"+line+"\n") {
			test.Errorf("the job's image lacks %q", line)
		}
	}
	blueprint := read("render-publications.yaml")
	for _, part := range []string{
		"type: cron", "runtime: docker", "dockerfilePath: ./deploy/publications.Dockerfile", "dockerContext: .",
		"- key: CXT_POSTGRES_DSN\n        fromService:\n          type: web\n          name: cxthub-api\n          envVarKey: CXT_POSTGRES_DSN\n",
	} {
		if !strings.Contains(blueprint, part) {
			test.Errorf("the job's Blueprint lacks %q", part)
		}
	}
	variables := map[string]string{}
	for _, match := range regexp.MustCompile(`- key: (PUBLICATIONS_[A-Z_]+)\n\s+value: "?([^"\n]*)"?\n`).FindAllStringSubmatch(blueprint, -1) {
		variables[match[1]] = match[2]
	}
	if len(variables) != strings.Count(blueprint, "key: PUBLICATIONS_") {
		test.Fatalf("a PUBLICATIONS_ variable of the Blueprint has no plain value: %v", variables)
	}
	options, err := parsePublicationsOptions(nil, func(name string) string {
		if name == "CXT_MIGRATIONS_DIR" {
			return "/app/migrations"
		}
		return variables[name]
	})
	// It prints the summary, whose size has a bound, as text: the whole
	// audit of a large repository runs past what Render's log keeps.
	if err != nil || options.by != "branch-push" || options.json || options.detail || options.reopen || options.refreshUsage || options.repo != "" || options.directory != "/app/migrations" {
		test.Fatalf("the job as the Blueprint sets it: %+v %v (%v)", options, err, variables)
	}
	for _, name := range []string{"PUBLICATIONS_JSON", "PUBLICATIONS_DETAIL", "PUBLICATIONS_REOPEN", "PUBLICATIONS_REFRESH_USAGE"} {
		if variables[name] != "false" {
			test.Errorf("the Blueprint does not set %s to false, where an operator sees it: %q", name, variables[name])
		}
	}
	if !strings.Contains(blueprint, `"publications: finished:"`) {
		test.Error("the Blueprint does not say which line ends a log that was not cut")
	}
}

// Every process that reads or writes publications is deployed before the
// audit runs: one left on the earlier release keeps serving what is hidden
// or, running the earlier rule, keeps opening parts by branch push with their
// token counts open, which an audit run before cannot reach. The API runs the
// rule on each upload; the read of the Git hosting provider runs it too, in
// the API or, in the bounded workers profile, in cxt-worker.
func TestThePublicationsRunbookDeploysEveryProcessThatOpensFirst(test *testing.T) {
	openers := map[string]string{
		"cmd/cxtd/main.go": "cxtd",
		"internal/serverruntime/application_workers.go": "cxt-worker",
	}
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, _ := filepath.Rel("../..", path)
		if strings.Contains(string(raw), ".NewRemoteGitSync(") && openers[filepath.ToSlash(name)] == "" {
			test.Errorf("%s starts a read of the Git hosting provider: name its process in the runbook and here", name)
		}
		return nil
	})
	if err != nil {
		test.Fatal(err)
	}
	raw, err := os.ReadFile("../../../docs/DATABASE_MIGRATIONS.md")
	if err != nil {
		test.Fatal(err)
	}
	_, section, _ := strings.Cut(string(raw), "\n## Ranges a branch push opened\n")
	section, _, _ = strings.Cut(section, "\n## ")
	steps, _, found := strings.Cut(section, "cxt-admin publications --by branch-push\n")
	if !found {
		test.Fatal("the runbook does not run the audit")
	}
	deployed := []string{"`cxt-mcp`", "`CXT_EXECUTION_PROFILE=bounded-workers-v1`"}
	for _, process := range openers {
		deployed = append(deployed, "`"+process+"`")
	}
	for _, name := range deployed {
		if !strings.Contains(steps, name) {
			test.Errorf("the runbook's steps before the audit do not name %s", name)
		}
	}
	if !strings.Contains(section, "`deploy/render-publications.yaml`") {
		test.Error("the runbook does not say how the audit runs on Render, where the database takes no connection from outside")
	}
}

// A run with --reopen or --refresh-usage that stops with an error keeps what
// it wrote of the repositories before the one it names, as the release before
// did when it stopped at the first repository that requires manifest-root
// documents. Both runbooks say in which order it writes, so that an operator
// can tell what such a run wrote, and that a run after it leaves that out of
// its count (TestPublicationsPGCommandWritesRepositoriesOneByOneInIdentifierOrder);
// neither says that such a run wrote nothing.
func TestThePublicationsRunbooksSayWhatARunThatStoppedWrote(test *testing.T) {
	heading := regexp.MustCompile(`(?m)^#+ `)
	for name, title := range map[string]string{
		"docs/DATABASE_MIGRATIONS.md": "## Ranges a branch push opened",
		"deploy/RENDER.md":            "### Deploying the release that stops opening by branch push",
	} {
		raw, err := os.ReadFile(filepath.Join("../../..", name))
		if err != nil {
			test.Fatal(err)
		}
		_, section, found := strings.Cut(string(raw), "\n"+title+"\n")
		if !found {
			test.Fatalf("%s has no section %q", name, title)
		}
		if end := heading.FindStringIndex(section); end != nil {
			section = section[:end[0]]
		}
		text := strings.Join(strings.Fields(section), " ")
		for _, claim := range []string{
			"one at a time, in identifier order",
			"before the one it names",
			"`document identity upgrade required`",
			"Running it again is safe",
			"its count leaves out the sessions the run that stopped reopened",
		} {
			if !strings.Contains(text, claim) {
				test.Errorf("%s, %s, does not say %q", name, title, claim)
			}
		}
		if strings.Contains(text, "before writing anything") {
			test.Errorf("%s, %s, says that a run that stopped wrote nothing", name, title)
		}
	}
}
