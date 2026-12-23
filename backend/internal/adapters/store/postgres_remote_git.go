//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RemoteGitStore = (*PostgresStore)(nil)

// remoteGitRequestChannel is the notification channel a request for a read is
// announced on. PostgreSQL delivers a notification when the transaction that
// sent it is committed, to every connection that listens, in any process.
const remoteGitRequestChannel = "cxt_remote_git_asked"

// remoteGitListenRetry is the pause before a lost listening connection is
// opened again.
var remoteGitListenRetry = 5 * time.Second

// remoteGitListener takes a connection out of the pool for good and listens
// on it: a connection that waits for notifications serves nothing else.
func (s *PostgresStore) remoteGitListener(ctx context.Context) (*pgx.Conn, error) {
	acquired, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	conn := acquired.Hijack()
	if _, err := conn.Exec(ctx, "LISTEN "+remoteGitRequestChannel); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return conn, nil
}

func (s *PostgresStore) ListenRemoteGitRequests(asked func(domain.ContentHash)) (func(), error) {
	if asked == nil {
		return nil, domain.ErrValidation
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := s.remoteGitListener(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			for {
				notification, err := conn.WaitForNotification(ctx)
				if err != nil {
					break
				}
				if repo := domain.ContentHash(notification.Payload); domain.ValidateContentHash(repo) == nil {
					asked(repo)
				}
			}
			_ = conn.Close(context.Background())
			// The connection was lost, or listening was stopped. What is asked
			// until it is back is found by the look for due repositories.
			for conn = nil; conn == nil; {
				select {
				case <-ctx.Done():
					return
				case <-time.After(remoteGitListenRetry):
				}
				conn, _ = s.remoteGitListener(ctx)
			}
		}
	}()
	return func() { cancel(); <-done }, nil
}

// storedRemoteGitState is the body of a row of remote_git_state: the reading
// state, and beside it the marks of the lists. A server from before the marks
// leaves them out when it writes the row, which it does when its pass begins,
// before it changes a list: what it changes is so never found under a mark it
// did not move. The next claim gives the lists new ones.
type storedRemoteGitState struct {
	domain.RemoteGitState
	Marks domain.RemoteGitMarks `json:"marks"`
}

func decodeRemoteGitState(body []byte, repo domain.ContentHash) (storedRemoteGitState, error) {
	var state storedRemoteGitState
	if err := json.Unmarshal(body, &state); err != nil {
		return storedRemoteGitState{}, fmt.Errorf("%w: invalid stored remote git state: %v", domain.ErrIntegrity, err)
	}
	if err := state.Validate(); err != nil || state.RepoID != repo {
		return storedRemoteGitState{}, fmt.Errorf("%w: invalid stored remote git state", domain.ErrIntegrity)
	}
	return state, nil
}

func (s *PostgresStore) GetRemoteGitState(ctx context.Context, repo domain.ContentHash) (domain.RemoteGitState, error) {
	state, _, err := s.GetMarkedRemoteGitState(ctx, repo)
	return state, err
}

var _ outbound.RemoteGitLists = (*PostgresStore)(nil)

func (s *PostgresStore) GetMarkedRemoteGitState(ctx context.Context, repo domain.ContentHash) (domain.RemoteGitState, domain.RemoteGitMarks, error) {
	if err := validateHash(repo); err != nil {
		return domain.RemoteGitState{}, domain.RemoteGitMarks{}, err
	}
	var body []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT body FROM remote_git_state WHERE repo_id=$1`, repo).Scan(&body); err != nil {
		return domain.RemoteGitState{}, domain.RemoteGitMarks{}, mapNoRows(err)
	}
	state, err := decodeRemoteGitState(body, repo)
	return state.RemoteGitState, state.Marks, err
}

// moveRemoteGitMark gives a list ("pulls", "branches" or "commits") another
// mark, in the transaction that changed the list. The row is locked until that
// ends, so of two changes at once the one committed last also leaves the last
// mark.
func moveRemoteGitMark(ctx context.Context, tx pgx.Tx, repo domain.ContentHash, list string) error {
	_, err := tx.Exec(ctx, `UPDATE remote_git_state SET body = body || jsonb_build_object('marks', COALESCE(body->'marks', '{}'::jsonb) || jsonb_build_object($2::text, $3::text))
 WHERE repo_id=$1`, repo, list, domain.NewRemoteGitMark())
	return err
}

// ClaimRemoteGitSync takes the claim with one conditional statement, so that
// of two workers asking at once one gets it. That statement applies the rule
// domain.ClaimRemoteGitPass states: no claim is still held, and the next pass
// is due or what is stored was read from another origin. What follows, inside
// the same transaction, belongs to the worker that got the claim.
func (s *PostgresStore) ClaimRemoteGitSync(ctx context.Context, repo domain.ContentHash, origin string, now time.Time, lease time.Duration) (domain.RemoteGitState, error) {
	if lease <= 0 {
		return domain.RemoteGitState{}, fmt.Errorf("%w: a claim needs a lease", domain.ErrValidation)
	}
	now = now.UTC()
	fresh := storedRemoteGitState{domain.NewRemoteGitState(repo, origin, now).Started(now), domain.RemoteGitMarks{}.Complete()}
	if err := fresh.Validate(); err != nil {
		return domain.RemoteGitState{}, err
	}
	body, err := json.Marshal(fresh)
	if err != nil {
		return domain.RemoteGitState{}, err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return domain.RemoteGitState{}, err
	}
	defer rollbackPG(tx)
	var stored []byte
	if err := tx.QueryRow(ctx, `INSERT INTO remote_git_state(repo_id,body,next_at,claimed_until) VALUES($1,$2,$3,$4)
 ON CONFLICT (repo_id) DO UPDATE SET claimed_until=EXCLUDED.claimed_until
 WHERE (remote_git_state.claimed_until IS NULL OR remote_git_state.claimed_until <= $5)
   AND (remote_git_state.next_at <= $5 OR remote_git_state.body->>'git_origin' <> $6)
 RETURNING body`, repo, body, fresh.NextAt, now.Add(lease), now, origin).Scan(&stored); err != nil {
		return domain.RemoteGitState{}, mapNoRows(err)
	}
	state, err := decodeRemoteGitState(stored, repo)
	if err != nil {
		return domain.RemoteGitState{}, err
	}
	if state.GitOrigin != origin {
		// What is stored was read from another origin: none of it is kept.
		for _, statement := range []string{
			`DELETE FROM remote_git_commits WHERE repo_id=$1`,
			`DELETE FROM remote_git_branches WHERE repo_id=$1`,
			`DELETE FROM remote_git_pulls WHERE repo_id=$1`,
			`DELETE FROM remote_git_pushes WHERE repo_id=$1`,
		} {
			if _, err := tx.Exec(ctx, statement, repo); err != nil {
				return domain.RemoteGitState{}, err
			}
		}
		state = fresh
	} else {
		state.RemoteGitState, state.Marks = state.Started(now), state.Marks.Complete()
	}
	if body, err = json.Marshal(state); err != nil {
		return domain.RemoteGitState{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE remote_git_state SET body=$2, next_at=$3 WHERE repo_id=$1`, repo, body, state.NextAt); err != nil {
		return domain.RemoteGitState{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.RemoteGitState{}, err
	}
	return state.RemoteGitState, nil
}

// FinishRemoteGitSync keeps the marks as they are stored: the state is the
// one the pass began with, and its writes moved them since.
func (s *PostgresStore) FinishRemoteGitSync(ctx context.Context, state domain.RemoteGitState) error {
	if err := state.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE remote_git_state SET body=$2::jsonb || jsonb_build_object('marks', COALESCE(body->'marks', '{}'::jsonb)), next_at=$3, claimed_until=NULL
 WHERE repo_id=$1`, state.RepoID, body, state.NextAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) RequestRemoteGitSync(ctx context.Context, repo domain.ContentHash, now time.Time) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	var body []byte
	err = tx.QueryRow(ctx, `SELECT body FROM remote_git_state WHERE repo_id=$1 FOR UPDATE`, repo).Scan(&body)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// A repository never read has no state to change, and its first pass is
	// due: the listeners are told of it all the same, so that it starts.
	if err == nil {
		state, err := decodeRemoteGitState(body, repo)
		if err != nil {
			return err
		}
		state.RemoteGitState = state.Request(now)
		if body, err = json.Marshal(state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE remote_git_state SET body=$2, next_at=$3 WHERE repo_id=$1`, repo, body, state.NextAt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, remoteGitRequestChannel, string(repo)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const remoteGitCommitColumns = `stored.sha,stored.parents,stored.author_name,stored.author_email,stored.authored_at,stored.committed_at,stored.subject,stored.head`

func scanRemoteGitCommits(rows pgx.Rows, err error) ([]domain.RemoteCommit, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	commits := []domain.RemoteCommit{}
	for rows.Next() {
		var commit domain.RemoteCommit
		if err := rows.Scan(&commit.SHA, &commit.Parents, &commit.AuthorName, &commit.AuthorEmail, &commit.AuthoredAt, &commit.CommittedAt, &commit.Subject, &commit.Head); err != nil {
			return nil, err
		}
		commit = remoteGitCommit(commit)
		if err := commit.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid stored remote commit", domain.ErrIntegrity)
		}
		commits = append(commits, commit)
	}
	return commits, rows.Err()
}

// PutRemoteCommits adds the commits in one statement. A commit that is stored
// already is left as it is.
func (s *PostgresStore) PutRemoteCommits(ctx context.Context, repo domain.ContentHash, commits []domain.RemoteCommit) (int, error) {
	if err := validateHash(repo); err != nil {
		return 0, err
	}
	count := len(commits)
	shas, parents, names, emails, subjects := make([]string, 0, count), make([]string, 0, count), make([]string, 0, count), make([]string, 0, count), make([]string, 0, count)
	authored, committed := make([]time.Time, 0, count), make([]time.Time, 0, count)
	heads := make([]string, 0, count)
	for _, commit := range commits {
		if err := commit.Validate(); err != nil {
			return 0, err
		}
		shas, parents = append(shas, commit.SHA), append(parents, strings.Join(commit.Parents, ","))
		names, emails, subjects = append(names, commit.AuthorName), append(emails, commit.AuthorEmail), append(subjects, commit.Subject)
		authored, committed = append(authored, commit.AuthoredAt.UTC()), append(committed, commit.CommittedAt.UTC())
		heads = append(heads, commit.Head)
	}
	if count == 0 {
		return 0, nil
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer rollbackPG(tx)
	tag, err := tx.Exec(ctx, `INSERT INTO remote_git_commits(repo_id,sha,parents,author_name,author_email,authored_at,committed_at,subject,head)
 SELECT $1, listed.sha, string_to_array(listed.parents, ','), listed.author_name, listed.author_email, listed.authored_at, listed.committed_at, listed.subject, listed.head
 FROM unnest($2::text[],$3::text[],$4::text[],$5::text[],$6::timestamptz[],$7::timestamptz[],$8::text[],$9::text[])
  AS listed(sha,parents,author_name,author_email,authored_at,committed_at,subject,head)
 ON CONFLICT (repo_id,sha) DO NOTHING`, repo, shas, parents, names, emails, authored, committed, subjects, heads)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		if err := moveRemoteGitMark(ctx, tx, repo, "commits"); err != nil {
			return 0, err
		}
	}
	return int(tag.RowsAffected()), tx.Commit(ctx)
}

func (s *PostgresStore) MissingRemoteCommits(ctx context.Context, repo domain.ContentHash, shas []string) ([]string, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	asked, err := remoteGitSHAs(shas)
	if err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT asked.sha FROM unnest($2::text[]) WITH ORDINALITY AS asked(sha,place)
 WHERE NOT EXISTS (SELECT 1 FROM remote_git_commits stored WHERE stored.repo_id=$1 AND stored.sha=asked.sha)
 ORDER BY asked.place`, repo, asked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	missing := []string{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		missing = append(missing, sha)
	}
	return missing, rows.Err()
}

func (s *PostgresStore) GetRemoteCommits(ctx context.Context, repo domain.ContentHash, shas []string) ([]domain.RemoteCommit, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	asked, err := remoteGitSHAs(shas)
	if err != nil {
		return nil, err
	}
	return scanRemoteGitCommits(s.db(ctx).Query(ctx, `SELECT `+remoteGitCommitColumns+`
 FROM unnest($2::text[]) WITH ORDINALITY AS asked(sha,place)
 JOIN remote_git_commits stored ON stored.repo_id=$1 AND stored.sha=asked.sha
 ORDER BY asked.place`, repo, asked))
}

func (s *PostgresStore) ListRemoteCommits(ctx context.Context, repo domain.ContentHash, before domain.RemoteCommitCursor, limit int) ([]domain.RemoteCommit, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if err := remoteGitLimit(limit); err != nil {
		return nil, err
	}
	if before.IsZero() {
		return scanRemoteGitCommits(s.db(ctx).Query(ctx, `SELECT `+remoteGitCommitColumns+` FROM remote_git_commits stored
 WHERE stored.repo_id=$1 ORDER BY stored.committed_at DESC, stored.sha DESC LIMIT $2`, repo, limit))
	}
	return scanRemoteGitCommits(s.db(ctx).Query(ctx, `SELECT `+remoteGitCommitColumns+` FROM remote_git_commits stored
 WHERE stored.repo_id=$1 AND (stored.committed_at, stored.sha) < ($2::timestamptz, $3::text)
 ORDER BY stored.committed_at DESC, stored.sha DESC LIMIT $4`, repo, before.CommittedAt.UTC(), before.SHA, limit))
}

func (s *PostgresStore) SearchRemoteCommits(ctx context.Context, repo domain.ContentHash, query string, limit int) ([]domain.RemoteCommit, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if err := remoteGitLimit(limit); err != nil {
		return nil, err
	}
	if query == "" {
		return []domain.RemoteCommit{}, nil
	}
	return scanRemoteGitCommits(s.db(ctx).Query(ctx, `SELECT `+remoteGitCommitColumns+` FROM remote_git_commits stored
 WHERE stored.repo_id=$1 AND (position(lower($2::text) in lower(stored.subject)) > 0 OR starts_with(stored.sha, lower($2::text)))
 ORDER BY stored.committed_at DESC, stored.sha DESC LIMIT $3`, repo, query, limit))
}

// ListRemoteCommitTitles costs the database no more than one search for a
// rare word (SearchRemoteCommits). It leaves to the caller's processor what
// both do alike: the order, and the lower case of a subject in ASCII. Which
// other letters the database knows depends on its locale, so it says those.
func (s *PostgresStore) ListRemoteCommitTitles(ctx context.Context, repo domain.ContentHash, most int) ([]domain.RemoteCommitTitle, bool, error) {
	if err := validateHash(repo); err != nil {
		return nil, false, err
	}
	if err := remoteGitLimit(most); err != nil {
		return nil, false, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT sha, subject, CASE WHEN octet_length(subject) <> length(subject) THEN lower(subject) END, committed_at
 FROM remote_git_commits WHERE repo_id=$1 LIMIT $2`, repo, most+1)
	if err != nil {
		return nil, false, err
	}
	titles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RemoteCommitTitle, error) {
		var commit domain.RemoteCommitTitle
		var lower *string
		if err := row.Scan(&commit.SHA, &commit.Subject, &lower, &commit.CommittedAt); err != nil {
			return commit, err
		}
		if lower != nil {
			commit.Lower = *lower
		} else {
			commit.Lower = strings.ToLower(commit.Subject)
		}
		commit.CommittedAt = commit.CommittedAt.UTC()
		return commit, nil
	})
	if err != nil || len(titles) > most {
		return nil, false, err
	}
	slices.SortFunc(titles, func(left, right domain.RemoteCommitTitle) int {
		if order := right.CommittedAt.Compare(left.CommittedAt); order != 0 {
			return order
		}
		return strings.Compare(right.SHA, left.SHA)
	})
	return titles, true, nil
}

func (s *PostgresStore) RemoteCommitFrontier(ctx context.Context, repo domain.ContentHash, limit int) ([]string, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if err := remoteGitLimit(limit); err != nil {
		return nil, err
	}
	unreadable := []string{}
	if state, err := s.GetRemoteGitState(ctx, repo); err == nil {
		unreadable = append(unreadable, state.Unreadable...)
	} else if !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT DISTINCT named.parent FROM remote_git_commits child CROSS JOIN LATERAL unnest(child.parents) AS named(parent)
 WHERE child.repo_id=$1
   AND NOT EXISTS (SELECT 1 FROM remote_git_commits stored WHERE stored.repo_id=$1 AND stored.sha=named.parent)
   AND named.parent <> ALL($2::text[])
 ORDER BY named.parent LIMIT $3`, repo, unreadable, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	frontier := []string{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		frontier = append(frontier, sha)
	}
	return frontier, rows.Err()
}

func (s *PostgresStore) FindRemoteCommitCopies(ctx context.Context, repo domain.ContentHash, keys []domain.RemoteCommitKey) ([]domain.RemoteCommit, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	wanted, err := remoteGitKeys(keys)
	if err != nil {
		return nil, err
	}
	authored, emails, subjects := make([]time.Time, 0, len(wanted)), make([]string, 0, len(wanted)), make([]string, 0, len(wanted))
	for _, key := range wanted {
		authored, emails, subjects = append(authored, key.AuthoredAt), append(emails, key.AuthorEmail), append(subjects, key.Subject)
	}
	return scanRemoteGitCommits(s.db(ctx).Query(ctx, `SELECT `+remoteGitCommitColumns+`
 FROM unnest($2::timestamptz[],$3::text[],$4::text[]) AS wanted(authored_at,author_email,subject)
 JOIN remote_git_commits stored ON stored.repo_id=$1 AND stored.authored_at=wanted.authored_at
  AND stored.author_email=wanted.author_email AND stored.subject=wanted.subject
 ORDER BY stored.sha`, repo, authored, emails, subjects))
}

// ReplaceRemoteBranches removes the names that are gone and writes the ones
// that are new or moved, so that an unchanged list writes nothing.
func (s *PostgresStore) ReplaceRemoteBranches(ctx context.Context, repo domain.ContentHash, branches []domain.RemoteBranch) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	listed, err := remoteGitBranches(branches)
	if err != nil {
		return err
	}
	names, shas := make([]string, 0, len(listed)), make([]string, 0, len(listed))
	for _, branch := range listed {
		names, shas = append(names, branch.Name), append(shas, branch.SHA)
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	gone, err := tx.Exec(ctx, `DELETE FROM remote_git_branches WHERE repo_id=$1 AND name <> ALL($2::text[])`, repo, names)
	if err != nil {
		return err
	}
	written, err := tx.Exec(ctx, `INSERT INTO remote_git_branches(repo_id,name,sha)
 SELECT $1, listed.name, listed.sha FROM unnest($2::text[],$3::text[]) AS listed(name,sha)
 ON CONFLICT (repo_id,name) DO UPDATE SET sha=EXCLUDED.sha WHERE remote_git_branches.sha <> EXCLUDED.sha`, repo, names, shas)
	if err != nil {
		return err
	}
	if gone.RowsAffected()+written.RowsAffected() > 0 {
		if err := moveRemoteGitMark(ctx, tx, repo, "branches"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListRemoteBranches(ctx context.Context, repo domain.ContentHash) ([]domain.RemoteBranch, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT name,sha FROM remote_git_branches WHERE repo_id=$1`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	branches := []domain.RemoteBranch{}
	for rows.Next() {
		var branch domain.RemoteBranch
		if err := rows.Scan(&branch.Name, &branch.SHA); err != nil {
			return nil, err
		}
		branches = append(branches, branch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The order of names is the same in both stores, whatever the database
	// collation is.
	listed, err := remoteGitBranches(branches)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid stored remote branch", domain.ErrIntegrity)
	}
	return listed, nil
}

// PutRemotePull replaces the pull request and its commit list as one change.
// The commit list lives in its own table, in the provider's order.
func (s *PostgresStore) PutRemotePull(ctx context.Context, repo domain.ContentHash, pull domain.RemotePull) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if err := pull.Validate(); err != nil {
		return err
	}
	pull = remoteGitPull(pull)
	commits := pull.Commits
	pull.Commits = nil
	body, err := json.Marshal(pull)
	if err != nil {
		return err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	if _, err := tx.Exec(ctx, `INSERT INTO remote_git_pulls(repo_id,number,body) VALUES($1,$2,$3)
 ON CONFLICT (repo_id,number) DO UPDATE SET body=EXCLUDED.body`, repo, pull.Number, body); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM remote_git_pull_commits WHERE repo_id=$1 AND number=$2`, repo, pull.Number); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO remote_git_pull_commits(repo_id,number,position,sha)
 SELECT $1, $2, listed.place-1, listed.sha FROM unnest($3::text[]) WITH ORDINALITY AS listed(sha,place)`, repo, pull.Number, commits); err != nil {
		return err
	}
	if err := moveRemoteGitMark(ctx, tx, repo, "pulls"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListRemotePulls(ctx context.Context, repo domain.ContentHash) ([]domain.RemotePull, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	db := s.db(ctx)
	commits := map[int][]string{}
	listed, err := db.Query(ctx, `SELECT number,sha FROM remote_git_pull_commits WHERE repo_id=$1 ORDER BY number, position`, repo)
	if err != nil {
		return nil, err
	}
	defer listed.Close()
	for listed.Next() {
		var number int
		var sha string
		if err := listed.Scan(&number, &sha); err != nil {
			return nil, err
		}
		commits[number] = append(commits[number], sha)
	}
	if err := listed.Err(); err != nil {
		return nil, err
	}
	listed.Close()
	rows, err := db.Query(ctx, `SELECT number,body FROM remote_git_pulls WHERE repo_id=$1 ORDER BY number DESC`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pulls := []domain.RemotePull{}
	for rows.Next() {
		var number int
		var body []byte
		if err := rows.Scan(&number, &body); err != nil {
			return nil, err
		}
		var pull domain.RemotePull
		if err := json.Unmarshal(body, &pull); err != nil {
			return nil, fmt.Errorf("%w: invalid stored pull request: %v", domain.ErrIntegrity, err)
		}
		pull.Commits = commits[number]
		pull = remoteGitPull(pull)
		if err := pull.Validate(); err != nil || pull.Number != number {
			return nil, fmt.Errorf("%w: invalid stored pull request", domain.ErrIntegrity)
		}
		pulls = append(pulls, pull)
	}
	return pulls, rows.Err()
}

var _ outbound.RemotePullTitles = (*PostgresStore)(nil)

func (s *PostgresStore) ListRemotePullTitles(ctx context.Context, repo domain.ContentHash) ([]domain.RemotePull, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT number, body->>'title', body->>'head_ref', body->>'updated_at' FROM remote_git_pulls WHERE repo_id=$1 ORDER BY number DESC`, repo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RemotePull, error) {
		var pull domain.RemotePull
		var title, head, updated *string
		if err := row.Scan(&pull.Number, &title, &head, &updated); err != nil {
			return pull, err
		}
		if title == nil || head == nil || updated == nil {
			return pull, fmt.Errorf("%w: invalid stored pull request", domain.ErrIntegrity)
		}
		at, err := time.Parse(time.RFC3339, *updated)
		if err != nil {
			return pull, fmt.Errorf("%w: invalid stored pull request: %v", domain.ErrIntegrity, err)
		}
		pull.Title, pull.HeadRef, pull.UpdatedAt = *title, *head, at.UTC()
		return pull, nil
	})
}

var _ outbound.RemotePushStore = (*PostgresStore)(nil)

func (s *PostgresStore) RecordRemotePushes(ctx context.Context, repo domain.ContentHash, pushes []domain.RemoteBranchPush) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	branches, shas, times := make([]string, 0, len(pushes)), make([]string, 0, len(pushes)), make([]time.Time, 0, len(pushes))
	for _, push := range pushes {
		if err := push.Validate(); err != nil {
			return err
		}
		branches, shas, times = append(branches, push.Branch), append(shas, push.SHA), append(times, push.SeenAt.UTC())
	}
	if len(pushes) == 0 {
		return nil
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO remote_git_pushes(repo_id,branch,sha,seen_at)
 SELECT $1, seen.branch, seen.sha, seen.seen_at FROM unnest($2::text[],$3::text[],$4::timestamptz[]) AS seen(branch,sha,seen_at)
 ON CONFLICT (repo_id,branch,seen_at) DO NOTHING`, repo, branches, shas, times)
	return err
}

func (s *PostgresStore) ListRemotePushes(ctx context.Context, repo domain.ContentHash, branches []string) ([]domain.RemoteBranchPush, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if branches == nil {
		branches = []string{}
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT branch, sha, seen_at FROM remote_git_pushes WHERE repo_id=$1 AND branch = ANY($2::text[]) ORDER BY seen_at, branch, sha`, repo, branches)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pushes := []domain.RemoteBranchPush{}
	for rows.Next() {
		var push domain.RemoteBranchPush
		if err := rows.Scan(&push.Branch, &push.SHA, &push.SeenAt); err != nil {
			return nil, err
		}
		push.SeenAt = push.SeenAt.UTC()
		pushes = append(pushes, push)
	}
	return pushes, rows.Err()
}

func (s *PostgresStore) ListRecentRemotePushes(ctx context.Context, repo domain.ContentHash, limit int) ([]domain.RemoteBranchPush, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if limit < 0 {
		limit = 0
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT branch, sha, seen_at FROM remote_git_pushes WHERE repo_id=$1 ORDER BY seen_at DESC, branch DESC, sha DESC LIMIT $2`, repo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pushes := []domain.RemoteBranchPush{}
	for rows.Next() {
		var push domain.RemoteBranchPush
		if err := rows.Scan(&push.Branch, &push.SHA, &push.SeenAt); err != nil {
			return nil, err
		}
		push.SeenAt = push.SeenAt.UTC()
		pushes = append(pushes, push)
	}
	return pushes, rows.Err()
}
