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
// scrub of each part in turn gives. It uses as many workers as Go runs
// threads, at most one per part.
type partScrubber struct {
	parts    []domain.SessionPartRead
	repoRoot string
	queue    chan int
	done     sync.WaitGroup
}

// newPartScrubber scrubs the parts as they are handed over; parts is the
// slice the reader fills, with one place for each part.
func newPartScrubber(parts []domain.SessionPartRead, repoRoot string) *partScrubber {
	s := &partScrubber{parts: parts, repoRoot: repoRoot, queue: make(chan int, len(parts))}
	workers := min(runtime.GOMAXPROCS(0), len(parts))
	for range workers {
		s.done.Add(1)
		go func() {
			defer s.done.Done()
			for index := range s.queue {
				part := &s.parts[index]
				part.Events = capture.ScrubDoc(domain.CIRDocument{Envelope: part.Envelope, Events: part.Events}, s.repoRoot).Events
			}
		}()
	}
	return s
}

// scrub hands over the part at index, which the reader no longer touches.
func (s *partScrubber) scrub(index int) { s.queue <- index }

// wait returns once every part handed over is scrubbed. It is called once,
// on every path out of the reader.
func (s *partScrubber) wait() {
	close(s.queue)
	s.done.Wait()
}
