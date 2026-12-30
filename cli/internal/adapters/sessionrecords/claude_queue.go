package sessionrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A message sent while the agent works waits in a queue, and Claude Code writes
// when: as an attachment line with that time, read with the record that
// follows, or, where the message only begins the next turn, as lines that say
// it was put in the queue and taken out again. Its own record then has the time
// it was taken out. What a person shows teammates begins at a moment, so the
// time a message was written counts (domain.AnchoredSaidMark).

// claudeQueueLine is what a line says of the queue: that a message was put in,
// taken out to be delivered or given back ("enqueue", "remove"), taken out to
// begin a turn ("dequeue"), or delivered with the next record ("attached").
type claudeQueueLine struct {
	operation string
	atMs      int64
	text      string
}

// claudeWaiting is a message in the queue: when it was put in, and what its
// text hashes to, or nothing when the line gave no text.
type claudeWaiting struct {
	AtMs int64
	Text string
}

// claudeQueue is the queue after a line.
type claudeQueue struct {
	Waiting []claudeWaiting
	// Due counts the messages taken out to begin a turn whose record did not
	// come yet.
	Due int
	// Carry is the earliest time of what is read with the next record, and
	// Notices the reports that are.
	Carry   int64
	Notices []claudeNotice
}

// claudeTextKey is what a message's text hashes to. Only that is kept.
func claudeTextKey(text string) string {
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// claudeQueuedAt reads the time a message was queued. One that cannot be read
// may be any, so it is the first there is.
func claudeQueuedAt(texts ...string) int64 {
	at := int64(math.MaxInt64)
	for _, text := range texts {
		if text == "" {
			continue
		}
		read, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return 1
		}
		at = min(at, max(1, read.UnixMilli()))
	}
	if at == math.MaxInt64 {
		return 1
	}
	return at
}

// readClaudeQueueLine reads a line that is no conversation record; queued says
// it is an attachment that holds a queued message, whose reports it gives too.
func readClaudeQueueLine(line []byte, entry claudeEntry, queued bool) (claudeQueueLine, []claudeNotice) {
	if queued {
		var record struct {
			Attachment struct {
				Timestamp claudeLenientString `json:"timestamp"`
				Prompt    json.RawMessage     `json:"prompt"`
				Origin    claudeSender        `json:"origin"`
			} `json:"attachment"`
		}
		_ = json.Unmarshal(line, &record)
		_, _, notices := claudePersonText(claudeMessage{Content: record.Attachment.Prompt, read: true})
		if agent := string(record.Attachment.Origin); agent != "" {
			notices = append(notices, claudeNotice{Task: agent})
		}
		return claudeQueueLine{operation: "attached", atMs: claudeQueuedAt(entry.Timestamp, string(record.Attachment.Timestamp))}, notices
	}
	var record struct {
		Operation claudeLenientString `json:"operation"`
		Content   claudeLenientString `json:"content"`
	}
	if entry.Type != claudeQueueType || json.Unmarshal(line, &record) != nil {
		return claudeQueueLine{}, nil
	}
	return claudeQueueLine{operation: string(record.Operation), atMs: claudeQueuedAt(entry.Timestamp), text: claudeTextKey(string(record.Content))}, nil
}

// claudeQueueType is the type of the lines that say what the queue does.
const claudeQueueType = "queue-operation"

// claudePersonText reads whether a user record holds something other than what
// a tool returned, what its text hashes to, and the reports in it.
func claudePersonText(message claudeMessage) (person bool, text string, notices []claudeNotice) {
	if !message.read {
		return false, "", nil
	}
	var whole string
	if json.Unmarshal(message.Content, &whole) == nil {
		return true, claudeTextKey(whole), claudeNoticesIn(whole)
	}
	var blocks []struct {
		Type claudeLenientString `json:"type"`
		Text claudeLenientString `json:"text"`
	}
	if json.Unmarshal(message.Content, &blocks) != nil {
		return false, "", nil
	}
	var texts []string
	for _, block := range blocks {
		switch block.Type {
		case "tool_result":
			return false, "", nil
		case "text":
			texts = append(texts, string(block.Text))
		}
	}
	whole = strings.Join(texts, "\n")
	return true, claudeTextKey(whole), claudeNoticesIn(whole)
}

// clone is the queue for a read that goes on from it.
func (q claudeQueue) clone() claudeQueue {
	q.Waiting, q.Notices = slices.Clone(q.Waiting), slices.Clone(q.Notices)
	return q
}

// take follows one line of the queue.
func (q *claudeQueue) take(line claudeQueueLine) {
	switch line.operation {
	case "enqueue":
		q.Waiting = append(q.Waiting, claudeWaiting{AtMs: line.atMs, Text: line.text})
	case "attached":
		q.carry(line.atMs)
	case "remove":
		// It was delivered, or given back to be written again. The record that
		// follows may hold it either way.
		if at, found := q.leave(line.text); found {
			q.carry(at)
		} else {
			q.carry(q.earliest())
		}
	case "dequeue":
		q.Due++
	}
}

// person is when the message of a person's record was written, or zero when it
// did not wait. One that is told by its text has its own time. Of any other
// one that was taken out nothing says which it was, so it has the earliest
// time of those that wait.
func (q *claudeQueue) person(text string) int64 {
	if at, found := q.leave(text); found {
		q.Due = max(0, q.Due-1)
		return at
	}
	if q.Due == 0 {
		return 0
	}
	q.Due--
	at := q.earliest()
	for index := len(q.Waiting) - 1; index >= 0; index-- {
		if q.Waiting[index].Text == "" {
			q.Waiting = slices.Delete(q.Waiting, index, index+1)
			break
		}
	}
	return at
}

// leave takes the first message with that text out of the queue.
func (q *claudeQueue) leave(text string) (int64, bool) {
	index := slices.IndexFunc(q.Waiting, func(waiting claudeWaiting) bool { return text != "" && waiting.Text == text })
	if index < 0 {
		return 0, false
	}
	at := q.Waiting[index].AtMs
	q.Waiting = slices.Delete(q.Waiting, index, index+1)
	return at, true
}

func (q *claudeQueue) earliest() int64 {
	at := int64(0)
	for _, waiting := range q.Waiting {
		if at == 0 || waiting.AtMs < at {
			at = waiting.AtMs
		}
	}
	return at
}

func (q *claudeQueue) carry(atMs int64) {
	if atMs > 0 && (q.Carry == 0 || atMs < q.Carry) {
		q.Carry = atMs
	}
}

// saidAt gives the record when what is read with it was said, where that was
// before the record was written.
func (f *claudeFold) saidAt(item *domain.RecordedItem, line claudeParsedLine) {
	if line.entry.Copied != "" || line.entry.Forked {
		item.SetSaidElsewhere()
	}
	if line.person {
		item.SetSaid(f.queue.person(line.text))
	}
	item.SetSaid(f.queue.Carry)
	item.SetSaid(int64(line.entry.SentAtMs))
	for _, notice := range append(f.queue.Notices, line.notices...) {
		f.report(item, notice)
	}
	if agent := string(line.entry.Origin); agent != "" {
		f.report(item, claudeNotice{Task: agent})
	}
	f.queue.Carry, f.queue.Notices = 0, nil
}
