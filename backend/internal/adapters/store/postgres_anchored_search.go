//go:build postgres

package store

import (
	"context"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AnchoredSearchStore = (*PostgresStore)(nil)

func (s *PostgresStore) AnchoredSearchReadable(ctx context.Context) (bool, error) {
	var readable bool
	err := s.db(ctx).QueryRow(ctx, `SELECT bool_and(has_table_privilege(current_user, name, 'SELECT')) FROM unnest($1::text[]) AS name`, []string{
		"public.anchored_sessions", "public.anchored_session_publications", "public.repository_revisions", "public.repo_blobs",
		"public.doc_read_block_locations_v3", "public.doc_read_block_events_v3", "public.doc_search_events_v2",
	}).Scan(&readable)
	return readable, err
}

// ListAnchoredSessionMarks reads no report. A row's mark is the transaction
// that wrote its current version and where that version is: every change of
// the row, whatever its columns, writes another version of it.
func (s *PostgresStore) ListAnchoredSessionMarks(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionMark, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT s.provider, s.session_id, s.xmin::text || s.ctid::text, COALESCE(p.xmin::text || p.ctid::text, '')
 FROM anchored_sessions s LEFT JOIN anchored_session_publications p ON p.repo_id=s.repo_id AND p.provider=s.provider AND p.session_id=s.session_id
 WHERE s.repo_id=$1`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	marks := []domain.AnchoredSessionMark{}
	for rows.Next() {
		var mark domain.AnchoredSessionMark
		if err := rows.Scan(&mark.Provider, &mark.SessionID, &mark.Report, &mark.Open); err != nil {
			return nil, err
		}
		marks = append(marks, mark)
	}
	return marks, rows.Err()
}

func (s *PostgresStore) ReadMarkedAnchoredSessions(ctx context.Context, repo domain.ContentHash, marks []domain.AnchoredSessionMark) ([]domain.AnchoredSession, []domain.AnchoredPublication, error) {
	if err := validateHash(repo); err != nil {
		return nil, nil, err
	}
	if len(marks) == 0 {
		return []domain.AnchoredSession{}, []domain.AnchoredPublication{}, nil
	}
	providers, ids := make([]string, len(marks)), make([]string, len(marks))
	for index, mark := range marks {
		providers[index], ids[index] = string(mark.Provider), mark.SessionID
	}
	sessions, err := s.repositoryAnchoredSessions(ctx, repo, `SELECT `+anchoredSessionColumns+`
 FROM anchored_sessions WHERE repo_id=$1 AND (provider, session_id) IN (SELECT * FROM unnest($2::text[], $3::text[]))
 ORDER BY provider, session_id`, repo, providers, ids)
	if err != nil {
		return nil, nil, err
	}
	publications, err := s.anchoredPublications(ctx, `SELECT provider, session_id, body FROM anchored_session_publications
 WHERE repo_id=$1 AND (provider, session_id) IN (SELECT * FROM unnest($2::text[], $3::text[]))
 ORDER BY provider, session_id`, repo, providers, ids)
	if err != nil {
		return nil, nil, err
	}
	return sessions, publications, nil
}

// conversationBlocksQuery looks the documents up one by one. The table also
// holds the blocks of every earlier version of each conversation, hundreds of
// times what the current ones have, and for a repository of many sessions the
// planner would otherwise read all of it.
const conversationBlocksQuery = `SELECT l.doc_hash, l.first_event, l.block_hash FROM unnest($2::text[]) AS d(hash)
 CROSS JOIN LATERAL (SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=d.hash OFFSET 0) held
 CROSS JOIN LATERAL (SELECT doc_hash, first_event, block_hash FROM doc_read_block_locations_v3 WHERE doc_hash=d.hash ORDER BY first_event OFFSET 0) l`

func (s *PostgresStore) ListConversationBlocks(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) (map[domain.ContentHash][]domain.ConversationBlock, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	blocks := make(map[domain.ContentHash][]domain.ConversationBlock, len(docs))
	if len(docs) == 0 {
		return blocks, nil
	}
	return blocks, readConversationBlockRows(ctx, s.db(ctx), blocks, conversationBlocksQuery, string(repo), docs)
}

func readConversationBlockRows(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, blocks map[domain.ContentHash][]domain.ConversationBlock, query string, arguments ...any) error {
	rows, err := db.Query(ctx, query, arguments...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var doc domain.ContentHash
		var block domain.ConversationBlock
		if err := rows.Scan(&doc, &block.FirstEvent, &block.Hash); err != nil {
			return err
		}
		blocks[doc] = append(blocks[doc], block)
	}
	return rows.Err()
}

// conversationOwnersTimeout is how long a search waits for the documents of the
// blocks that match.
const conversationOwnersTimeout = "1500ms"

// conversationOwnersQuery goes from the blocks to the documents. A block also
// belongs to every earlier version of its conversation: those are passed over
// in the index, and only the rows of the documents asked for are read. There
// may still be too many of them to wait for (conversationOwnersTimeout).
const conversationOwnersQuery = `SELECT o.doc_hash, l.first_event, b.hash FROM unnest($2::text[]) AS b(hash)
 CROSS JOIN LATERAL (SELECT DISTINCT doc_hash FROM doc_read_block_locations_v3 WHERE block_hash=b.hash OFFSET 0) o
 JOIN unnest($1::text[]) AS d(hash) ON d.hash=o.doc_hash
 CROSS JOIN LATERAL (SELECT first_event FROM doc_read_block_locations_v3 WHERE block_hash=b.hash AND doc_hash=o.doc_hash OFFSET 0) l
 ORDER BY o.doc_hash, l.first_event`

func (s *PostgresStore) FindConversationBlocks(ctx context.Context, docs []domain.ContentHash, hashes []string) (map[domain.ContentHash][]domain.ConversationBlock, error) {
	blocks := map[domain.ContentHash][]domain.ConversationBlock{}
	if len(docs) == 0 || len(hashes) == 0 {
		return blocks, nil
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return nil, err
	}
	// Read only: the savepoint, and the timeout set in it, end with it.
	defer rollbackPG(tx)
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+conversationOwnersTimeout+`'`); err != nil {
		return nil, err
	}
	return blocks, searchTimeout(readConversationBlockRows(ctx, tx, blocks, conversationOwnersQuery, docs, hashes))
}

func (s *PostgresStore) ReadConversationBlocks(ctx context.Context, blocks []string) ([]domain.ConversationBlockText, error) {
	if len(blocks) == 0 {
		return []domain.ConversationBlockText{}, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT e.block_hash, e.ordinal, t.search_lower FROM doc_read_block_events_v3 e
 JOIN doc_search_events_v2 t ON t.hash=e.event_hash WHERE e.block_hash = ANY($1::text[]) ORDER BY e.block_hash, e.ordinal`, blocks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	texts := []domain.ConversationBlockText{}
	for rows.Next() {
		var block string
		var event domain.ConversationBlockEvent
		if err := rows.Scan(&block, &event.Ordinal, &event.Text); err != nil {
			return nil, err
		}
		// A block has an event at least, so one without any text is told
		// from one that is not stored.
		if len(texts) == 0 || texts[len(texts)-1].Hash != block {
			texts = append(texts, domain.ConversationBlockText{Hash: block})
		}
		if event.Text != "" {
			last := &texts[len(texts)-1]
			last.Events = append(last.Events, event)
		}
	}
	return texts, rows.Err()
}

func (s *PostgresStore) MatchConversationBlocks(ctx context.Context, query string) ([]domain.ConversationMatch, error) {
	matches := []domain.ConversationMatch{}
	if utf8.RuneCountInString(query) < domain.AnchoredSearchTextMin {
		return matches, nil
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return nil, err
	}
	// Read only: the savepoint, and the timeout set in it, end with it.
	defer rollbackPG(tx)
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+matchingDocTimeout+`'`); err != nil {
		return nil, err
	}
	// The texts are matched first and their blocks looked up one by one: the
	// planner has no measure of how few a query matches, and would otherwise
	// read every block of every document.
	rows, err := tx.Query(ctx, `WITH matching AS MATERIALIZED (SELECT hash FROM doc_search_events_v2 WHERE search_lower LIKE $1 ESCAPE '\')
 SELECT e.block_hash, e.ordinal FROM matching m
 CROSS JOIN LATERAL (SELECT block_hash, ordinal FROM doc_read_block_events_v3 WHERE event_hash=m.hash OFFSET 0) e`, likePattern(query))
	if err != nil {
		return nil, searchTimeout(err)
	}
	defer rows.Close()
	for rows.Next() {
		var match domain.ConversationMatch
		if err := rows.Scan(&match.Block, &match.Ordinal); err != nil {
			return nil, searchTimeout(err)
		}
		matches = append(matches, match)
	}
	return matches, searchTimeout(rows.Err())
}

func (s *PostgresStore) ReadConversationEvents(ctx context.Context, repo domain.ContentHash, events []domain.ConversationEventRef) ([]*domain.DocEventIndex, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	found := make([]*domain.DocEventIndex, len(events))
	if len(events) == 0 {
		return found, nil
	}
	docs, firsts, blocks, ordinals := make([]string, len(events)), make([]int, len(events)), make([]string, len(events)), make([]int, len(events))
	for index, event := range events {
		docs[index], firsts[index], blocks[index], ordinals[index] = string(event.Doc), event.Block.FirstEvent, event.Block.Hash, event.Ordinal
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT n.place, l.first_event+e.ordinal, l.byte_offset+e.byte_offset, e.byte_length, e.event_hash, e.seq, e.role, t.search_text
 FROM unnest($2::text[],$3::int[],$4::text[],$5::int[]) WITH ORDINALITY AS n(doc,first_event,block,ordinal,place)
 JOIN repo_blobs rb ON rb.repo_id=$1 AND rb.kind='doc' AND rb.hash=n.doc
 JOIN doc_read_block_locations_v3 l ON l.doc_hash=n.doc AND l.first_event=n.first_event AND l.block_hash=n.block
 JOIN doc_read_block_events_v3 e ON e.block_hash=n.block AND e.ordinal=n.ordinal
 JOIN doc_search_events_v2 t ON t.hash=e.event_hash`, string(repo), docs, firsts, blocks, ordinals)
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
