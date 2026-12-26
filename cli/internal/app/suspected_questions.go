package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SuspectedAskedAtOnce is how many questions are given at a time.
const SuspectedAskedAtOnce = 5

// SuspectedRules are what the questions need of the masking step.
type SuspectedRules struct {
	// Load reads the state; ok is false when there is none.
	Load   func(root string) (state domain.SuspectedState, ok bool, err error)
	Update func(root string, change func(*domain.SuspectedState) error) error
	// Listed are the values of .cxtsecrets.
	Listed func(root string) ([]string, error)
	// Prepare scrubs a conversation up to the step.
	Prepare func(root string, doc domain.CIRDocument) domain.CIRDocument
	// Find returns the value of a string from the prepared events of the
	// record at place.
	Find func(state domain.SuspectedState, events []domain.Event, held domain.SuspectedString, place domain.SuspectedPlace) (string, bool)
	// Texts calls do with every text of events.
	Texts func(events []domain.Event, do func(text string))
	// Mask masks values, and whatever else looks like a secret, in a text.
	Mask func(text string, values []string) string
	// OnRemote answers which commits a branch of the remote holds here.
	OnRemote func(ctx context.Context, cwd string, commits []string) map[string]bool
	SuspectedUploaded
	SuspectedRecords
}

// SuspectedUploaded is what looking through the conversations uploaded before
// needs.
type SuspectedUploaded struct {
	// Sessions names, by their CollectorSessionKey, the sessions whose
	// conversation this clone uploaded.
	Sessions func(ctx context.Context, cwd string) (map[string]bool, error)
	// Lift has the step look through what was uploaded before.
	Lift func(root string) error
	// Content reads conversations as an upload does, the step included: what
	// it finds is asked about.
	Content map[domain.ProviderKind]outbound.SessionContentSource
}

// SuspectedRecords are the records of agent sessions a person's answers are
// read from. A session is named by its CollectorSessionKey.
type SuspectedRecords struct {
	// Place is where the next records of a session go.
	Place func(session string) (file string, offset int64)
	// Replies reads what was answered in a session, in order: from is where
	// in its files to begin, codes are the questions looked for.
	Replies func(ctx context.Context, session string, from map[string]int64, codes []string) ([]domain.SuspectedReply, error)
}

// SuspectedQuestionService shows the questions about suspected strings and
// takes the answers. It reads the records on this computer and Git; it needs
// no server. The strings are read back from the tool's records each time and
// kept nowhere.
type SuspectedQuestionService struct {
	reports *SegmentReportService
	content map[domain.ProviderKind]outbound.SessionContentSource
	rules   SuspectedRules
	now     func() time.Time
}

// NewSuspectedQuestionService shows the questions of the sessions reports
// reads. The content sources read conversations without the pattern scrub.
func NewSuspectedQuestionService(reports *SegmentReportService, content map[domain.ProviderKind]outbound.SessionContentSource, rules SuspectedRules, now func() time.Time) *SuspectedQuestionService {
	return &SuspectedQuestionService{reports: reports, content: content, rules: rules, now: now}
}

var _ inbound.SuspectedQuestions = (*SuspectedQuestionService)(nil)

// Suspected lists the open questions, the oldest first, at most
// SuspectedAskedAtOnce of them, or the one code names whatever its answers.
func (s *SuspectedQuestionService) Suspected(ctx context.Context, cwd, code string) (domain.SuspectedAskedList, error) {
	out := domain.SuspectedAskedList{}
	err := s.each(ctx, cwd, code, &out, func(asked domain.SuspectedAsked, _ map[int]string) { out.Asked = append(out.Asked, asked) })
	return out, err
}

// Reveal returns the strings of a question in full, by their number. Only a
// person at a terminal is shown them.
func (s *SuspectedQuestionService) Reveal(ctx context.Context, cwd, code string) (domain.SuspectedAsked, map[int]string, error) {
	var one domain.SuspectedAsked
	var values map[int]string
	if code == "" {
		return one, nil, domain.ErrNotFound
	}
	err := s.each(ctx, cwd, code, &domain.SuspectedAskedList{}, func(asked domain.SuspectedAsked, found map[int]string) { one, values = asked, found })
	return one, values, err
}

// Answer records what a person said the strings of a question are: the one
// with the number, or with zero every one nobody answered about. The question
// of one string is asked without a number, also after it was said to be no
// secret, so zero names that one too. It says how many it answered, and for how
// many of them the conversations are uploaded again.
func (s *SuspectedQuestionService) Answer(ctx context.Context, cwd, code string, number int, answer domain.SuspectedAnswer) (answered, again int, err error) {
	switch answer {
	case domain.SuspectedMaskHere, domain.SuspectedNotSecret, domain.SuspectedTeamKey:
	default:
		return 0, 0, fmt.Errorf("unknown answer %q", answer)
	}
	if answer == domain.SuspectedNotSecret && number == 0 {
		return 0, 0, errors.New(`"not a secret" is said of one string at a time`)
	}
	err = s.rules.Update(cwd, func(state *domain.SuspectedState) error {
		answered, again = 0, 0
		for q := range state.Questions {
			if state.Questions[q].Code != code {
				continue
			}
			strs := state.Questions[q].Strings
			for i := range strs {
				held := &strs[i]
				if number != 0 && held.Number != number || number == 0 && held.Answer != "" && (len(strs) > 1 || held.Held()) {
					continue
				}
				if held.Answered(answer, s.now().UTC().Format(time.RFC3339)) {
					again++
				}
				answered++
			}
		}
		if answered == 0 {
			return fmt.Errorf("no open question %s: %w", code, domain.ErrNotFound)
		}
		return nil
	})
	return answered, again, err
}

// Give notes that cards were given to an agent session. It changes nothing of
// what is masked: a card only says which answer can count from now on.
func (s *SuspectedQuestionService) Give(_ context.Context, cwd, session string, cards []domain.SuspectedCard) error {
	if len(cards) == 0 {
		return nil
	}
	file, offset := s.rules.Place(session)
	return s.rules.Update(cwd, func(state *domain.SuspectedState) error {
		state.Give(session, file, offset, s.now(), cards)
		return nil
	})
}

// ScanUploaded looks through the conversations uploaded before the setting
// was turned on and opens questions about what it finds. It uploads nothing
// and leaves the masking policy as it is: an answer changes that.
func (s *SuspectedQuestionService) ScanUploaded(ctx context.Context, cwd string) (domain.SuspectedScan, error) {
	var out domain.SuspectedScan
	uploaded, err := s.rules.Sessions(ctx, cwd)
	if err != nil {
		return out, err
	}
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return out, err
	}
	if err := s.rules.Lift(cwd); err != nil {
		return out, err
	}
	_, records := domain.BuildSegmentReportWithRecords(inputs)
	for _, held := range records {
		key := domain.CollectorSessionKey(held.Provider, held.ID)
		if !uploaded[key] {
			continue
		}
		delete(uploaded, key)
		var ids []string
		for _, each := range held.Ranges {
			ids = append(ids, each...)
		}
		source := s.rules.Content[held.Provider]
		if source == nil {
			out.Unread++
			continue
		}
		if _, err := source.ReadSessionParts(ctx, inputs.Git.Root, held, ids, domain.SessionPartResume{}); err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			out.Unread++
			continue
		}
		out.Read++
	}
	out.Gone = len(uploaded)
	state, _, err := s.rules.Load(cwd)
	if err != nil {
		return out, err
	}
	out.Sent = state.SentOpen()
	return out, nil
}

// Take applies the answers a person gave in the agent sessions that were
// given questions. It reads their records from where they were when the
// question was given, and writes only when there is an answer.
func (s *SuspectedQuestionService) Take(ctx context.Context, cwd string) ([]domain.SuspectedRefusal, error) {
	return TakeSuspectedAnswers(ctx, cwd, s.rules)
}

// TakeSuspectedAnswers is SuspectedQuestionService.Take for a run that shows
// no question. Of rules it needs Load, Update and Replies. A session whose
// records cannot be read keeps its strings masked and stops no other.
func TakeSuspectedAnswers(ctx context.Context, cwd string, rules SuspectedRules) ([]domain.SuspectedRefusal, error) {
	state, ok, err := rules.Load(cwd)
	if err != nil || !ok || len(state.Given) == 0 {
		return nil, err
	}
	from, codes := map[string]map[string]int64{}, map[string][]string{}
	var sessions []string
	for _, given := range state.Given {
		if from[given.Session] == nil {
			from[given.Session] = map[string]int64{}
			sessions = append(sessions, given.Session)
		}
		if at, ok := from[given.Session][given.File]; !ok || given.Offset < at {
			from[given.Session][given.File] = given.Offset
		}
		code, _, _ := strings.Cut(given.Ref, ".")
		codes[given.Session] = append(codes[given.Session], code)
	}
	replies := map[string][]domain.SuspectedReply{}
	var failed error
	for _, session := range sessions {
		read, err := rules.Replies(ctx, session, from[session], codes[session])
		if err != nil {
			failed = err
			continue
		}
		if len(read) > 0 {
			replies[session] = read
		}
	}
	// Nothing is written when no answer counts.
	var refused []domain.SuspectedRefusal
	take := func(state *domain.SuspectedState) int {
		answered := 0
		refused = nil
		for _, session := range sessions {
			more, doubted := state.Take(session, replies[session])
			answered += more
			refused = append(refused, doubted...)
		}
		return answered
	}
	if len(replies) == 0 || take(&state) == 0 {
		return refused, failed
	}
	if err := rules.Update(cwd, func(state *domain.SuspectedState) error { take(state); return nil }); err != nil {
		return refused, err
	}
	return refused, failed
}

// suspectedSession is a session's conversation as the questions read it. Its
// events are not scrubbed: prepare scrubs the few that are shown or searched.
type suspectedSession struct {
	events   []domain.Event
	prepare  func(events []domain.Event) []domain.Event
	prepared map[string][]domain.Event
	// from says where the events of each record begin, count how many it has.
	from, count map[string]int
	calls       map[string]domain.Event
	records     domain.SessionRecordRanges
	report      domain.SegmentedSession
	// masked are the values of the held strings met in the session.
	masked []string
}

// record gives the scrubbed events of a record.
func (s *suspectedSession) record(id string) ([]domain.Event, bool) {
	from, ok := s.from[id]
	if !ok {
		return nil, false
	}
	events, done := s.prepared[id]
	if !done {
		events = s.prepare(s.events[from : from+s.count[id]])
		s.prepared[id] = events
	}
	return events, true
}

func (s *SuspectedQuestionService) each(ctx context.Context, cwd, code string, list *domain.SuspectedAskedList, give func(domain.SuspectedAsked, map[int]string)) error {
	state, ok, err := s.rules.Load(cwd)
	if err != nil {
		return err
	}
	if !ok {
		if code != "" {
			return fmt.Errorf("no question %s: %w", code, domain.ErrNotFound)
		}
		return nil
	}
	// A string put in .cxtsecrets since is masked by that list and is no
	// question any more.
	listed, err := s.rules.Listed(cwd)
	if err != nil {
		return err
	}
	registered := map[string]bool{}
	for _, value := range listed {
		registered[state.Of(value)] = true
	}
	var chosen []domain.SuspectedQuestion
	for _, question := range state.Questions {
		if code != "" && question.Code != code {
			continue
		}
		open := question
		open.Strings = nil
		for _, held := range question.Strings {
			if held.Answer == domain.SuspectedTeamKey && !registered[held.HMAC] {
				list.ToAdd = append(list.ToAdd, fmt.Sprintf("%s.%d", question.Code, held.Number))
			}
			if code != "" || held.Answer == "" && !registered[held.HMAC] {
				open.Strings = append(open.Strings, held)
			}
		}
		if len(open.Strings) == 0 {
			continue
		}
		list.Questions++
		list.Strings += len(open.Strings)
		if len(chosen) < SuspectedAskedAtOnce {
			chosen = append(chosen, open)
		}
	}
	if len(chosen) == 0 {
		if code != "" {
			return fmt.Errorf("no question %s: %w", code, domain.ErrNotFound)
		}
		return nil
	}
	inputs, err := s.reports.read(ctx, cwd)
	if err != nil {
		return err
	}
	report, records := domain.BuildSegmentReportWithRecords(inputs)
	sessions := map[string]*suspectedSession{}
	for _, question := range chosen {
		session, done := sessions[question.Session]
		if !done {
			session = s.session(ctx, inputs.Git.Root, state, question.Session, report, records)
			sessions[question.Session] = session
		}
		asked, values := s.ask(ctx, cwd, state, question, session, inputs.Git.Commits)
		give(asked, values)
	}
	return ctx.Err()
}

// session reads a session's conversation, or nil when it is not here.
func (s *SuspectedQuestionService) session(ctx context.Context, root string, state domain.SuspectedState, key string, report domain.SegmentReport, records []domain.SessionRecordRanges) *suspectedSession {
	for index, held := range records {
		if domain.CollectorSessionKey(held.Provider, held.ID) != key {
			continue
		}
		source := s.content[held.Provider]
		if source == nil {
			return nil
		}
		var ids []string
		for _, each := range held.Ranges {
			ids = append(ids, each...)
		}
		read, err := source.ReadSessionParts(ctx, root, held, ids, domain.SessionPartResume{})
		if err != nil || len(read.Missing) > 0 {
			return nil
		}
		out := &suspectedSession{from: map[string]int{}, count: map[string]int{}, calls: map[string]domain.Event{}, records: held, report: report.Sessions[index],
			prepared: map[string][]domain.Event{}, prepare: func(events []domain.Event) []domain.Event {
				return s.rules.Prepare(root, domain.CIRDocument{Events: events}).Events
			}}
		at := 0
		for _, part := range read.Parts {
			for _, count := range part.Counts {
				out.from[ids[at]], out.count[ids[at]] = len(out.events), count
				at++
				out.events = append(out.events, part.Events[:count]...)
				part.Events = part.Events[count:]
			}
		}
		for _, event := range out.events {
			if event.Kind == domain.EventToolCall {
				out.calls[event.CallID] = event
			}
		}
		for _, question := range state.Questions {
			for _, each := range question.Strings {
				if value, _, ok := s.find(state, out, each); ok && each.Held() {
					out.masked = append(out.masked, value)
				}
			}
		}
		return out
	}
	return nil
}

// find reads a string back from the record of the session it was met in.
func (s *SuspectedQuestionService) find(state domain.SuspectedState, session *suspectedSession, held domain.SuspectedString) (string, domain.SuspectedPlace, bool) {
	for _, place := range held.Places {
		if place.Provider != session.records.Provider || place.SessionID != session.records.ID {
			continue
		}
		events, ok := session.record(place.Record)
		if !ok {
			continue
		}
		value, ok := s.rules.Find(state, events, held, place)
		return value, place, ok
	}
	return "", domain.SuspectedPlace{}, false
}

func (s *SuspectedQuestionService) ask(ctx context.Context, cwd string, state domain.SuspectedState, question domain.SuspectedQuestion, session *suspectedSession, commits []domain.RecordedCommit) (domain.SuspectedAsked, map[int]string) {
	asked := domain.SuspectedAsked{Code: question.Code}
	provider, id, _ := strings.Cut(question.Session, "/")
	asked.Session = domain.SessionUploadKey{Provider: domain.ProviderKind(provider), SessionID: id}
	for _, whole := range state.Questions {
		if whole.Code == question.Code {
			asked.Total = len(whole.Strings)
		}
	}
	values := map[int]string{}
	for _, held := range question.Strings {
		asked.Strings = append(asked.Strings, domain.SuspectedAskedString{Number: held.Number, Kind: held.Kind, Length: held.Length, Shown: "●●●", Others: len(held.Places) - 1, Sent: held.Sent, MaybeSent: held.MaybeSent, Released: held.Released, Answer: held.Answer})
	}
	var events []domain.Event
	known := false
	if session != nil {
		events, known = session.record(question.Record)
	}
	if !known {
		asked.Gone = true
		return asked, values
	}
	masked := append([]string(nil), session.masked...)
	first := -1
	for index, held := range question.Strings {
		value, place, ok := s.find(state, session, held)
		if !ok {
			continue
		}
		values[held.Number] = value
		// The event and the text that hold it.
		for at := range events {
			s.rules.Texts(events[at:at+1], func(text string) {
				if asked.Strings[index].Context != "" {
					return
				}
				offset := place.At
				if offset < 0 || offset+len(value) > len(text) || text[offset:offset+len(value)] != value {
					if offset = strings.Index(text, value); offset < 0 {
						return
					}
				}
				if first < 0 {
					first = at
				}
				numbered := events[at].Kind == domain.EventToolResult && session.calls[events[at].CallID].ToolName == "read_file"
				asked.Strings[index].Line, asked.Strings[index].Context = s.around(text, offset, value, append(masked, value), numbered)
			})
		}
		asked.Strings[index].Shown = domain.ShortenSuspected(value)
	}
	if first < 0 {
		first = 0
	}
	if len(events) > 0 {
		asked.At = events[first].Ts
		asked.Source = s.source(events[first], session, masked)
	}
	prompt := -1
	for at, event := range session.events[:min(len(session.events), session.from[question.Record]+first+1)] {
		if event.Kind == domain.EventMessage && event.Role == "user" && !event.AgentMessage && !event.CompactSummary {
			asked.Turn++
			prompt = at
		}
	}
	if prompt >= 0 {
		for _, block := range session.prepare(session.events[prompt : prompt+1])[0].Blocks {
			asked.Prompt += block.Text + " "
		}
	}
	asked.Prompt = excerpt(s.rules.Mask(asked.Prompt, masked), 40)
	asked.Opens, asked.Commit = s.opens(ctx, cwd, question.Record, session, commits)
	return asked, values
}

// opens says, from local Git, who reads the segment that holds a record.
func (s *SuspectedQuestionService) opens(ctx context.Context, cwd, record string, session *suspectedSession, commits []domain.RecordedCommit) (domain.SuspectedOpens, string) {
	for index, ids := range session.records.Ranges {
		held := false
		for _, id := range ids {
			held = held || id == record
		}
		if !held || index >= len(session.report.Segments) {
			continue
		}
		type copied struct {
			at             int64
			email, subject string
		}
		linked := map[string]string{} // commit or copy -> the segment's commit
		copies := map[copied]string{}
		first := ""
		for _, commit := range session.report.Segments[index].Commits {
			linked[commit.SHA] = commit.SHA
			if first == "" {
				first = commit.SHA
			}
			for _, each := range commits {
				if each.SHA == commit.SHA {
					copies[copied{each.AuthoredSec, each.AuthorEmail, each.Subject}] = commit.SHA
				}
			}
		}
		for _, each := range commits {
			if of, ok := copies[copied{each.AuthoredSec, each.AuthorEmail, each.Subject}]; ok && linked[each.SHA] == "" {
				linked[each.SHA] = of
			}
		}
		var asked []string
		for sha := range linked {
			asked = append(asked, sha)
		}
		for sha, there := range s.rules.OnRemote(ctx, cwd, asked) {
			if there {
				return domain.SuspectedOpen, linked[sha]
			}
		}
		return domain.SuspectedMayOpen, first
	}
	return domain.SuspectedNotCommitted, ""
}

// source says in words where an event's text comes from.
func (s *SuspectedQuestionService) source(event domain.Event, session *suspectedSession, masked []string) string {
	say := func(text string, limit int) string { return excerpt(s.rules.Mask(text, masked), limit) }
	of := func(call domain.Event) string {
		name := call.ProviderToolName
		if name == "" {
			name = call.ToolName
		}
		return say(name, 60)
	}
	switch event.Kind {
	case domain.EventMessage:
		switch {
		case event.CompactSummary:
			return "the summary the tool made of the conversation"
		case event.Role == "assistant":
			return "the agent's own message"
		case event.AgentMessage || event.Role != "user":
			return "a message from the tool or another agent"
		}
		return "your message"
	case domain.EventReasoning:
		return "the agent's own reasoning"
	case domain.EventToolCall:
		if path := toolPath(event); path != "" && event.ToolName == "apply_patch" {
			return "a file the agent wrote, " + say(path, 100)
		}
		if command := toolCommand(event); command != "" {
			return "a command the agent ran, `" + say(command, 80) + "`"
		}
		return "what the agent gave the tool " + of(event)
	case domain.EventToolResult:
		call, known := session.calls[event.CallID]
		if !known {
			return "the output of a tool"
		}
		call = session.prepare([]domain.Event{call})[0]
		if path := toolPath(call); path != "" && call.ToolName == "read_file" {
			return "a file the agent read, " + say(path, 100)
		}
		if command := toolCommand(call); command != "" {
			return "output of `" + say(command, 80) + "`"
		}
		return "output of the tool " + of(call)
	}
	return "the conversation"
}

func toolPath(call domain.Event) string {
	for _, name := range []string{"file_path", "path", "notebook_path"} {
		if path, ok := call.Input[name].(string); ok && path != "" {
			return path
		}
	}
	return ""
}

func toolCommand(call domain.Event) string {
	if call.ToolName != "shell" {
		return ""
	}
	switch command := call.Input["command"].(type) {
	case string:
		return command
	case []interface{}:
		var words []string
		for _, word := range command {
			words = append(words, fmt.Sprint(word))
		}
		return strings.Join(words, " ")
	}
	return ""
}

// readLineNumber is how a tool that reads files numbers their lines.
var readLineNumber = regexp.MustCompile(`^\s*(\d+)(?:→|\t)`)

// around is the text within a line around the value at offset, about 60
// characters of it, with the value shortened and every other suspected
// string masked, and the number of the line.
func (s *SuspectedQuestionService) around(text string, offset int, value string, masked []string, numbered bool) (int, string) {
	start := strings.LastIndexByte(text[:offset], '\n') + 1
	end := len(text)
	if at := strings.IndexByte(text[offset+len(value):], '\n'); at >= 0 {
		end = offset + len(value) + at
	}
	line := 0
	if strings.Contains(strings.TrimRight(text, "\n"), "\n") {
		line = strings.Count(text[:offset], "\n") + 1
	}
	before := text[start:offset]
	if numbered {
		line = 0
		if at := readLineNumber.FindStringSubmatchIndex(before); at != nil {
			line, _ = strconv.Atoi(before[at[2]:at[3]])
			before = before[at[1]:]
		}
	}
	// Each side is masked on its own: the value stands between them.
	left := []rune(plain(s.rules.Mask(before, masked)))
	right := []rune(plain(s.rules.Mask(text[offset+len(value):end], masked)))
	head, tail := "", ""
	if len(left) > 30 {
		left, head = left[len(left)-30:], "…"
	}
	if len(right) > 30 {
		right, tail = right[:30], "…"
	}
	return line, strings.TrimSpace(head + string(left) + domain.ShortenSuspected(value) + string(right) + tail)
}

// excerpt is the first words of a text on one line, at most limit characters.
func excerpt(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(plain(text)), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:limit])) + "…"
}

// plain takes out what a terminal would act on.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, text)
}
