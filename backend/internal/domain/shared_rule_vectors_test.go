package domain

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The CLI and the server share no code, so each writes these rules out for
// itself. This file and testdata/shared_rule_vectors.json are the same, byte
// for byte, on both sides (monorepo_parity_test.go of the CLI): a rule that
// changes on one side fails there until the other side follows. What only one
// side has is checked in shared_rule_vectors_side_test.go.
type sharedRuleVectors struct {
	ContentHashes []sharedRuleCase `json:"content_hashes"`
	Hashed        []struct {
		Text string      `json:"text"`
		Hash ContentHash `json:"hash"`
	} `json:"hashed"`
	RefNames           []sharedRuleCase `json:"ref_names"`
	SessionIDs         []sharedRuleCase `json:"session_ids"`
	TitleLetters       int              `json:"session_title_letters"`
	CommitSubjectBytes int              `json:"commit_subject_bytes"`
	SummaryLimits      struct {
		TextBytes int `json:"text_bytes"`
		Items     int `json:"items"`
		ItemBytes int `json:"item_bytes"`
	} `json:"summary_limits"`
	MemoryLocalCommits int `json:"memory_local_commits"`
	Settings           []struct {
		Name   string         `json:"name"`
		Kind   string         `json:"kind"`
		Hash   ContentHash    `json:"hash"`
		Bundle SettingsBundle `json:"bundle"`
		Valid  bool           `json:"valid"`
	} `json:"settings"`
	SessionReports []json.RawMessage `json:"session_reports"`
	SessionUsage   json.RawMessage   `json:"session_usage"`
}

type sharedRuleCase struct {
	Value string `json:"value"`
	Valid bool   `json:"valid"`
}

func readSharedRuleVectors(t *testing.T) sharedRuleVectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "shared_rule_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors sharedRuleVectors
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&vectors); err != nil {
		t.Fatal(err)
	}
	return vectors
}

func TestSharedRuleVectors(t *testing.T) {
	vectors := readSharedRuleVectors(t)
	for _, c := range vectors.ContentHashes {
		if err := ValidateContentHash(ContentHash(c.Value)); (err == nil) != c.Valid {
			t.Errorf("content hash %q: %v, want valid %t", c.Value, err, c.Valid)
		}
	}
	for _, c := range vectors.Hashed {
		if got := HashContent([]byte(c.Text)); got != c.Hash {
			t.Errorf("hash of %q: %s, want %s", c.Text, got, c.Hash)
		}
	}
	for _, c := range vectors.RefNames {
		if err := ValidateBranchName(c.Value); (err == nil) != c.Valid {
			t.Errorf("ref name %q: %v, want valid %t", c.Value, err, c.Valid)
		}
	}
	for _, c := range vectors.Settings {
		if err := ValidateSettingsBundle(c.Kind, c.Hash, c.Bundle); (err == nil) != c.Valid {
			t.Errorf("settings, %s: %v, want valid %t", c.Name, err, c.Valid)
		}
	}
}

// Both sides read and write a report the same way, and know the same fields:
// a field added on one side has to be added to the vectors, which the other
// side then does not read until it knows the field too.
func TestSharedReportVectors(t *testing.T) {
	vectors := readSharedRuleVectors(t)
	seen := map[string]bool{}
	for _, raw := range vectors.SessionReports {
		var body AnchoredSessionBody
		sameJSONBothWays(t, raw, &body)
		filledFields(reflect.ValueOf(body), seen)
	}
	var usage AnchoredSessionUsage
	sameJSONBothWays(t, vectors.SessionUsage, &usage)
	filledFields(reflect.ValueOf(usage), seen)
	for field, filled := range seen {
		switch field {
		case "AnchoredSegment.hidden", "AnchoredUncommitted.partial", "AnchoredSegment.members_only", "AnchoredSegment.before_hidden",
			"AnchoredUncommitted.members_only", "AnchoredUncommitted.before_hidden", "AnchoredSessionBody.shown":
			// The server answers these; a report never holds them.
			if filled {
				t.Errorf("a vector holds %s", field)
			}
		default:
			if !filled {
				t.Errorf("no vector fills %s", field)
			}
		}
	}
	if len(seen) < 50 {
		t.Fatalf("looked at only %d fields", len(seen))
	}
}

func sameJSONBothWays(t *testing.T, raw json.RawMessage, value any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("written as\n%s\nfrom\n%s", encoded, raw)
	}
}

// filledFields notes each JSON field under value, and whether some value
// fills it.
func filledFields(value reflect.Value, seen map[string]bool) {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			filledFields(value.Elem(), seen)
		}
	case reflect.Slice:
		for i := range value.Len() {
			filledFields(value.Index(i), seen)
		}
	case reflect.Struct:
		for i := range value.NumField() {
			field := value.Type().Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name != "" {
				key := value.Type().Name() + "." + name
				seen[key] = seen[key] || !value.Field(i).IsZero()
			}
			if name != "" || field.Anonymous {
				filledFields(value.Field(i), seen)
			}
		}
	}
}
