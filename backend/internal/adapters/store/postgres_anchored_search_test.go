//go:build postgres

package store

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The blocks of a conversation, their texts, the match and the events found
// say the same of one document, and only a repository that holds the document
// is given its blocks and events.
func TestPGConversationTexts(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	if readable, err := storage.AnchoredSearchReadable(ctx); err != nil || !readable {
		t.Fatal("the owner may not read the search tables", readable, err)
	}
	repo, other := domain.HashContent([]byte(t.Name())), domain.HashContent([]byte(t.Name()+" other"))
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index := range 130 {
		event := domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "Nothing much."}}}
		if index == 2 || index == 129 {
			event.Blocks[0].Text = "Zebra 100%_done\\now " + t.Name()
		}
		doc.CIR.Events = append(doc.CIR.Events, event)
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	for _, id := range []domain.ContentHash{repo, other} {
		if _, err := storage.PutRepo(ctx, domain.Repo{ID: id, GitRemoteURL: "git@example.com:test/" + string(id)[7:19] + ".git"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := storage.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	listed, err := storage.ListConversationBlocks(ctx, repo, []domain.ContentHash{doc.Hash, other})
	blocks := listed[doc.Hash]
	if err != nil || len(listed) != 1 || len(blocks) < 2 || blocks[0].FirstEvent != 0 {
		t.Fatal("the blocks of a document", listed, err)
	}
	if none, err := storage.ListConversationBlocks(ctx, other, []domain.ContentHash{doc.Hash}); err != nil || len(none) != 0 {
		t.Fatal("the blocks of a document another repository holds", none, err)
	}
	hashes := []string{"gone"}
	for _, block := range blocks {
		hashes = append(hashes, block.Hash)
	}
	texts, err := storage.ReadConversationBlocks(ctx, hashes)
	if err != nil || len(texts) != len(blocks) {
		t.Fatal("the texts of the blocks", texts, err)
	}
	query := "100%_done\\now "
	want := map[domain.ConversationMatch]bool{}
	var refs []domain.ConversationEventRef
	for _, block := range blocks {
		for _, index := range []int{2, 129} {
			if ordinal := index - block.FirstEvent; ordinal >= 0 && ordinal < 128 && (ordinal != index || index < 128) {
				want[domain.ConversationMatch{Block: block.Hash, Ordinal: ordinal}] = true
				refs = append(refs, domain.ConversationEventRef{Doc: doc.Hash, Block: block, Ordinal: ordinal})
			}
		}
	}
	err = storage.WithinReadSnapshot(ctx, func(read context.Context) error {
		matches, err := storage.MatchConversationBlocks(read, query)
		if err != nil {
			return err
		}
		got := map[domain.ConversationMatch]bool{}
		for _, match := range matches {
			got[match] = true
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("the match: %v, want %v", got, want)
		}
		if short, err := storage.MatchConversationBlocks(read, "ze"); err != nil || len(short) != 0 {
			t.Fatal("a two-letter query", short, err)
		}
		var timeout string
		if err := storage.db(read).QueryRow(read, `SHOW statement_timeout`).Scan(&timeout); err != nil || timeout == matchingDocTimeout {
			t.Fatal("the timeout of the match outlives it", timeout, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	index, err := domain.BuildDocReadIndex(doc)
	if err != nil {
		t.Fatal(err)
	}
	events, err := storage.ReadConversationEvents(ctx, repo, append(refs, domain.ConversationEventRef{Doc: other, Block: blocks[0], Ordinal: 2}))
	if err != nil || len(events) != 3 || events[2] != nil {
		t.Fatal("the events found", events, err)
	}
	for place, at := range []int{2, 129} {
		if events[place] == nil || !reflect.DeepEqual(*events[place], index.Events[at]) {
			t.Fatalf("event %d: %+v, want %+v", at, events[place], index.Events[at])
		}
	}
	if hidden, err := storage.ReadConversationEvents(ctx, other, refs); err != nil || hidden[0] != nil || hidden[1] != nil {
		t.Fatal("events of a document another repository holds", hidden, err)
	}
}

// Earlier versions of the conversations stay in the table of the blocks,
// hundreds of rows for each of the current ones. The blocks of many documents
// are still looked up by document, never by reading the whole table.
func TestPGConversationBlocksPassOverEarlierVersions(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	repo := domain.HashContent([]byte(t.Name()))
	docs := make([]domain.ContentHash, 1500)
	for index := range docs {
		docs[index] = domain.HashContent(fmt.Appendf(nil, "%s %d", t.Name(), index))
	}
	tx, err := storage.db(ctx).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackPG(tx)
	// Only the size of the table matters here, not what its rows name.
	for _, statement := range []string{`SET LOCAL session_replication_role = replica`,
		`INSERT INTO doc_read_block_locations_v3(doc_hash,first_event,byte_offset,block_hash)
 SELECT 'sha256:'||encode(sha256(('earlier '||d)::bytea),'hex'), e*128, e, 'sha256:'||encode(sha256(('block '||e)::bytea),'hex') FROM generate_series(1,400) d, generate_series(0,179) e`,
		`ANALYZE doc_read_block_locations_v3`} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := tx.Query(ctx, `EXPLAIN `+conversationBlocksQuery, string(repo), docs)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if text := strings.Join(plan, "\n"); rows.Err() != nil || strings.Contains(text, "Seq Scan on doc_read_block_locations_v3") || !strings.Contains(text, "doc_read_block_locations_v3_pkey") {
		t.Fatalf("the plan reads the whole table: %v\n%s", rows.Err(), text)
	}
}
