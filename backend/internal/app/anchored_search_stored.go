package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The reports of a repository as a search reads them are also stored, so that
// a server that has just started reads them in one piece instead of each
// report. Each is stored with its mark, and one whose mark is not that of the
// report any more is read again: what a search answers from is what is stored
// of the sessions, whenever these were written.

// storedSearchReport is one report. A report this server does not accept is
// not among them: another version of the server may.
type storedSearchReport struct {
	Mark    domain.AnchoredSessionMark
	Session domain.AnchoredSession
	Ranges  []domain.AnchoredPublishedRange
}

const (
	// storedSearchReportsBytes is the size past which they are not stored.
	storedSearchReportsBytes = 16 << 20
	// storedSearchReportsVersion is part of storedSearchReportsFormat. It
	// changes with what AnchoredSession.ForSearch keeps and with which reports
	// a store accepts.
	storedSearchReportsVersion = 1
)

// storedSearchReportsFormat begins what is stored. It names the fields of the
// types, so that a server whose types have others does not read it.
var storedSearchReportsFormat = sync.OnceValue(func() []byte {
	var names strings.Builder
	fmt.Fprintf(&names, "%d %d\n", storedSearchReportsVersion, domain.AnchoredSessionRuleVersion)
	seen := map[reflect.Type]bool{}
	var describe func(reflect.Type)
	describe = func(kind reflect.Type) {
		fmt.Fprintf(&names, "%s %s\n", kind, kind.Kind())
		if seen[kind] {
			return
		}
		seen[kind] = true
		switch kind.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			describe(kind.Elem())
		case reflect.Map:
			describe(kind.Key())
			describe(kind.Elem())
		case reflect.Struct:
			for index := range kind.NumField() {
				if field := kind.Field(index); field.IsExported() {
					names.WriteString(field.Name + " ")
					describe(field.Type)
				}
			}
		}
	}
	describe(reflect.TypeFor[storedSearchReport]())
	digest := sha256.Sum256([]byte(names.String()))
	return digest[:]
})

// stored is the reports of the directory as they are stored, or nil when they
// are too large.
func (d *anchoredSearchDirectory) stored() ([]byte, error) {
	reports := make([]storedSearchReport, 0, len(d.reports))
	for _, report := range d.reports {
		if !report.missing {
			reports = append(reports, storedSearchReport{report.mark, report.session, report.stored})
		}
	}
	raw := bytes.NewBuffer(bytes.Clone(storedSearchReportsFormat()))
	if err := gob.NewEncoder(raw).Encode(reports); err != nil {
		return nil, err
	}
	if raw.Len() > storedSearchReportsBytes {
		return nil, nil
	}
	return raw.Bytes(), nil
}

// storedSearchReports reads the reports stored of the repository, or nil when
// there are none this server reads. Only their marks say whether they are
// current: the directory is for currentAnchoredReports.
func (s *Service) storedSearchReports(ctx context.Context, repo domain.ContentHash) (*anchoredSearchDirectory, error) {
	store, err := s.searchPackStore(ctx)
	if err != nil || store == nil {
		return nil, err
	}
	raw, err := store.ReadSearchReports(ctx, repo)
	if err != nil {
		return nil, err
	}
	format := storedSearchReportsFormat()
	if !bytes.HasPrefix(raw, format) {
		return nil, nil
	}
	var reports []storedSearchReport
	if err := gob.NewDecoder(bytes.NewReader(raw[len(format):])).Decode(&reports); err != nil {
		log.Printf("session search: the reports stored of repository %s are not read: %v", repo, err)
		return nil, nil
	}
	directory := &anchoredSearchDirectory{reports: make([]*anchoredSearchReport, len(reports))}
	for index, report := range reports {
		read := &anchoredSearchReport{mark: report.Mark, stored: report.Ranges}
		read.hold(restoredForSearch(report.Session))
		directory.reports[index] = read
	}
	return directory, nil
}

// restoredForSearch puts back the lists that ForSearch leaves empty, which are
// not stored.
func restoredForSearch(session domain.AnchoredSession) domain.AnchoredSession {
	if session.Body.Segments == nil {
		session.Body.Segments = []domain.AnchoredSegment{}
	}
	for index := range session.Body.Segments {
		if segment := &session.Body.Segments[index]; segment.Commits == nil {
			segment.Commits = []domain.AnchoredCommit{}
		}
	}
	if part := session.Body.Uncommitted; part != nil && part.Places == nil {
		part.Places = []domain.AnchoredPlace{}
	}
	return session
}
