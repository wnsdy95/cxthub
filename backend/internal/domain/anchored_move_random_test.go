package domain

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// movingSession is a session as cxt reads it: its records, each with its time
// and turn and whether the session holds it at the moment, and the commits
// made in it that can be told, each by the record it was made at.
type movingSession struct {
	times   []time.Time
	turns   []int
	copied  map[int]bool
	commits []int
}

func (s *movingSession) grow(r *rand.Rand, records int) {
	for ; records > 0; records-- {
		turn, at := 0, time.Date(2031, 1, 2, 3, len(s.turns), 0, 0, time.UTC)
		if len(s.turns) > 0 {
			turn = s.turns[len(s.turns)-1]
			if r.Intn(4) == 0 {
				if turn++; r.Intn(3) == 0 {
					// The message waited for the turn before to end.
					at = at.Add(-time.Duration(90+r.Intn(100)) * time.Second)
				}
			}
		}
		if s.times, s.turns = append(s.times, at), append(s.turns, turn); r.Intn(8) == 0 {
			s.commits = append(s.commits, len(s.turns)-1)
		}
	}
}

// copies makes records another session's, which this one holds copies of.
func (s *movingSession) copies(first, records int) {
	s.copied = map[int]bool{}
	for record := first; record < min(first+records, len(s.turns)); record++ {
		s.copied[record] = true
	}
}

// report cuts the session as cxt does: a segment ends with the turn its
// commit was made in, or at the commit when another follows in that turn.
// Every record has two events. It answers the records of the report with it.
func (s *movingSession) report() (AnchoredSessionBody, []int) {
	var held []int
	for record := range s.turns {
		if !s.copied[record] {
			held = append(held, record)
		}
	}
	part := func(first, last int) AnchoredRange {
		earliest, latest := s.times[held[first]], s.times[held[first]]
		for _, record := range held[first : last+1] {
			if at := s.times[record]; at.Before(earliest) {
				earliest = at
			} else if at.After(latest) {
				latest = at
			}
		}
		return AnchoredRange{First: fmt.Sprint("r", held[first]), Last: fmt.Sprint("r", held[last]), FirstOrdinal: first, LastOrdinal: last,
			StartedAt: &earliest, EndedAt: &latest, FirstEvent: 2 * first, Events: 2 * (last - first + 1)}
	}
	body := AnchoredSessionBody{Records: len(held), CopiedRecords: len(s.turns) - len(held), Content: &AnchoredContent{Events: 2 * len(held)}}
	commits := slices.DeleteFunc(slices.Clone(s.commits), func(commit int) bool { return s.copied[commit] })
	from := 0
	for index, commit := range commits {
		last := slices.Index(held, commit)
		for (index+1 == len(commits) || s.turns[commits[index+1]] != s.turns[commit]) && last+1 < len(held) && s.turns[held[last+1]] == s.turns[commit] {
			last++
		}
		body.Segments = append(body.Segments, AnchoredSegment{AnchoredRange: part(from, last), Commits: []AnchoredCommit{{SHA: fmt.Sprintf("%040d", commit)}}})
		from = last + 1
	}
	if from == len(held) {
		return body, held
	}
	body.Uncommitted = &AnchoredUncommitted{AnchoredRange: part(from, len(held)-1)}
	for position := from; position < len(held); position++ {
		if position == from || s.turns[held[position]] != s.turns[held[position-1]] {
			body.Uncommitted.Turns = append(body.Uncommitted.Turns, AnchoredTurnMark{FirstOrdinal: position, FirstEvent: 2 * position, StartedAt: &s.times[held[position]]})
		}
	}
	return body, held
}

// Whatever a session goes through between two reports, what stays open are
// records that were open. As long as it keeps its records, all of them stay
// open: when it goes on, in the middle of a turn too, when it is committed,
// and when a commit can no longer be told.
func TestOpenRecordsOfARandomSessionStayOpenAndNoOthers(t *testing.T) {
	for _, change := range []string{"it keeps its records", "records are found before the first", "records are found between", "records become another session's"} {
		t.Run(change, func(t *testing.T) {
			rounds, closed := 0, 0
			for seed := int64(0); seed < 4000; seed++ {
				r := rand.New(rand.NewSource(seed))
				var s movingSession
				s.grow(r, 8+r.Intn(24))
				switch change {
				case "records are found before the first":
					s.copies(0, 1+r.Intn(5))
				case "records are found between":
					s.copies(1+r.Intn(len(s.turns)-3), 1+r.Intn(5))
				}
				before, was := s.report()
				var stored []AnchoredPublishedRange
				open := map[int]bool{}
				publish := func(first, last int) {
					stored = append(stored, AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: 2 * first, Events: 2 * (last - first + 1), By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}})
					for _, record := range was[first : last+1] {
						open[record] = true
					}
				}
				for _, segment := range before.Segments {
					if r.Intn(2) == 0 {
						publish(segment.FirstOrdinal, segment.LastOrdinal)
					}
				}
				if part := before.Uncommitted; part != nil && r.Intn(3) == 0 {
					publish(part.FirstOrdinal, part.FirstOrdinal+r.Intn(part.LastOrdinal-part.FirstOrdinal+1))
				}
				if len(stored) == 0 {
					continue
				}
				rounds++
				s.copied = nil
				if change == "records become another session's" {
					s.copies(r.Intn(len(s.turns)), 1+r.Intn(8))
				}
				if r.Intn(2) == 0 {
					s.commits = slices.DeleteFunc(s.commits, func(int) bool { return r.Intn(2) == 0 })
				}
				if r.Intn(4) > 0 {
					s.grow(r, 1+r.Intn(12))
				}
				if last := len(s.turns) - 1; r.Intn(3) == 0 && !slices.Contains(s.commits, last) {
					s.commits = append(s.commits, last)
				}
				next, is := s.report()
				move := AnchoredMoveBetween(before, next)
				if kept := len(is) >= len(was) && slices.Equal(was, is[:len(was)]); move.Stays() && !kept || !move.Stays() && change == "it keeps its records" {
					t.Fatalf("round %d says that every record stays: %v\nbefore %+v\nnext %+v", seed, move.Stays(), before, next)
				}
				left := map[int]bool{}
				for _, published := range move.Ranges(stored, next) {
					for _, record := range is[published.FirstOrdinal : published.LastOrdinal+1] {
						if left[record] = true; !open[record] {
							t.Fatalf("round %d opens record %d\nbefore %+v\nnext %+v\nstored %+v", seed, record, before, next, stored)
						}
					}
					if published.FirstEvent != 2*published.FirstOrdinal || published.Events != 2*(published.LastOrdinal-published.FirstOrdinal+1) {
						t.Fatalf("round %d opens other events than records: %+v", seed, published)
					}
				}
				if slices.ContainsFunc(is, func(record int) bool { return open[record] && !left[record] }) {
					closed++
					if change == "it keeps its records" {
						t.Fatalf("round %d closes records\nbefore %+v\nnext %+v\nstored %+v", seed, before, next, stored)
					}
				}
			}
			if rounds < 2000 || closed == rounds {
				t.Fatalf("%d rounds, %d of which close records", rounds, closed)
			}
			t.Logf("%d rounds, %d of which close records", rounds, closed)
		})
	}
}
