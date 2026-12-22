package app

import (
	"context"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SegmentReportService reads everything again on each call and computes the
// report from those records alone. It keeps nothing between calls and has no
// store, so it cannot write.
type SegmentReportService struct {
	git     outbound.GitRecordSource
	sources []outbound.SessionRecordSource
	// atOnce reads the tools' records at the same time.
	atOnce bool
}

// NewSegmentReportService creates the service over Git and the given tools.
func NewSegmentReportService(git outbound.GitRecordSource, sources ...outbound.SessionRecordSource) *SegmentReportService {
	return &SegmentReportService{git: git, sources: sources}
}

// ReadingAtOnce reads every tool's records at the same time. The inputs are
// put together in the order of the tools, as reading them one by one does.
func (s *SegmentReportService) ReadingAtOnce() *SegmentReportService {
	s.atOnce = true
	return s
}

var _ inbound.SegmentReporter = (*SegmentReportService)(nil)

// SegmentReport reports the repository holding cwd.
func (s *SegmentReportService) SegmentReport(ctx context.Context, cwd string) (domain.SegmentReport, error) {
	inputs, err := s.read(ctx, cwd)
	if err != nil {
		return domain.SegmentReport{}, err
	}
	return domain.BuildSegmentReport(inputs), nil
}

// read collects what Git and every tool recorded for the repository holding cwd.
func (s *SegmentReportService) read(ctx context.Context, cwd string) (domain.SegmentInputs, error) {
	git, unread, err := s.git.ReadGitRecords(ctx, cwd)
	if err != nil {
		return domain.SegmentInputs{}, err
	}
	inputs := domain.SegmentInputs{Git: git, Unread: unread}
	if source, ok := s.git.(outbound.CommitFileSource); ok {
		inputs.CommitFiles = commitFilesOf(ctx, source, git.Root)
	}
	scope := git.ScopeOf()
	batches := make([]domain.SessionRecordBatch, len(s.sources))
	errs := make([]error, len(s.sources))
	if s.atOnce {
		var wg sync.WaitGroup
		for index, source := range s.sources {
			wg.Add(1)
			go func() {
				defer wg.Done()
				batches[index], errs[index] = source.ReadSessionRecords(ctx, scope)
			}()
		}
		wg.Wait()
	}
	for index, source := range s.sources {
		if !s.atOnce {
			batches[index], errs[index] = source.ReadSessionRecords(ctx, scope)
		}
		batch, err := batches[index], errs[index]
		if err != nil {
			return domain.SegmentInputs{}, err
		}
		inputs.Sessions = append(inputs.Sessions, batch.Sessions...)
		inputs.Calls = append(inputs.Calls, batch.Calls...)
		inputs.Unread = append(inputs.Unread, batch.Unread...)
		// A folder a tool reached a worktree through, by a link or
		// junction, is that worktree's for the report.
		inputs.Git.AddFolderAliases(batch.FolderAliases())
	}
	if err := ctx.Err(); err != nil {
		return domain.SegmentInputs{}, err
	}
	return inputs, nil
}

// commitFilesOf reads the files of each commit once, however often a report
// is built from the same inputs. A commit whose files cannot be read links
// nothing by them.
func commitFilesOf(ctx context.Context, source outbound.CommitFileSource, root string) func(sha string) ([]string, bool) {
	type read struct {
		files []string
		ok    bool
	}
	var mu sync.Mutex
	known := map[string]read{}
	return func(sha string) ([]string, bool) {
		mu.Lock()
		defer mu.Unlock()
		if kept, done := known[sha]; done {
			return kept.files, kept.ok
		}
		files, err := source.CommitFiles(ctx, root, sha)
		known[sha] = read{files, err == nil}
		return files, err == nil
	}
}
