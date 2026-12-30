package sessionrecords

import (
	"bufio"
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Codex keeps the name a thread was given in its thread list, and when it was
// given in session_index.jsonl. Older versions keep no names, so the column is
// no part of codexLayout: without it the threads have none. The title and the
// preview Codex keeps beside the name are the first message word for word, and
// are not read. A name can be made of a message as well (codex_name_words.go).
const codexNamesQuery = "SELECT id, name FROM threads WHERE name IS NOT NULL ORDER BY id"

// codexSaidQuery reads the text of the messages a person wrote in the threads
// named, which is compared with their names here and goes no further.
const codexSaidQuery = `SELECT thread_id, (SELECT json_group_array(json_extract(item_json,fullkey||'.text')) FROM json_each(item_json,'$.content') WHERE json_extract(item_json,fullkey||'.type')='text') AS said
 FROM thread_items WHERE item_type='userMessage' AND thread_id IN (`

// codexNamesIndex is the file that says when each name was given.
const codexNamesIndex = "session_index.jsonl"

// codexName is a thread's name; AtMs is when it was given, or zero.
type codexName struct {
	Text string
	AtMs int64
}

// codexCompared is what came of comparing the name a thread had with what was
// said in it. Once is enough: Codex writes a message before it asks for a name.
type codexCompared struct {
	Name string
	// Words is whether the name is made of the words of a message.
	Words bool
}

// codexNamesLayout changes whenever the names are read otherwise.
const codexNamesLayout = 2

// codexNamesCache is the names the files of Before gave, and what came of
// comparing them, by thread. It is kept beside the Codex cache, which is much
// slower to make again.
type codexNamesCache struct {
	Layout   int
	Before   []sourceStamp
	Names    map[string]codexName
	Compared map[string]codexCompared
}

// addNames gives the threads of the batch their names. A read that fails takes
// the names of the last one that did not, and is no error.
func (r *CodexRecords) addNames(ctx context.Context, batch *domain.SessionRecordBatch) {
	state := latestVersionedFile(r.home, "state_", ".sqlite")
	if state == "" || len(batch.Sessions) == 0 {
		return
	}
	names := r.names(ctx, state, batch.Sessions)
	for index := range batch.Sessions {
		session := &batch.Sessions[index]
		if name, named := names[session.ID]; named {
			// Nothing says whether a person or the app gave the name.
			session.SetTitle(domain.RecordedTitle{Text: name.Text, By: domain.SessionTitleByTool, Item: codexNamedAfter(session.Items, name.AtMs)})
		}
	}
}

// codexNamedAfter is the last item written before a name was given. There is
// none for a name from before all of them: Codex gives a fork the name of the
// thread it is made of, and copies none of its items. A name of which nothing
// says when it was given can be such a one, and has none either.
func codexNamedAfter(items []domain.RecordedItem, atMs int64) string {
	for index := len(items) - 1; index >= 0; index-- {
		if at := items[index].AtMs; at > 0 && at <= atMs {
			return items[index].ID
		}
	}
	return ""
}

// names are the names of the sessions' threads that can be their titles.
func (r *CodexRecords) names(ctx context.Context, state string, sessions []domain.RecordedSession) map[string]codexName {
	entry, kept := "", codexNamesCache{}
	if r.cache != "" {
		entry = cacheFile(r.cache, "codexnames", r.home)
		if !loadCache(entry, &kept) || kept.Layout != codexNamesLayout {
			kept = codexNamesCache{}
		}
	}
	read := r.readNames(ctx, state, &kept)
	compared := r.compareNames(ctx, sessions, &kept)
	if entry != "" && (read || compared) {
		kept.Layout = codexNamesLayout
		storeCache(entry, kept)
	}
	// A fork has the name of its parent and none of its messages, so words of
	// one thread are no name for another.
	words := map[string]bool{}
	for _, compared := range kept.Compared {
		if compared.Words {
			words[compared.Name] = true
		}
	}
	names := map[string]codexName{}
	for id, name := range kept.Names {
		if kept.Compared[id].Name == name.Text && !words[name.Text] {
			names[id] = name
		}
	}
	return names
}

// readNames reads the thread list and the index into kept when they changed,
// and reports whether it did.
func (r *CodexRecords) readNames(ctx context.Context, state string, kept *codexNamesCache) bool {
	index := filepath.Join(r.home, codexNamesIndex)
	before := databaseStamps(state)
	given, _ := stampOf(index)
	before = append(before, given)
	if sameStamps(kept.Before, before) {
		return false
	}
	names := map[string]codexName{}
	err := r.rows(ctx, state, codexNamesQuery, func(raw json.RawMessage) error {
		var thread struct {
			ID   string  `json:"id"`
			Name *string `json:"name"`
		}
		if json.Unmarshal(raw, &thread) == nil && thread.Name != nil && *thread.Name != "" && len(*thread.Name) <= titleBytesLimit && !codexNameIsCut(*thread.Name) {
			names[thread.ID] = codexName{Text: *thread.Name}
		}
		return nil
	})
	if err != nil && !strings.Contains(err.Error(), "no such column") {
		return false
	}
	if len(names) > 0 {
		codexNamedAt(index, names)
	}
	compared := map[string]codexCompared{}
	for id, name := range names {
		if done, was := kept.Compared[id]; was && done.Name == name.Text {
			compared[id] = done
		}
	}
	kept.Before, kept.Names, kept.Compared = before, names, compared
	return true
}

// compareNames compares the names of the sessions' threads, and of every other
// thread with such a name, with what was said in the thread, where that was not
// done yet, and reports whether it did. A name that could not be compared is
// none until it can be: where the messages cannot be read, and in a thread in
// which nobody has written anything.
func (r *CodexRecords) compareNames(ctx context.Context, sessions []domain.RecordedSession, kept *codexNamesCache) bool {
	history := latestVersionedFile(r.home, "thread_history_", ".sqlite")
	wanted := map[string]bool{}
	for _, session := range sessions {
		if name, named := kept.Names[session.ID]; named {
			wanted[name.Text] = true
		}
	}
	var ids []string
	for id, name := range kept.Names {
		if _, done := kept.Compared[id]; !done && wanted[name.Text] && codexThreadID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if kept.Compared == nil {
		kept.Compared = map[string]codexCompared{}
	}
	compared := false
	for first := 0; history != "" && first < len(ids); first += codexItemBatch {
		batch := ids[first:min(first+codexItemBatch, len(ids))]
		said := map[string][]string{}
		err := r.rows(ctx, history, codexSaidQuery+"'"+strings.Join(batch, "','")+"')", func(raw json.RawMessage) error {
			var message struct {
				ID   string  `json:"thread_id"`
				Said *string `json:"said"`
			}
			if err := json.Unmarshal(raw, &message); err != nil {
				return err
			}
			var parts []string
			if message.Said != nil && json.Unmarshal([]byte(*message.Said), &parts) == nil {
				if text := codexSaid(parts); text != "" {
					said[message.ID] = append(said[message.ID], text)
				}
			}
			return nil
		})
		if err != nil {
			return compared
		}
		for _, id := range batch {
			if len(said[id]) > 0 {
				name := kept.Names[id].Text
				kept.Compared[id], compared = codexCompared{Name: name, Words: codexNameIsWords(name, said[id])}, true
			}
		}
	}
	return compared
}

// codexNamedAt reads when each of names was given. The index is written on:
// each line gives a thread a name, and a line that repeats it says nothing new.
func codexNamedAt(path string, names map[string]codexName) {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return
	}
	defer file.Close()
	last := map[string]codexName{}
	reader := bufio.NewReaderSize(file, 1<<16)
	for err == nil {
		var line []byte
		line, err = reader.ReadBytes('\n')
		var named struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
			At   string `json:"updated_at"`
		}
		if json.Unmarshal(line, &named) != nil || last[named.ID].Text == named.Name {
			continue
		}
		at := int64(0)
		if given, err := time.Parse(time.RFC3339Nano, named.At); err == nil {
			at = given.UnixMilli()
		}
		last[named.ID] = codexName{Text: named.Name, AtMs: at}
	}
	for id, name := range names {
		if last[id].Text == name.Text {
			names[id] = last[id]
		}
	}
}
