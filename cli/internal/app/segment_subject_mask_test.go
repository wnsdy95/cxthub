package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// maskSynthetic masks the word that stands for a secret in these tests.
func maskSynthetic(context.Context, string) (func(string) string, error) {
	return func(subject string) string { return strings.ReplaceAll(subject, "synthetic", "***") }, nil
}

func sentSubjects(uploads []domain.AnchoredSessionUpload) []string {
	var subjects []string
	for _, upload := range uploads {
		for _, segment := range upload.Body.Segments {
			for _, commit := range segment.Commits {
				subjects = append(subjects, commit.Subject)
			}
		}
	}
	return subjects
}

// A report that went up with the subject as Git has it, from a cxt that did
// not mask subjects or before the value was listed, is sent again once by the
// next automatic run, without reading the conversation again.
func TestCollectorSendsAReportAgainOnceForAMaskedSubject(t *testing.T) {
	f := newCollectorFixture(t)
	f.git.records.Commits[0].Subject = "feat: synthetic"
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	if f.run(t); !reflect.DeepEqual(sentSubjects(f.remote.uploads), []string{"feat: synthetic"}) {
		t.Fatalf("first run: %q", sentSubjects(f.remote.uploads))
	}
	f.service.WithSubjectMask(maskSynthetic)
	if f.run(t); len(f.remote.uploads) != 1 || !reflect.DeepEqual(sentSubjects(f.remote.uploads), []string{"feat: ***"}) || f.remote.uploads[0].Body.Content == nil || len(f.source.read) != 0 {
		t.Fatalf("the next run: %q, %d conversations read", sentSubjects(f.remote.uploads), len(f.source.read))
	}
	if f.run(t); len(f.remote.uploads) != 0 {
		t.Fatalf("the run after it sent %d reports", len(f.remote.uploads))
	}
	// The list of values cannot be read: no subject is sent as it is.
	f.service.WithSubjectMask(func(context.Context, string) (func(string) string, error) {
		return nil, errors.New("held by another program")
	})
	if f.run(t); !reflect.DeepEqual(sentSubjects(f.remote.uploads), []string{""}) {
		t.Fatalf("without the list: %q", sentSubjects(f.remote.uploads))
	}
}

// A copy kept with the subject as Git has it is sent again masked, and
// replaced by what was sent.
func TestResendMasksTheSubjectsOfACopy(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	f := newCollectorFixture(t)
	f.git.records.Commits[0].Subject = "feat: synthetic"
	files := storage.NewSessionUploadFiles(func(context.Context, string) (string, bool) { return dir, true })
	f.service.WithUploadRecords(files, func() time.Time { return f.now })
	if _, err := f.service.PushSegments(ctx, "/work/app"); err != nil {
		t.Fatal(err)
	}
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	kept := func() []string {
		t.Helper()
		record, err := files.ReadSessionUpload(ctx, "/work/app", key, true)
		if err != nil || record.Report == nil || len(record.Parts) == 0 {
			t.Fatalf("the copy: %+v %v", record, err)
		}
		return sentSubjects([]domain.AnchoredSessionUpload{{Body: *record.Report}})
	}
	if got := kept(); !reflect.DeepEqual(got, []string{"feat: synthetic"}) {
		t.Fatalf("copy of the first upload: %q", got)
	}
	f.service.WithSubjectMask(func(context.Context, string) (func(string) string, error) {
		return nil, errors.New("held by another program")
	})
	f.remote.uploads = nil
	if _, err := f.service.ResendSession(ctx, "/work/app", key); err == nil || len(f.remote.uploads) != 0 {
		t.Fatalf("a copy was sent although its subjects could not be masked: %v", err)
	}
	f.service.WithSubjectMask(maskSynthetic)
	for range 2 {
		f.remote.uploads = nil
		if _, err := f.service.ResendSession(ctx, "/work/app", key); err != nil || !reflect.DeepEqual(sentSubjects(f.remote.uploads), []string{"feat: ***"}) {
			t.Fatalf("sent again: %q %v", sentSubjects(f.remote.uploads), err)
		}
		if got := kept(); !reflect.DeepEqual(got, []string{"feat: ***"}) {
			t.Fatalf("the copy after that: %q", got)
		}
	}
}
