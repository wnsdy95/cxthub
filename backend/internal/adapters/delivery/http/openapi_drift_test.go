package http

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// TestOpenAPIDrift checks if all routes registered with the mux are documented in schemas/openapi.yaml (including reverse routes — phantom paths that exist only in the spec also fail). When routes are added or removed, the spec must be updated accordingly to pass: a guard against silently outdated contract documents.
//
// Comparison rules: path parameters are considered the same if their names differ (e.g., {repoID}≡{id}≡{}), and the remaining matching in go 1.22's {name...} is normalized to {name}.
func TestOpenAPIDrift(t *testing.T) {
	// Vercel routes API and MCP to independent services. MCP owns the browser
	// consent API under /api/v1, so the public contract must audit both route
	// sources even though cxtd itself no longer registers consent handlers.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	sources := []string{"../mcp/server.go"}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			sources = append(sources, entry.Name())
		}
	}
	registered := routesFromSource(t, sources...)
	specced := routesFromSpec(t, "../../../../../schemas/openapi.yaml")

	for r := range registered {
		if !specced[r] {
			t.Errorf("Spec missing: %s (add to schemas/openapi.yaml)", r)
		}
	}
	for r := range specced {
		if !registered[r] {
			t.Errorf("Phantom spec: %s (route not found on server — remove from spec or implement)", r)
		}
	}
	if len(registered) == 0 || len(specced) == 0 {
		t.Fatalf("Parsing failed: registered=%d, specced=%d", len(registered), len(specced))
	}
}

// TestOpenAPISchemaFieldDrift checks that a schema of schemas/openapi.yaml
// lists exactly the JSON fields of the Go value the server answers with, in
// both directions: a field the server sends that the spec does not name fails,
// and so does a field the spec promises that the server does not send. The
// spec named a commit's head while the server left it out, and the Sessions tab
// read it from a test fixture only; this guard keeps the two together.
func TestOpenAPISchemaFieldDrift(t *testing.T) {
	const spec = "../../../../../schemas/openapi.yaml"
	for _, c := range []struct {
		schema string
		value  any
	}{
		{"RemoteGit", remoteGitView{}},
		{"RemoteGitCommits", remoteGitCommitsView{}},
		{"RemoteGitCommit", remoteGitCommitView{}},
		{"RemoteBranch", domain.RemoteBranch{}},
		{"RemotePull", domain.RemotePull{}},
		// The list of sessions, with what only a session's uploader is told of it.
		{"AnchoredSessionSummary", domain.AnchoredSessionSummary{}},
		{"AnchoredSummarySpawn", domain.AnchoredSummarySpawn{}},
		{"AnchoredSummaryCommit", domain.AnchoredSummaryCommit{}},
		{"AnchoredSummaryUncommitted", domain.AnchoredSummaryUncommitted{}},
		{"AnchoredPublicationReason", domain.AnchoredPublicationReason{}},
		// What a report says of its session's title, and where it is answered.
		{"AnchoredSessionTitle", domain.AnchoredSessionTitle{}},
		{"AnchoredSessionBody", domain.AnchoredSessionBody{}},
		{"AnchoredCommitSegment", domain.AnchoredCommitSegment{}},
		// What a reader is told of the parts teammates read before a push.
		{"AnchoredSegment", domain.AnchoredSegment{}},
		{"AnchoredUncommitted", domain.AnchoredUncommitted{}},
		{"AnchoredShown", domain.AnchoredShown{}},
		{"AnchoredAfterCommit", domain.AnchoredAfterCommit{}},
		{"AnchoredRest", domain.AnchoredRest{}},
		{"AnchoredMemory", domain.AnchoredMemory{}},
		{"AnchoredSearchHit", domain.AnchoredSearchHit{}},
		{"RestShareState", domain.RestShareState{}},
		{"AnchoredSessionReceipt", domain.AnchoredSessionReceipt{}},
		// The public profile reads, which the profile page reads in one request
		// as a namespace: each answer is the other two's, with its kind.
		{"PublicUser", publicUserView{}},
		{"PublicRepository", publicRepositoryView{}},
		{"PublicUserProfile", publicUserResponse{}},
		{"PublicOrganization", publicOrganizationResponse{}},
		{"PublicNamespaceUser", publicNamespaceUserResponse{}},
		{"PublicNamespaceOrganization", publicNamespaceOrganizationResponse{}},
		// An enterprise's audit log, as its page and its export send it.
		{"EnterpriseAuditPage", domain.EnterpriseAuditPage{}},
		{"EnterpriseAuditEvent", domain.EnterpriseAuditEvent{}},
		// An enterprise's audit sink, as its owners and admins see it.
		{"AuditSinkView", domain.AuditSinkView{}},
		// A repository transfer request, and the billing row of a space.
		{"RepositoryTransfer", app.RepositoryTransferView{}},
		{"SettingChangeRequest", settingChangeRequestResponse{}},
		{"SettingChangeRequestView", app.SettingChangeRequestView{}},
		{"BillingSpace", domain.BillingSpace{}},
		{"RepositoryStorage", domain.RepositoryStorage{}},
		// An upload token as it is listed, and as it is made.
		{"UploadToken", domain.UploadToken{}},
		{"CreatedUploadToken", app.CreatedUploadToken{}},
	} {
		properties := specSchemaProperties(t, spec, c.schema)
		fields := jsonFieldNames(reflect.TypeOf(c.value))
		for _, field := range fields {
			if !slices.Contains(properties, field) {
				t.Errorf("%s: the server sends %q, which the spec does not name (add it to schemas/openapi.yaml %s.properties)", c.schema, field, c.schema)
			}
		}
		for _, property := range properties {
			if !slices.Contains(fields, property) {
				t.Errorf("%s: the spec names %q, which the server does not send (send it, or remove it from the spec)", c.schema, property)
			}
		}
	}
	// What the Sessions tab reads of a commit to tell where it was pushed from.
	if !slices.Contains(jsonFieldNames(reflect.TypeOf(remoteGitCommitView{})), "head") {
		t.Error("a commit of the commit list no longer names the push it came with")
	}
}

// jsonFieldNames returns the JSON names of a struct's fields, with the fields
// of an embedded struct as its own.
func jsonFieldNames(typ reflect.Type) []string {
	var names []string
	for index := 0; index < typ.NumField(); index++ {
		field := typ.Field(index)
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			names = append(names, jsonFieldNames(field.Type)...)
			continue
		}
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names = append(names, name)
		}
	}
	return names
}

// A name YAML reads as a truth value, as on, stands in quotes.
var specPropertyRe = regexp.MustCompile(`^        '?(\w+)'?:`)

// specSchemaProperties returns the names under components.schemas.<schema>.properties.
// It reads by indentation, as the route guard does: a schema name has four
// spaces, its properties block six and each property eight; a deeper line
// belongs to a property, and a line of six spaces or fewer ends the block.
func specSchemaProperties(t *testing.T, specPath, schema string) []string {
	t.Helper()
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	lines := strings.Split(string(raw), "\n")
	start := slices.Index(lines, "    "+schema+":")
	if start < 0 {
		t.Fatalf("schema %s is not in the spec", schema)
	}
	var properties []string
	inProperties := false
	for _, line := range lines[start+1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent <= 4 {
			break // the next schema
		}
		if line == "      properties:" {
			inProperties = true
			continue
		}
		if indent <= 6 {
			inProperties = false
			continue
		}
		if m := specPropertyRe.FindStringSubmatch(line); inProperties && m != nil {
			properties = append(properties, m[1])
		}
	}
	if len(properties) == 0 {
		t.Fatalf("schema %s has no properties in the spec", schema)
	}
	return properties
}

var handleFuncRe = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/api/v1[^"]*)"`)

// Components follow the same block indentation convention as the schema-field
// guard. Check references as well as routes and fields: a present field can
// still point to an undefined schema or response.
func TestOpenAPIComponentReferences(t *testing.T) {
	b, err := os.ReadFile("../../../../../schemas/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sectionRE := regexp.MustCompile(`^  (\w+):\s*$`)
	componentRE := regexp.MustCompile(`^    (\w+):`)
	refRE := regexp.MustCompile(`\$ref:\s*['"](#/components/[^'"]+)['"]`)
	components := map[string]bool{}
	inComponents, section := false, ""
	for _, line := range strings.Split(string(b), "\n") {
		if line == "components:" {
			inComponents = true
			continue
		}
		if len(line) > 0 && line[0] != ' ' && line[0] != '#' {
			inComponents = false
		}
		if !inComponents {
			continue
		}
		if m := sectionRE.FindStringSubmatch(line); m != nil {
			section = m[1]
		}
		if m := componentRE.FindStringSubmatch(line); m != nil {
			components["#/components/"+section+"/"+m[1]] = true
		}
	}
	refs := refRE.FindAllStringSubmatch(string(b), -1)
	if len(refs) == 0 || len(components) == 0 {
		t.Fatal("failed to parse component definitions or references")
	}
	for _, ref := range refs {
		if !components[ref[1]] {
			t.Errorf("undefined OpenAPI component: %s", ref[1])
		}
	}
}

// routesFromSource collects mux.HandleFunc("METHOD /api/v1/...") patterns from the source.
func routesFromSource(t *testing.T, files ...string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, m := range handleFuncRe.FindAllStringSubmatch(string(b), -1) {
			out[m[1]+" "+normalizePath(strings.TrimPrefix(m[2], "/api/v1"))] = true
		}
	}
	return out
}

var specPathRe = regexp.MustCompile(`^  (/\S+):\s*$`)
var specMethodRe = regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)

// routesFromSpec collects (METHOD, path) pairs from the paths section of openapi.yaml. It reads using indentation rules (paths are 2 spaces, methods are 4 spaces) without an external YAML parser (stdlib only).
func routesFromSpec(t *testing.T, specPath string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	out := map[string]bool{}
	inPaths := false
	current := ""
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(line, "paths:"):
			inPaths = true
		case inPaths && len(line) > 0 && line[0] != ' ' && line[0] != '#':
			inPaths = false // end at the next top-level key (e.g., tags:)
		}
		if !inPaths {
			continue
		}
		if m := specPathRe.FindStringSubmatch(line); m != nil {
			current = normalizePath(m[1])
			continue
		}
		if m := specMethodRe.FindStringSubmatch(line); m != nil && current != "" {
			out[strings.ToUpper(m[1])+" "+current] = true
		}
	}
	return out
}

var paramRe = regexp.MustCompile(`\{[^}]*\}`)

// normalizePath normalizes path parameter names (e.g., {repoID}≡{id}) and {name...} to {}.
func normalizePath(p string) string {
	return paramRe.ReplaceAllString(p, "{}")
}
