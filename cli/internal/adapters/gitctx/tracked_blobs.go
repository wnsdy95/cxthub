package gitctx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Some builds of Git match fixed strings one at a time with a regular
// expression engine, so git grep takes seconds over a few hundred strings. So
// the files of HEAD are first searched here, in one pass for all strings, for
// which strings and files could match at all; Git is then asked only about
// those, and stays the one that says what counts as a match in a text file.

// trackedGram is how many bytes at a string's beginning the search looks up.
const trackedGram = 4

// trackedSearch finds which of many strings a text holds.
type trackedSearch struct {
	// first holds a bit for each hash of a string's first bytes, and at the
	// strings by those bytes.
	first [1 << 13]uint64
	at    map[uint32][]string
}

// newTrackedSearch looks for values, each of at least trackedGram bytes.
func newTrackedSearch(values []string) *trackedSearch {
	s := &trackedSearch{at: map[uint32][]string{}}
	for _, value := range values {
		gram := uint32(value[0]) | uint32(value[1])<<8 | uint32(value[2])<<16 | uint32(value[3])<<24
		if s.at[gram] == nil {
			hash := trackedHash(gram)
			s.first[hash>>6] |= 1 << (hash & 63)
		}
		s.at[gram] = append(s.at[gram], value)
	}
	return s
}

func trackedHash(gram uint32) uint32 { return gram * 2654435761 >> 13 }

// find calls found for every string text holds, more than once when it holds
// it more than once.
func (s *trackedSearch) find(text []byte, found func(string)) {
	if len(text) < trackedGram {
		return
	}
	gram := uint32(text[0])<<8 | uint32(text[1])<<16 | uint32(text[2])<<24
	for i := trackedGram - 1; i < len(text); i++ {
		gram = gram>>8 | uint32(text[i])<<24
		hash := trackedHash(gram)
		if s.first[hash>>6]&(1<<(hash&63)) == 0 {
			continue
		}
		rest := text[i-(trackedGram-1):]
		for _, value := range s.at[gram] {
			if len(rest) >= len(value) && string(rest[:len(value)]) == value {
				found(value)
			}
		}
	}
}

// trackedCandidates returns which of values some file of HEAD holds, a binary
// one included, and the files that hold them, named as git grep names them.
// Each value is at least trackedGram bytes long. ok is false when Git did not
// give the files as expected; Git is then asked about every value.
func trackedCandidates(ctx context.Context, root string, values []string) (held map[string]bool, files []string, ok bool) {
	env := append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	list := exec.CommandContext(ctx, "git", "-C", root, "ls-tree", "-r", "-z", "HEAD")
	list.Env = env
	listed, err := list.Output()
	if err != nil {
		return nil, nil, false
	}
	// One file can be tracked under several names.
	names := map[string][]string{}
	var ids []string
	for _, entry := range strings.Split(string(listed), "\x00") {
		about, name, cut := strings.Cut(entry, "\t")
		fields := strings.Fields(about)
		if !cut || len(fields) != 3 {
			if entry == "" {
				continue
			}
			return nil, nil, false
		}
		if fields[1] != "blob" {
			continue
		}
		if names[fields[2]] == nil {
			ids = append(ids, fields[2])
		}
		names[fields[2]] = append(names[fields[2]], name)
	}

	search := newTrackedSearch(values)
	held = map[string]bool{}
	var mu sync.Mutex
	workers := max(1, min(runtime.GOMAXPROCS(0), 8, (len(ids)+63)/64))
	failed := false
	var wg sync.WaitGroup
	for worker := range workers {
		mine := ids[len(ids)*worker/workers : len(ids)*(worker+1)/workers]
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := readTrackedBlobs(ctx, root, env, mine, func(id string, text []byte) {
				any := false
				hits := map[string]bool{}
				search.find(text, func(value string) { any, hits[value] = true, true })
				if !any {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for value := range hits {
					held[value] = true
				}
				files = append(files, names[id]...)
			})
			if err != nil {
				mu.Lock()
				failed = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if failed {
		return nil, nil, false
	}
	return held, files, true
}

// readTrackedBlobs passes the content of each object to blob, which must not
// keep it.
func readTrackedBlobs(ctx context.Context, root string, env, ids []string, blob func(id string, text []byte)) error {
	if len(ids) == 0 {
		return nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "cat-file", "--batch", "--buffer")
	cmd.Env = env
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readErr := func() error {
		reader := bufio.NewReaderSize(stdout, 1<<20)
		var text []byte
		for _, id := range ids {
			header, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			fields := strings.Fields(header)
			if len(fields) != 3 || fields[0] != id {
				return errors.New("an object is missing")
			}
			size, err := strconv.Atoi(fields[2])
			if err != nil || size < 0 {
				return errors.New("an object has no size")
			}
			if cap(text) < size+1 {
				text = make([]byte, size+1)
			}
			text = text[:size+1]
			if _, err := io.ReadFull(reader, text); err != nil {
				return err
			}
			blob(id, bytes.TrimSuffix(text, []byte{'\n'}))
		}
		return nil
	}()
	// What is left is drained so that Git can end.
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); readErr == nil {
		readErr = err
	}
	return readErr
}
