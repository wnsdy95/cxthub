package sessionrecords

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// When Codex compacts a conversation it goes on from a summary of it. Where
// Codex asks the model for that summary itself, as with a provider other than
// OpenAI, the text is in the thread's session file, in the record "compacted"
// before the item that says the conversation was compacted. Where OpenAI's
// service compacts, what comes back is encrypted and there is nothing to read.

// codexCompactedText is a summary Codex wrote, and the place of its record in
// the session file, as the thread history counts places.
type codexCompactedText struct {
	ordinal int64
	text    string
}

// giveCompactionSummaries gives each compaction among the items named by ids
// the summary Codex wrote at it, where there is one to read. An item without
// says only that the conversation was compacted, as it does when the session
// file cannot be read.
func (c *CodexContent) giveCompactionSummaries(threadID string, items map[string]codec.CodexItem, ids []string) {
	var wanted []string
	for _, id := range ids {
		if item, held := items[id]; held && codexCompaction(item) {
			wanted = append(wanted, id)
		}
	}
	if len(wanted) == 0 {
		return
	}
	texts := codexCompactedTexts(codexRolloutPaths(c.home)[threadID])
	if len(texts) == 0 {
		return
	}
	var compactions []int64
	for _, item := range items {
		if codexCompaction(item) {
			compactions = append(compactions, item.Ordinal)
		}
	}
	sort.Slice(compactions, func(i, j int) bool { return compactions[i] < compactions[j] })
	for _, id := range wanted {
		item := items[id]
		// The summary of a compaction is the last one written before it and
		// after the compaction before.
		before := int64(-1)
		if at := sort.Search(len(compactions), func(i int) bool { return compactions[i] >= item.Ordinal }); at > 0 {
			before = compactions[at-1]
		}
		at := sort.Search(len(texts), func(i int) bool { return texts[i].ordinal >= item.Ordinal }) - 1
		if at < 0 || texts[at].ordinal <= before || texts[at].text == "" {
			continue
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(item.JSON, &fields) != nil {
			continue
		}
		fields[codec.CodexCompactionSummary], _ = json.Marshal(texts[at].text)
		if raw, err := json.Marshal(fields); err == nil {
			item.JSON = raw
			items[id] = item
		}
	}
}

// codexCompaction reports whether an item says that the conversation was
// compacted, and where that stands in the session file.
func codexCompaction(item codec.CodexItem) bool {
	if item.Ordinal <= 0 || !bytes.Contains(item.JSON, []byte("contextCompaction")) {
		return false
	}
	var kind struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(item.JSON, &kind) == nil && kind.Type == "contextCompaction"
}

// codexCompactedTexts lists the compactions of a session file in order, each
// with the summary Codex wrote or, where it is not to be read, no text.
func codexCompactedTexts(path string) []codexCompactedText {
	if path == "" {
		return nil
	}
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	// The kind of a record stands at the beginning of its line. The lines of
	// other kinds, which are nearly all of the file, are passed over.
	const head = 256
	var texts []codexCompactedText
	reader := bufio.NewReaderSize(file, 256<<10)
	for number := int64(0); ; number++ {
		line, err := reader.ReadSlice('\n')
		if !bytes.Contains(line[:min(len(line), head)], []byte(`"compacted"`)) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = reader.ReadSlice('\n')
			}
			if err != nil {
				return texts
			}
			continue
		}
		whole := append([]byte(nil), line...)
		for errors.Is(err, bufio.ErrBufferFull) {
			line, err = reader.ReadSlice('\n')
			whole = append(whole, line...)
		}
		if err != nil {
			return texts // the last line is still being written
		}
		var record struct {
			Ordinal *int64 `json:"ordinal"`
			Type    string `json:"type"`
			Payload struct {
				Message string `json:"message"`
			} `json:"payload"`
		}
		if json.Unmarshal(whole, &record) != nil || record.Type != "compacted" {
			continue
		}
		found := codexCompactedText{ordinal: number}
		if record.Ordinal != nil {
			found.ordinal = *record.Ordinal
		}
		if text := strings.TrimSpace(record.Payload.Message); strings.HasPrefix(text, domain.CodexSummaryPrefix) {
			found.text = text
		}
		texts = append(texts, found)
	}
}
