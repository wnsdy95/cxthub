package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMeasureFirstUploadOfALongSession times cxt segments push of one long
// session against a local server. It runs only when CXT_MEASURE_UPLOAD names
// the transcript's size in megabytes; CXT_MEASURE_LATENCY_MS adds a delay to
// every request, and CXT_MEASURE_DOC_MS one to every document the server
// takes, for the server's own work on it.
func TestMeasureFirstUploadOfALongSession(t *testing.T) {
	megabytes, _ := strconv.Atoi(os.Getenv("CXT_MEASURE_UPLOAD"))
	if megabytes <= 0 {
		t.Skip("set CXT_MEASURE_UPLOAD to the transcript's size in megabytes")
	}
	latency, _ := strconv.Atoi(os.Getenv("CXT_MEASURE_LATENCY_MS"))
	perDoc, _ := strconv.Atoi(os.Getenv("CXT_MEASURE_DOC_MS"))
	base, repo, _ := segmentsTestFixture(t)
	projects := filepath.Join(base, "home", ".claude", "projects", "-synthetic")
	file, err := os.Create(filepath.Join(projects, "long.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewSource(1))
	words := strings.Fields("the run reads every record of the session and sends its conversation in parts while the server verifies each document")
	written := 0
	for index := 0; written < megabytes<<20; index++ {
		var text strings.Builder
		for text.Len() < 4000 {
			text.WriteString(words[random.Intn(len(words))])
			text.WriteString(" ")
			text.WriteString(strconv.Itoa(random.Int()))
			text.WriteString(" ")
		}
		kind, content := "user", any(text.String())
		if index%2 == 1 {
			kind, content = "assistant", []any{map[string]any{"type": "text", "text": text.String()}}
		}
		at := time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC).Add(time.Duration(index) * time.Second)
		raw, err := json.Marshal(map[string]any{"type": kind, "uuid": fmt.Sprintf("l%d", index), "sessionId": "long", "timestamp": at.Format(time.RFC3339Nano),
			"cwd": repo, "gitBranch": "main", "message": map[string]any{"content": content}})
		if err != nil {
			t.Fatal(err)
		}
		n, err := file.Write(append(raw, '\n'))
		if err != nil {
			t.Fatal(err)
		}
		written += n
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	stored := `{"revision":1,"body_hash":"sha256:` + strings.Repeat("0", 64) + `","changed":true}`
	fake := &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
		answer: func(string) (int, string) { return http.StatusOK, stored }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Duration(latency) * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, "/push/objects") {
			time.Sleep(time.Duration(perDoc) * time.Millisecond)
		}
		fake.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	began := time.Now()
	out := segmentsTestRun(t, "segments", "push", "--json")
	took := time.Since(began)
	if !strings.Contains(out, `"long"`) {
		t.Fatalf("the long session was not uploaded:\n%s", out)
	}
	t.Logf("transcript %.1f MB, %d documents, latency %d ms, server %d ms per document: %.2f s", float64(written)/(1<<20), len(fake.manifests), latency, perDoc, took.Seconds())
}
