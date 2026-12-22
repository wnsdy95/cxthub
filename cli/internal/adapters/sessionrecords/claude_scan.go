package sessionrecords

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// A session file belongs to a repository only by the working folders its
// records name (claudeFileWorksIn), and a record names its folder in its
// "cwd" field. Finding those folders does not need the records decoded: the
// folders a scan for "cwd" keys finds are every folder the records name, and
// maybe more (a "cwd" key nested in a tool's input, say), never fewer. So a
// file whose scan finds folders, none of them in the repository, holds no
// session of the repository, and decoding it can be skipped. A file whose
// scan finds no folder, or cannot be scanned, is decoded as before.

// claudeCwdKey is how Claude Code writes the key.
var claudeCwdKey = []byte(`"cwd"`)

// claudeScanChunk is how much of a file a scan holds at once.
const claudeScanChunk = 1 << 20

// claudeScanMaxValue bounds a folder's length: a longer one is no folder,
// and the file is decoded instead.
const claudeScanMaxValue = 64 << 10

var claudeScanBuffers = sync.Pool{New: func() any {
	buf := make([]byte, claudeScanChunk+claudeScanMaxValue)
	return &buf
}}

// claudeFileFolders returns the distinct folders the "cwd" keys of a
// session file name, as platform.FolderKey writes them; ok is false when
// the file could not be read to its end, a value could not be read, or no
// key was found. When enough, if set, says a folder decides the file, it is
// returned alone and the rest of the file is not read.
func claudeFileFolders(path string, enough func(folder string) bool) (folders []string, ok bool) {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	seen := map[string]bool{}
	var last []byte
	pooled := claudeScanBuffers.Get().(*[]byte)
	defer claudeScanBuffers.Put(pooled)
	// What is kept from one read to the next is at most claudeScanMaxValue.
	buf := (*pooled)[:0]
	for {
		held := len(buf)
		n, readErr := io.ReadFull(file, buf[held:held+claudeScanChunk])
		buf = buf[:held+n]
		end := readErr != nil
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return nil, false
		}
		at := 0
		carry := -1
		for {
			i := bytes.Index(buf[at:], claudeCwdKey)
			if i < 0 {
				break
			}
			i += at
			value, next, state := claudeScanValue(buf, i+len(claudeCwdKey))
			switch state {
			case claudeScanMore:
				if !end {
					carry = i
				}
			case claudeScanBad:
				return nil, false
			case claudeScanFound:
				if !bytes.Equal(value, last) {
					last = append(last[:0], value...)
					if enough != nil && !seen[string(value)] && bytes.IndexByte(value, '\\') < 0 {
						if folder := platform.FolderKey(string(value)); enough(folder) {
							return []string{folder}, true
						}
					}
					seen[string(value)] = true
				}
			}
			if carry >= 0 || state == claudeScanMore {
				break
			}
			at = next
		}
		if end {
			break
		}
		// Keep what a key or value cut by the chunk's end needs.
		keep := len(buf) - (len(claudeCwdKey) - 1)
		if carry >= 0 {
			keep = carry
		}
		if len(buf)-keep > claudeScanMaxValue {
			return nil, false
		}
		buf = append(buf[:0], buf[keep:]...)
	}
	if len(seen) == 0 {
		return nil, false
	}
	for raw := range seen {
		folder := raw
		if bytes.IndexByte([]byte(raw), '\\') >= 0 {
			if json.Unmarshal([]byte(`"`+raw+`"`), &folder) != nil {
				return nil, false
			}
		}
		folders = append(folders, platform.FolderKey(folder))
	}
	return folders, true
}

type claudeScanState int

const (
	// claudeScanNone: the key is no key with a text value.
	claudeScanNone claudeScanState = iota
	claudeScanFound
	// claudeScanMore: buf ends before the value does.
	claudeScanMore
	// claudeScanBad: the value is too long to be a folder.
	claudeScanBad
)

// claudeScanValue reads the text value of a key whose name ends at from:
// optional spaces, a colon, optional spaces, then a JSON string. The value is
// returned as written, escapes and all, with where to look on from.
func claudeScanValue(buf []byte, from int) (value []byte, next int, state claudeScanState) {
	i := from
	skip := func() {
		for i < len(buf) && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
			i++
		}
	}
	skip()
	if i == len(buf) {
		return nil, i, claudeScanMore
	}
	if buf[i] != ':' {
		return nil, i, claudeScanNone
	}
	i++
	skip()
	if i == len(buf) {
		return nil, i, claudeScanMore
	}
	if buf[i] != '"' {
		return nil, i, claudeScanNone
	}
	start := i + 1
	for j := start; j < len(buf); j++ {
		switch buf[j] {
		case '\\':
			j++
		case '"':
			return buf[start:j], j + 1, claudeScanFound
		case '\n':
			// A JSON string holds no raw line end: this is no value.
			return nil, j, claudeScanNone
		}
		if j-start > claudeScanMaxValue {
			return nil, j, claudeScanBad
		}
	}
	return nil, len(buf), claudeScanMore
}

// claudeScanFiles scans the files, several at a time, and returns each
// one's folders in the order of paths, or a folder that is enough. The
// largest files come first, so that none is left to one processor at the end.
func claudeScanFiles(paths []string, enough func(folder string) bool) (folders [][]string, ok []bool) {
	folders, ok = make([][]string, len(paths)), make([]bool, len(paths))
	order := claudeLargestFirst(paths)
	claudeEach(len(paths), func(index int) {
		index = order[index]
		folders[index], ok[index] = claudeFileFolders(paths[index], enough)
	})
	return folders, ok
}

// claudeLargestFirst orders the files by size, the largest first.
func claudeLargestFirst(paths []string) []int {
	order, sizes := make([]int, len(paths)), make([]int64, len(paths))
	claudeEach(len(paths), func(index int) {
		order[index] = index
		if info, err := os.Lstat(paths[index]); err == nil {
			sizes[index] = info.Size()
		}
	})
	sort.SliceStable(order, func(i, j int) bool { return sizes[order[i]] > sizes[order[j]] })
	return order
}

// narrowClaudeFiles keeps the session files of every session one of whose
// files may hold work in the repository: a file whose scan finds a folder in
// it, or that the scan cannot place. A session's files are kept together,
// as ReadSessionRecords reads them together. Of the sub-session files it
// returns the ones whose scan places them outside the repository.
func narrowClaudeFiles(sessions, subs []string, inScope *scopeMemo) (kept []string, skipSub map[string]bool) {
	all := append(append([]string{}, sessions...), subs...)
	folders, ok := claudeScanFiles(all, inScope.scope.Holds)
	maybe := func(index int) bool {
		if !ok[index] {
			return true
		}
		for _, folder := range folders[index] {
			if inScope.holds(folder) {
				return true
			}
		}
		return false
	}
	wanted := map[string]bool{}
	for index, path := range sessions {
		if maybe(index) {
			wanted[strings.TrimSuffix(filepath.Base(path), ".jsonl")] = true
		}
	}
	for _, path := range sessions {
		if wanted[strings.TrimSuffix(filepath.Base(path), ".jsonl")] {
			kept = append(kept, path)
		}
	}
	skipSub = map[string]bool{}
	for index, path := range subs {
		if !maybe(len(sessions) + index) {
			skipSub[path] = true
		}
	}
	return kept, skipSub
}

// claudeEach runs do for 0..n-1 on as many goroutines as there are
// processors.
func claudeEach(n int, do func(index int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	var next sync.Mutex
	index := 0
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				next.Lock()
				mine := index
				index++
				next.Unlock()
				if mine >= n {
					return
				}
				do(mine)
			}
		}()
	}
	wg.Wait()
}
