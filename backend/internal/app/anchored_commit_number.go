package app

import (
	"context"
	"sort"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// anchoredCommitCandidates is how many commits are listed when several
// numbers begin alike.
const anchoredCommitCandidates = 10

// ResolveAnchoredCommit finds the commit a number names to the reader. A full
// number names its commit, whatever is known of it. The beginning of one names
// the commits a search of the repository finds by it: those on the remote, and
// those of the sessions the reader may read. A commit only a part names that is
// not open to the reader is not among them, so the answer is the same as when
// it does not exist.
func (s *Service) ResolveAnchoredCommit(ctx context.Context, repo domain.ContentHash, given string) (domain.AnchoredCommitMatch, error) {
	if err := validateHashes(repo); err != nil {
		return domain.AnchoredCommitMatch{}, err
	}
	digits, err := domain.NormalizeAnchoredCommit(given)
	if err != nil {
		return domain.AnchoredCommitMatch{}, err
	}
	if domain.ValidAnchoredCommitSHA(digits) {
		return domain.AnchoredCommitMatch{Commit: digits}, nil
	}
	// It reads the lists a search reads, so it takes the turn of one.
	ctx, leave, err := s.enterSearch(ctx)
	if err != nil {
		return domain.AnchoredCommitMatch{}, err
	}
	defer leave()
	found, err := repositoryRead(ctx, s, func(bound context.Context) ([]domain.AnchoredSearchHit, error) {
		return s.anchoredCommitsBeginning(bound, repo, digits)
	})
	if err != nil {
		return domain.AnchoredCommitMatch{}, err
	}
	var match domain.AnchoredCommitMatch
	if len(found) == 1 {
		match.Commit = found[0].Commit
		return match, nil
	}
	if len(found) > anchoredCommitCandidates {
		found, match.More = found[:anchoredCommitCandidates], true
	}
	for _, hit := range found {
		match.Candidates = append(match.Candidates, domain.AnchoredCommitCandidate{SHA: hit.Commit, Subject: hit.Title, At: hit.At})
	}
	return match, nil
}

// anchoredCommitsBeginning lists the commits the reader may know whose
// numbers begin with the digits, the newest first.
func (s *Service) anchoredCommitsBeginning(ctx context.Context, repo domain.ContentHash, digits string) ([]domain.AnchoredSearchHit, error) {
	actor, err := anchoredReadActor(ctx)
	if err != nil {
		return nil, err
	}
	remote, lists, err := s.readSearchedRemote(ctx, repo)
	if err != nil {
		return nil, err
	}
	var found []domain.AnchoredSearchHit
	listed := map[string]struct{}{}
	if lists != nil {
		matched, err := lists.matchingCommits(ctx, remote, repo, digits, searchedRemoteCommits)
		if err != nil {
			return nil, err
		}
		for _, commit := range matched {
			// A subject may quote the digits.
			if strings.HasPrefix(commit.SHA, digits) {
				at := commit.CommittedAt
				listed[commit.SHA] = struct{}{}
				found = append(found, domain.AnchoredSearchHit{Title: commit.Subject, Commit: commit.SHA, At: &at})
			}
		}
	}
	directory, err := s.anchoredSearchReports(ctx, repo, &anchoredSearchTimes{})
	if err != nil {
		return nil, err
	}
	views, err := s.anchoredSearchViews(ctx, repo, actor, directory)
	if err != nil {
		return nil, err
	}
	reported := reportedCommits{listed: listed}
	for _, report := range directory.reports {
		if view, ok := views.of(report); ok && strings.Contains(report.commits, digits) {
			reported.add(view, func(commit domain.AnchoredCommit) bool { return strings.HasPrefix(commit.SHA, digits) })
		}
	}
	found = append(found, reported.hits...)
	sort.Slice(found, func(i, j int) bool { return newerSearchHit(found[i], found[j]) })
	return found, nil
}
