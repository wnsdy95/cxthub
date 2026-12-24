//go:build postgres

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// The packs of the words of conversations (migration 0210).

var _ outbound.SearchIndexStore = (*PostgresStore)(nil)

const (
	searchPackLists = 1
	searchPackMarks = 2
	// searchPackBatchBytes is how much of a pack one statement writes.
	searchPackBatchBytes = 1 << 20
)

func searchPackKind(marks bool) int16 {
	if marks {
		return searchPackMarks
	}
	return searchPackLists
}

func (s *PostgresStore) searchPackRights(ctx context.Context, tables, rights []string) (bool, error) {
	var held bool
	err := s.db(ctx).QueryRow(ctx, `SELECT bool_and(coalesce(has_table_privilege(current_user, to_regclass(name), wanted), false)) FROM unnest($1::text[],$2::text[]) AS n(name, wanted)`, tables, rights).Scan(&held)
	return held, err
}

// SearchPacksReadable asks for pg_control_system() as well: reading and
// writing the stored reports calls it. Everyone may execute it unless whoever
// runs the database server revoked that, which no script of ours can undo.
func (s *PostgresStore) SearchPacksReadable(ctx context.Context) (bool, error) {
	var named bool
	if err := s.db(ctx).QueryRow(ctx, `SELECT has_function_privilege(current_user, 'pg_catalog.pg_control_system()', 'EXECUTE')`).Scan(&named); err != nil || !named {
		return false, err
	}
	return s.searchPackRights(ctx, []string{"public.search_packs", "public.search_pack_groups", "public.search_repositories"}, []string{"SELECT", "SELECT", "SELECT"})
}

func (s *PostgresStore) SearchPacksWritable(ctx context.Context) (bool, error) {
	readable, err := s.SearchPacksReadable(ctx)
	if err != nil || !readable {
		return false, err
	}
	return s.searchPackRights(ctx, []string{"public.search_packs", "public.search_packs", "public.search_pack_groups", "public.search_repositories", "public.search_repositories"},
		[]string{"INSERT", "DELETE", "INSERT", "INSERT", "UPDATE"})
}

func (s *PostgresStore) ListSearchPacks(ctx context.Context, repo domain.ContentHash) ([]domain.SearchPack, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	// The length of a body is known without reading it.
	rows, err := s.db(ctx).Query(ctx, `SELECT pack, octet_length(docs)*4 + octet_length(words) + octet_length(starts)*6 FROM search_packs WHERE repo_id=$1 ORDER BY pack`, repo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.SearchPack])
}

func (s *PostgresStore) ReadSearchPacks(ctx context.Context, repo domain.ContentHash, packs []int64) ([]domain.StoredSearchPack, error) {
	if len(packs) == 0 {
		return nil, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT pack, docs, words, starts, (SELECT body FROM search_pack_groups g WHERE g.pack=p.pack AND kind=$3 AND place=0)
 FROM search_packs p WHERE repo_id=$1 AND pack=ANY($2::bigint[]) ORDER BY pack`, repo, packs, searchPackKind(false))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.StoredSearchPack, error) {
		var pack domain.StoredSearchPack
		err := row.Scan(&pack.ID, &pack.Docs, &pack.Words, &pack.Starts, &pack.First)
		return pack, err
	})
}

func (s *PostgresStore) ReadSearchPackGroups(ctx context.Context, groups []domain.SearchPackGroup) (map[domain.SearchPackGroup][]byte, error) {
	read := make(map[domain.SearchPackGroup][]byte, len(groups))
	if len(groups) == 0 {
		return read, nil
	}
	packs, kinds, places := make([]int64, len(groups)), make([]int16, len(groups)), make([]int32, len(groups))
	for index, group := range groups {
		packs[index], kinds[index], places[index] = group.Pack, searchPackKind(group.Marks), int32(group.Place)
	}
	// One by one through the primary key: the planner does not know how few
	// of a pack's groups a query needs.
	rows, err := s.db(ctx).Query(ctx, `SELECT n.pack, n.kind, n.place, g.body FROM unnest($1::bigint[],$2::smallint[],$3::int[]) AS n(pack,kind,place)
 CROSS JOIN LATERAL (SELECT body FROM search_pack_groups WHERE pack=n.pack AND kind=n.kind AND place=n.place OFFSET 0) g`, packs, kinds, places)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var group domain.SearchPackGroup
		var kind int16
		var body []byte
		if err := rows.Scan(&group.Pack, &kind, &group.Place, &body); err != nil {
			return nil, err
		}
		group.Marks = kind == searchPackMarks
		read[group] = body
	}
	return read, rows.Err()
}

func (s *PostgresStore) ReadWholeSearchPack(ctx context.Context, pack int64, marks bool) ([][]byte, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT body FROM search_pack_groups WHERE pack=$1 AND kind=$2 ORDER BY place`, pack, searchPackKind(marks))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[[]byte])
}

func (s *PostgresStore) ReadSearchReports(ctx context.Context, repo domain.ContentHash) ([]byte, error) {
	var reports []byte
	err := s.db(ctx).QueryRow(ctx, `SELECT reports FROM search_repositories WHERE repo_id=$1 AND reports_of=(SELECT system_identifier FROM pg_control_system())`, repo).Scan(&reports)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return reports, err
}

// conversationEventsAt finds events by their place in documents that the
// repository holds: the block with the last first event before it.
const conversationEventsAt = ` FROM unnest($2::text[],$3::int[]) WITH ORDINALITY AS n(doc,event,place)
 CROSS JOIN LATERAL (SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=n.doc OFFSET 0) held
 CROSS JOIN LATERAL (SELECT first_event, byte_offset, block_hash FROM doc_read_block_locations_v3
   WHERE doc_hash=n.doc AND first_event<=n.event ORDER BY first_event DESC LIMIT 1) l
 JOIN doc_read_block_events_v3 e ON e.block_hash=l.block_hash AND e.ordinal=n.event-l.first_event
 JOIN doc_search_events_v2 t ON t.hash=e.event_hash`

func conversationPlaces(events []domain.ConversationEventPlace) (docs []string, places []int32) {
	for _, event := range events {
		docs, places = append(docs, string(event.Doc)), append(places, int32(event.Event))
	}
	return docs, places
}

func (s *PostgresStore) ReadConversationEventsAt(ctx context.Context, repo domain.ContentHash, events []domain.ConversationEventPlace) ([]*domain.DocEventIndex, error) {
	found := make([]*domain.DocEventIndex, len(events))
	if len(events) == 0 {
		return found, nil
	}
	docs, places := conversationPlaces(events)
	rows, err := s.db(ctx).Query(ctx, `SELECT n.place, n.event, l.byte_offset+e.byte_offset, e.byte_length, e.event_hash, e.seq, e.role, t.search_text`+conversationEventsAt, string(repo), docs, places)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var place int
		var event domain.DocEventIndex
		if err := rows.Scan(&place, &event.Index, &event.Offset, &event.Length, &event.Hash, &event.Seq, &event.Role, &event.Text); err != nil {
			return nil, err
		}
		found[place-1] = &event
	}
	return found, rows.Err()
}

func (s *PostgresStore) HoldingConversationEvents(ctx context.Context, repo domain.ContentHash, query string, events []domain.ConversationEventPlace) ([]bool, error) {
	holds := make([]bool, len(events))
	if len(events) == 0 {
		return holds, nil
	}
	docs, places := conversationPlaces(events)
	rows, err := s.db(ctx).Query(ctx, `SELECT n.place`+conversationEventsAt+` WHERE strpos(t.search_lower, $4) > 0`, string(repo), docs, places, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var place int
		if err := rows.Scan(&place); err != nil {
			return nil, err
		}
		holds[place-1] = true
	}
	return holds, rows.Err()
}

// searchPackJointed is how the words of a pack begin that has joints
// (domain.ConversationPack).
var searchPackJointed = domain.ConversationJointedWords()

// NextSearchRepository goes through the repositories by their identifier.
func (s *PostgresStore) NextSearchRepository(ctx context.Context, after domain.ContentHash, format []byte) (domain.ContentHash, error) {
	var repo domain.ContentHash
	err := s.db(ctx).QueryRow(ctx, `SELECT repos.id FROM repos LEFT JOIN repository_revisions r ON r.repo_id=repos.id
 LEFT JOIN search_repositories s ON s.repo_id=repos.id
 WHERE repos.id>$1 AND (s.repo_id IS NULL OR s.again_at<=now() OR (s.graph,s.pending,s.evidence)<>(coalesce(r.graph,0),coalesce(r.pending,0),coalesce(r.evidence,0))
     OR substring(s.reports FROM 1 FOR length($2::bytea))<>$2 OR s.reports_of<>(SELECT system_identifier FROM pg_control_system())
     OR EXISTS (SELECT 1 FROM search_packs p WHERE p.repo_id=repos.id AND substring(p.words FROM 1 FOR length($3::bytea))<>$3))
   AND NOT EXISTS (SELECT 1 FROM repositories w WHERE w.id=repos.repository_id AND w.deleted_at IS NOT NULL)
   AND (s.repo_id IS NOT NULL OR EXISTS (SELECT 1 FROM anchored_sessions a WHERE a.repo_id=repos.id) OR EXISTS (SELECT 1 FROM search_packs p WHERE p.repo_id=repos.id))
 ORDER BY repos.id LIMIT 1`, string(after), format, searchPackJointed).Scan(&repo)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return repo, err
}

// conversationTextsAtOnce is how many blocks of a document one statement
// reads the texts of: a thousand events, which takes a small server some
// milliseconds.
const conversationTextsAtOnce = 8

func (s *PostgresStore) ReadConversationTexts(ctx context.Context, repo, doc domain.ContentHash, first int, visit func(domain.DocEventIndex)) (int, error) {
	if err := validateHash(repo); err != nil {
		return first, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT l.first_event+e.ordinal, l.byte_offset+e.byte_offset, e.byte_length, e.event_hash, e.role, t.search_lower
 FROM (SELECT first_event, byte_offset, block_hash FROM doc_read_block_locations_v3 WHERE doc_hash=$2 AND first_event>=$3
   AND EXISTS (SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=$2) ORDER BY first_event LIMIT $4) l
 CROSS JOIN LATERAL (SELECT * FROM doc_read_block_events_v3 WHERE block_hash=l.block_hash ORDER BY ordinal OFFSET 0) e
 CROSS JOIN LATERAL (SELECT search_lower FROM doc_search_events_v2 WHERE hash=e.event_hash OFFSET 0) t
 ORDER BY l.first_event, e.ordinal`, string(repo), string(doc), first, conversationTextsAtOnce)
	if err != nil {
		return first, err
	}
	defer rows.Close()
	for rows.Next() {
		var event domain.DocEventIndex
		if err := rows.Scan(&event.Index, &event.Offset, &event.Length, &event.Hash, &event.Role, &event.Text); err != nil {
			return first, err
		}
		if event.Index != first {
			return first, domain.ErrIntegrity
		}
		first++
		visit(event)
	}
	return first, rows.Err()
}

func (s *PostgresStore) SearchPackAges(ctx context.Context, repo domain.ContentHash) (map[int64]time.Time, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT pack, made_at FROM search_packs WHERE repo_id=$1`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ages := map[int64]time.Time{}
	for rows.Next() {
		var pack int64
		var made time.Time
		if err := rows.Scan(&pack, &made); err != nil {
			return nil, err
		}
		ages[pack] = made
	}
	return ages, rows.Err()
}

func (s *PostgresStore) PutSearchPack(ctx context.Context, repo domain.ContentHash, pack domain.ConversationPackParts, replaced []int64) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	if pack.Events > 0 {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO search_packs(repo_id,events,docs,words,starts) VALUES($1,$2,$3,$4,$5) RETURNING pack`,
			string(repo), pack.Events, pack.Docs, nonNilBytes(pack.Words), nonNilBytes(pack.Starts)).Scan(&id); err != nil {
			return err
		}
		if err := putSearchPackGroups(ctx, tx, id, searchPackLists, pack.Lists); err != nil {
			return err
		}
		if err := putSearchPackGroups(ctx, tx, id, searchPackMarks, pack.Marks); err != nil {
			return err
		}
	}
	// The deletion of a repository locks its row first and then deletes its
	// packs, so this does as well, and holds the row only for the end: a
	// deletion that comes after this waits, and deletes the new pack too.
	if err := searchRepositoryLives(ctx, tx, repo); err != nil {
		return err
	}
	if len(replaced) > 0 {
		gone, err := tx.Exec(ctx, `DELETE FROM search_packs WHERE repo_id=$1 AND pack=ANY($2::bigint[])`, string(repo), replaced)
		if err != nil {
			return err
		}
		if gone.RowsAffected() != int64(len(replaced)) {
			return domain.ErrConflict
		}
	}
	return tx.Commit(ctx)
}

func nonNilBytes(raw []byte) []byte {
	if raw == nil {
		return []byte{}
	}
	return raw
}

// searchRepositoryLives answers domain.ErrConflict for a repository that is
// deleted, and keeps one that is not from being deleted until the transaction
// ends.
func searchRepositoryLives(ctx context.Context, tx pgx.Tx, repo domain.ContentHash) error {
	var lives bool
	err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM repositories WHERE id=(SELECT repository_id FROM repos WHERE id=$1) FOR SHARE`, string(repo)).Scan(&lives)
	if errors.Is(err, pgx.ErrNoRows) {
		// A repository without a record of its own is not deleted, only
		// purged, and then the row it refers to is gone.
		err = tx.QueryRow(ctx, `SELECT repository_id IS NULL FROM repos WHERE id=$1`, string(repo)).Scan(&lives)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !lives) {
		return domain.ErrConflict
	}
	return err
}

func putSearchPackGroups(ctx context.Context, tx pgx.Tx, pack int64, kind int16, groups [][]byte) error {
	for from := 0; from < len(groups); {
		size, to := 0, from
		for ; to < len(groups) && (to == from || size+len(groups[to]) <= searchPackBatchBytes); to++ {
			size += len(groups[to])
		}
		if _, err := tx.Exec(ctx, `INSERT INTO search_pack_groups(pack,kind,place,body)
 SELECT $1,$2,$3+place-1,body FROM unnest($4::bytea[]) WITH ORDINALITY AS g(body,place)`, pack, kind, from, groups[from:to]); err != nil {
			return err
		}
		from = to
	}
	return nil
}

func (s *PostgresStore) PutSearchState(ctx context.Context, repo domain.ContentHash, revision domain.RepositoryRevision, again *time.Duration) error {
	var seconds *float64
	if again != nil {
		wait := again.Seconds()
		seconds = &wait
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	if err := searchRepositoryLives(ctx, tx, repo); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO search_repositories(repo_id,graph,pending,evidence,checked_at,again_at) VALUES($1,$2,$3,$4,now(),now()+$5::float8*interval '1 second')
 ON CONFLICT (repo_id) DO UPDATE SET graph=EXCLUDED.graph, pending=EXCLUDED.pending, evidence=EXCLUDED.evidence, checked_at=EXCLUDED.checked_at, again_at=EXCLUDED.again_at`,
		string(repo), revision.Graph, revision.Pending, revision.Evidence, seconds); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) SearchReportsAge(ctx context.Context, repo domain.ContentHash, format []byte) (time.Duration, bool, error) {
	var seconds float64
	err := s.db(ctx).QueryRow(ctx, `SELECT extract(epoch FROM now()-reports_at)::float8 FROM search_repositories
 WHERE repo_id=$1 AND reports_of=(SELECT system_identifier FROM pg_control_system()) AND substring(reports FROM 1 FOR length($2::bytea))=$2`, string(repo), format).Scan(&seconds)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return time.Duration(seconds * float64(time.Second)), err == nil, err
}

func (s *PostgresStore) PutSearchReports(ctx context.Context, repo domain.ContentHash, reports []byte) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE search_repositories SET reports=$2, reports_at=CASE WHEN $2::bytea IS NOT NULL THEN now() END,
  reports_of=CASE WHEN $2::bytea IS NOT NULL THEN (SELECT system_identifier FROM pg_control_system()) END WHERE repo_id=$1`, string(repo), reports)
	return err
}
