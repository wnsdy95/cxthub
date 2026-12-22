package sessionrecords

import (
	"runtime"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// partScrubber applies the pattern scrub to the events of a reader's parts
// beside the conversion of the parts after them. The scrub changes the text
// of events alone, never their number or the envelope the next part goes on
// from, so each part is scrubbed on its own and the parts are the ones a
// scrub of each part in turn gives.
//
// A panic in a worker is not lost: wait raises it again in the reader's own
// goroutine, where a scrub that ran in turn would have raised it, so that
// whatever recovers there (the collector's crash note) still sees it.
type partScrubber struct {
	parts    []domain.SessionPartRead
	repoRoot string
	pattern  func(domain.CIRDocument, string) domain.CIRDocument
	step     *suspectedStep
	queue    chan int
	done     sync.WaitGroup
	mu       sync.Mutex
	panicked bool
	value    any
}

// scrubPart is the pattern scrub of one part: capture.ScrubDoc, which a test
// replaces.
var scrubPart = capture.ScrubDoc

// scrubWorkers is how many workers scrub the parts of one read: limit when
// it is positive, else as many as Go runs threads; at most one per part.
func scrubWorkers(limit, parts int) int {
	workers := runtime.GOMAXPROCS(0)
	if limit > 0 {
		workers = min(workers, limit)
	}
	return max(1, min(workers, parts))
}

// newPartScrubber scrubs the parts as they are handed over; parts is the
// slice the reader fills, with one place for each part. Without a pattern
// scrub (withoutPatternScrub) the events are left as decoded.
func newPartScrubber(parts []domain.SessionPartRead, repoRoot string, workers int, withoutPatternScrub bool) *partScrubber {
	pattern := scrubPart
	if withoutPatternScrub {
		pattern = func(doc domain.CIRDocument, _ string) domain.CIRDocument { return doc }
	}
	s := &partScrubber{parts: parts, repoRoot: repoRoot, pattern: pattern, queue: make(chan int, len(parts))}
	for range workers {
		s.done.Add(1)
		go s.work()
	}
	return s
}

// withSuspected has the parts scrubbed up to the step for suspected strings,
// which then masks them all together (suspectedStep.finish). A nil step
// changes nothing. It is given before the first part is handed over.
func (s *partScrubber) withSuspected(step *suspectedStep) *partScrubber {
	s.step = step
	return s
}

func (s *partScrubber) work() {
	defer s.done.Done()
	defer func() {
		if r := recover(); r != nil {
			s.mu.Lock()
			if !s.panicked {
				s.panicked, s.value = true, r
			}
			s.mu.Unlock()
			// The parts this worker would have taken are left to the others;
			// the read fails anyway.
			for range s.queue {
			}
		}
	}()
	for index := range s.queue {
		part := &s.parts[index]
		if s.step != nil {
			s.step.look(index, domain.CIRDocument{Envelope: part.Envelope, Events: part.Events})
			continue
		}
		part.Events = s.pattern(domain.CIRDocument{Envelope: part.Envelope, Events: part.Events}, s.repoRoot).Events
	}
}

// scrub hands over the part at index, which the reader no longer touches.
func (s *partScrubber) scrub(index int) { s.queue <- index }

// wait returns once every part handed over is scrubbed, and raises again a
// panic a worker recovered. It is called once, on every path out of the
// reader.
func (s *partScrubber) wait() {
	close(s.queue)
	s.done.Wait()
	if s.panicked {
		panic(s.value)
	}
}
