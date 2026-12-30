package sessionrecords

import (
	"slices"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A record can hold what another session said: the report of a sub-agent, which
// may have begun long before it. Those words were said from the moment that
// session began on, and in the folders it was in, so the record counts from
// then. When that is not known, or that session was in a checkout of another
// repository or held something said elsewhere itself, neither was the record
// said here (domain.AnchoredSaidMark).

// saidReport is a record that holds what other sessions said: from has their
// places in saidReports.sessions. unknown is set when it holds something of
// which nothing here says who said it.
type saidReport struct {
	item    string
	from    []int
	unknown bool
}

// saidReports are the sessions of a read and what each holds of the others.
type saidReports struct {
	scope *scopeMemo
	batch *domain.SessionRecordBatch
	// sessions are those of the batch, in its order, and then the ones that
	// were left out of it, and place has the place of each of the batch.
	sessions []domain.RecordedSession
	place    map[string]int
	// beside holds the folders of the files that were set aside of a session.
	beside  map[string][]string
	folders map[int][]string
	held    map[int][]saidReport
	sources map[int]int64
}

func (m *scopeMemo) newSaidReports(batch *domain.SessionRecordBatch, beside map[string][]string) *saidReports {
	p := &saidReports{scope: m, batch: batch, sessions: slices.Clip(batch.Sessions), place: make(map[string]int, len(batch.Sessions)), beside: beside,
		folders: map[int][]string{}, held: map[int][]saidReport{}, sources: map[int]int64{}}
	for index, session := range batch.Sessions {
		p.place[session.ID] = index
	}
	return p
}

// foreign lists the folders of other repositories the session was in.
func (p *saidReports) foreign(index int) []string {
	folders, known := p.folders[index]
	if !known {
		session := p.sessions[index]
		folders = p.scope.foreignFolders(session)
		for _, folder := range p.beside[session.ID] {
			if p.scope.foreign(folder) {
				folders = append(folders, folder)
			}
		}
		p.folders[index] = folders
	}
	return folders
}

// maxSpawnDepth bounds the sessions one looks up from a session to the one that
// began them all.
const maxSpawnDepth = 32

// mark tells every session that can have a mark which folders of other
// repositories it was in, with those of the sessions it was spawned from, and
// which of its records hold what another one said.
func (p *saidReports) mark() {
	for index := range p.batch.Sessions {
		session := &p.batch.Sessions[index]
		if !session.SaidSince() {
			continue
		}
		folders := slices.Clone(p.foreign(index))
		for up, depth := *session, 0; up.Sub; depth++ {
			at, read := p.place[up.Parent]
			if !read || depth == maxSpawnDepth {
				// Nothing says where it was.
				folders = append(folders, "")
				break
			}
			up = p.sessions[at]
			folders = append(folders, p.foreign(at)...)
		}
		session.SetForeignFolders(folders)
		held := map[string]int64{}
		for _, report := range p.held[index] {
			since, known := held[report.item]
			if at := p.since(report); !known || at < since {
				held[report.item] = at
			}
		}
		for at := range session.Items {
			since, holds := held[session.Items[at].ID]
			if !holds {
				continue
			}
			if session.Items[at].SetSaid(since); since == 0 {
				session.Items[at].SetSaidElsewhere()
			}
		}
	}
}

// since is since when what the record holds was said, or zero when that is not
// known.
func (p *saidReports) since(report saidReport) int64 {
	if report.unknown || len(report.from) == 0 {
		return 0
	}
	since := p.source(report.from[0])
	for _, index := range report.from[1:] {
		since = min(since, p.source(index))
	}
	return since
}

// source is since when what the session reports was said: since it began, or
// zero when that is not known. What a Codex thread holds from before it was
// made is of the one that began it.
func (p *saidReports) source(index int) int64 {
	if since, known := p.sources[index]; known {
		// A session that reports to one that reports to it is not known.
		return since
	}
	p.sources[index] = 0
	session := p.sessions[index]
	since, known := session.StartedMs, len(p.foreign(index)) == 0
	for _, item := range session.Items {
		at := item.AtMs
		if said := item.Said(); said > 0 {
			at = min(at, said)
		}
		known = known && item.Said() >= 0
		if at > 0 && (since == 0 || at < since && session.StartedMs == 0) {
			since = at
		}
	}
	for _, report := range p.held[index] {
		since = min(since, p.since(report))
	}
	if !known {
		since = 0
	}
	p.sources[index] = since
	return since
}

// markCodexSaid marks the threads of a read.
func (m *scopeMemo) markCodexSaid(batch *domain.SessionRecordBatch) {
	said := m.newSaidReports(batch, nil)
	said.takeCodexCalls()
	said.mark()
}

// takeCodexCalls finds the records of the agent-to-agent calls that can hold
// what the other thread said last. The one that began it cannot.
func (p *saidReports) takeCodexCalls() {
	held := map[string][]saidReport{}
	for _, call := range p.batch.Calls {
		if call.Tool == "spawnAgent" || len(call.To) == 0 {
			continue
		}
		report := saidReport{item: call.Item}
		for _, thread := range call.To {
			at, read := p.place[thread]
			report.unknown = report.unknown || !read
			report.from = append(report.from, at)
		}
		held[call.Item] = append(held[call.Item], report)
	}
	if len(held) == 0 {
		return
	}
	for index, session := range p.sessions {
		if !session.SaidSince() {
			continue
		}
		for _, item := range session.Items {
			p.held[index] = append(p.held[index], held[item.ID]...)
		}
	}
}

// claudeTeller is a session with what its files say of the sub-sessions it
// began.
type claudeTeller struct {
	session domain.RecordedSession
	// root is the session at the top, call the one that began this session and
	// run the workflow run it is of, where they are known.
	root, call, run string
	reports         []claudeReport
	runs            map[string]claudeRun
}

// takeClaudeReports finds which sub-sessions the reports in the sessions' files
// are of. One session at the top and all below it name each other's.
func (p *saidReports) takeClaudeReports(tellers []claudeTeller) {
	type name struct{ root, agent, call, run string }
	named := map[name][]int{}
	places := make([]int, len(tellers))
	for index, teller := range tellers {
		at, read := p.place[teller.session.ID]
		if !read || p.sessions[at].Source != teller.session.Source {
			at = len(p.sessions)
			p.sessions = append(p.sessions, teller.session)
		}
		places[index] = at
		if !teller.session.Sub {
			continue
		}
		names := []name{{root: teller.root, agent: teller.session.ID}}
		if teller.call != "" {
			names = append(names, name{root: teller.root, call: teller.call})
		}
		if teller.run != "" {
			names = append(names, name{root: teller.root, run: teller.run})
		}
		for _, each := range names {
			named[each] = append(named[each], at)
		}
	}
	for index, teller := range tellers {
		// A task is a sub-agent when what its call returned says so.
		unknown := map[string]bool{}
		for _, told := range teller.reports {
			unknown[told.Task] = unknown[told.Task] || told.Unknown && told.Task != ""
		}
		for _, told := range teller.reports {
			var from []int
			if told.Task != "" {
				from = append(from, named[name{root: teller.root, agent: told.Task}]...)
			}
			if told.Call != "" {
				from = append(from, named[name{root: teller.root, call: told.Call}]...)
				for run, started := range teller.runs {
					if started.Call == told.Call {
						from = append(from, named[name{root: teller.root, run: run}]...)
					}
				}
			}
			if len(from) > 0 || told.Unknown || unknown[told.Task] {
				p.held[places[index]] = append(p.held[places[index]], saidReport{item: told.Item, from: from})
			}
		}
	}
}
