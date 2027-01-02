//go:build postgres

package store

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.CompactionStore = (*PostgresStore)(nil)

// ReadDocCompactions goes through the messages of each document by its
// blocks. Of a text only the beginning is read, so a long one is not put
// together for it.
func (s *PostgresStore) ReadDocCompactions(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) (map[domain.ContentHash]domain.DocCompactions, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	found := make(map[domain.ContentHash]domain.DocCompactions, len(docs))
	if len(docs) == 0 {
		return found, nil
	}
	names := make([]string, len(docs))
	for index, doc := range docs {
		names[index] = string(doc)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT n.doc, COALESCE(spoke.event, -1), COALESCE(written.events, '{}')
 FROM (SELECT DISTINCT doc FROM unnest($2::text[]) AS n(doc)) n
 CROSS JOIN LATERAL (SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=n.doc OFFSET 0) held
 CROSS JOIN LATERAL (SELECT 1 FROM doc_read_block_locations_v3 WHERE doc_hash=n.doc LIMIT 1) indexed
 LEFT JOIN LATERAL (SELECT l.first_event+e.ordinal AS event FROM doc_read_block_locations_v3 l JOIN doc_read_block_events_v3 e ON e.block_hash=l.block_hash
   WHERE l.doc_hash=n.doc AND e.role='assistant' ORDER BY l.first_event, e.ordinal LIMIT 1) spoke ON true
 LEFT JOIN LATERAL (SELECT array_agg(l.first_event+e.ordinal ORDER BY l.first_event, e.ordinal) AS events
   FROM doc_read_block_locations_v3 l JOIN doc_read_block_events_v3 e ON e.block_hash=l.block_hash AND e.role='user'
   CROSS JOIN LATERAL (SELECT ltrim(left(search_lower, 400), E' \t\r\n') AS begins FROM doc_search_events_v2 WHERE hash=e.event_hash OFFSET 0) t
   WHERE l.doc_hash=n.doc AND EXISTS (SELECT 1 FROM unnest($3::text[]) AS o(opener) WHERE starts_with(t.begins, o.opener))) written ON true`,
		string(repo), names, domain.CompactionSummaryOpeners())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var doc domain.ContentHash
		var spoke int
		var events []int32
		if err := rows.Scan(&doc, &spoke, &events); err != nil {
			return nil, err
		}
		compactions := domain.DocCompactions{Spoke: spoke}
		for _, event := range events {
			compactions.Summaries = append(compactions.Summaries, int(event))
		}
		found[doc] = compactions
	}
	return found, rows.Err()
}
