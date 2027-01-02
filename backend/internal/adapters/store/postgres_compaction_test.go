//go:build postgres

package store

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The database finds the memories of the tool in many conversations at once,
// each where the same rule finds it in the conversation itself.
func TestPGDocCompactions(t *testing.T) {
	storage, ctx := chunkReusePG(t)
	repo, other := domain.HashContent([]byte(t.Name()+time.Now().String())), domain.HashContent([]byte(t.Name()+" other"+time.Now().String()))
	for _, id := range []domain.ContentHash{repo, other} {
		if _, err := storage.PutRepo(ctx, domain.Repo{ID: id, GitRemoteURL: "git@example.com:test/" + string(id)[7:19] + ".git"}); err != nil {
			t.Fatal(err)
		}
	}
	const opener = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion."
	const codex = "Another language model started to solve this problem and produced a summary of its thinking process. Use this to build on the work that has already been done."
	put := func(events int, role func(int) domain.Role, memories map[int]string) domain.SessionDoc {
		t.Helper()
		doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
		doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
		for index := range events {
			text := fmt.Sprintf("Message %d of %s.", index, repo)
			if memory, written := memories[index]; written {
				text = memory
			}
			doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: role(index), Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
		}
		raw, err := domain.CanonicalBytes(doc.CIR)
		if err != nil {
			t.Fatal(err)
		}
		doc.Hash = domain.HashContent(raw)
		if _, err := storage.PutDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	turns := func(index int) domain.Role {
		if index%2 == 1 {
			return domain.RoleAssistant
		}
		return domain.RoleUser
	}
	long := strings.Repeat("The parser reads a line. ", 3000)
	docs := []domain.SessionDoc{
		// In the first block, at a block's border and in the last one; what
		// the agent says and what quotes one are none.
		put(400, turns, map[int]string{2: opener + " " + long, 3: opener, 128: " \n\t" + opener + "\n1. Concepts", 130: "It began so: " + opener, 398: opener}),
		put(5, turns, nil),
		put(3, func(int) domain.Role { return domain.RoleUser }, map[int]string{1: opener}),
		put(200, turns, map[int]string{1: codex, 4: codex + " " + long, 150: codex}),
	}
	var asked []domain.ContentHash
	want := map[domain.ContentHash]domain.DocCompactions{}
	for _, doc := range docs {
		index, err := domain.BuildDocReadIndex(doc)
		if err != nil {
			t.Fatal(err)
		}
		asked, want[doc.Hash] = append(asked, doc.Hash, doc.Hash), domain.FindCompactions(index.Events, index.Events)
	}
	if first := want[docs[0].Hash]; !reflect.DeepEqual(first, domain.DocCompactions{Summaries: []int{2, 128, 398}, Spoke: 1}) {
		t.Fatalf("the rule itself: %+v", first)
	}
	if last := want[docs[2].Hash]; !reflect.DeepEqual(last, domain.DocCompactions{Summaries: []int{1}, Spoke: -1}) {
		t.Fatalf("the rule where no agent spoke: %+v", last)
	}
	if codex := want[docs[3].Hash]; !reflect.DeepEqual(codex, domain.DocCompactions{Summaries: []int{4, 150}, Spoke: 1}) {
		t.Fatalf("the rule for what Codex writes: %+v", codex)
	}
	found, err := storage.ReadDocCompactions(ctx, repo, append(asked, other))
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Fatalf("found %+v %v, want %+v", found, err, want)
	}
	if hidden, err := storage.ReadDocCompactions(ctx, other, asked); err != nil || len(hidden) != 0 {
		t.Fatalf("documents another repository holds: %+v %v", hidden, err)
	}
	if none, err := storage.ReadDocCompactions(ctx, repo, nil); err != nil || len(none) != 0 {
		t.Fatalf("no document: %+v %v", none, err)
	}

	if os.Getenv("CXT_TIME_COMPACTIONS") == "" {
		return
	}
	large := []domain.ContentHash{}
	for range 8 {
		large = append(large, put(12000, turns, map[int]string{4000: opener + fmt.Sprint(len(large)) + long, 9000: opener + long}).Hash)
	}
	for range 3 {
		began := time.Now()
		if _, err := storage.ReadDocCompactions(ctx, repo, large[:1]); err != nil {
			t.Fatal(err)
		}
		one := time.Since(began)
		began = time.Now()
		if _, err := storage.ReadDocCompactions(ctx, repo, large); err != nil {
			t.Fatal(err)
		}
		t.Logf("one conversation of 12000 events: %v, eight: %v", one, time.Since(began))
	}
}
