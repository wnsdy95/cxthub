package sessionrecords

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// A session file can be hundreds of megabytes, and most of the time a read of
// it takes goes into decoding its lines. What a line says does not depend on
// the lines before it (parseClaudeLine, peekClaudeLine), so the count of
// suspected secrets decodes the lines of a file several at a time and puts
// them together in their order, as a read of one line after another does.

// claudeWindow is how much of a file is decoded before it is put together.
const claudeWindow = 32 << 20

// claudeRunBytes is about how much one worker decodes at a time.
const claudeRunBytes = 256 << 10

var claudeWindowBuffers sync.Pool

// claudeWindows reads a file from where it stands in windows of whole lines
// of about size bytes, each a fresh slice of lines. The end of the file after
// its last newline is still being written and is not passed on.
// keeps says that window keeps the lines; the memory is used again when not.
// The buffer it reads into is taken from one it used before.
func claudeWindows(file io.Reader, size int, keeps bool, window func(lines [][]byte) error) error {
	var rest, buf []byte
	if !keeps {
		if pooled, ok := claudeWindowBuffers.Get().(*[]byte); ok {
			buf = *pooled
		}
		defer func() {
			if cap(buf) <= 2*claudeWindow {
				claudeWindowBuffers.Put(&buf)
			}
		}()
	}
	for {
		if need := len(rest) + size; keeps || cap(buf) < need {
			held := rest
			buf = make([]byte, need)
			copy(buf, held)
		} else {
			// rest is the end of buf, so copy moves it to the front.
			buf = buf[:need]
			copy(buf, rest)
		}
		n, err := io.ReadFull(file, buf[len(rest):])
		buf = buf[:len(rest)+n]
		end := err == io.EOF || err == io.ErrUnexpectedEOF
		if err != nil && !end {
			// What was read before the failure is passed on, as a read line
			// by line passes it on.
			if last := bytes.LastIndexByte(buf, '\n'); last >= 0 {
				if failed := window(claudeLinesOf(buf[:last+1])); failed != nil {
					return failed
				}
			}
			return err
		}
		last := bytes.LastIndexByte(buf, '\n')
		if last >= 0 {
			if err := window(claudeLinesOf(buf[:last+1])); err != nil {
				return err
			}
		}
		if end {
			return nil
		}
		// A line longer than the window grows it until its end is read.
		rest = buf[last+1:]
		size = max(size, len(rest))
	}
}

// claudeLinesOf cuts whole lines, each with its newline.
func claudeLinesOf(text []byte) [][]byte {
	lines := make([][]byte, 0, bytes.Count(text, []byte{'\n'}))
	for len(text) > 0 {
		end := bytes.IndexByte(text, '\n') + 1
		lines = append(lines, text[:end:end])
		text = text[end:]
	}
	return lines
}

// claudeEachLine runs do for every line, neighbours together, on as many
// goroutines as there are processors.
func claudeEachLine(lines [][]byte, do func(index int)) {
	var runs [][2]int
	first, held := 0, 0
	for index, line := range lines {
		held += len(line)
		if held >= claudeRunBytes || index == len(lines)-1 {
			runs = append(runs, [2]int{first, index + 1})
			first, held = index+1, 0
		}
	}
	claudeEach(len(runs), func(run int) {
		for index := runs[run][0]; index < runs[run][1]; index++ {
			do(index)
		}
	})
}

// ClaudeLineIndex remembers, for one run and in memory alone, what each line
// of the session files the record reader decoded is to the content reader, so
// that the content reader need not decode them once more to find the records.
type ClaudeLineIndex struct {
	mu    sync.Mutex
	files map[string]claudeIndexedFile
	// look, when set, is what is looked for in the lines as they are read,
	// and root the repository it is looked for as (LookAs).
	look *claudeLook
	root string
}

// NewClaudeLineIndex creates an empty index.
func NewClaudeLineIndex() *ClaudeLineIndex {
	return &ClaudeLineIndex{files: map[string]claudeIndexedFile{}}
}

// claudeIndexedFile is a file as it was when it was read: the length and the
// kind of each of its whole lines.
type claudeIndexedFile struct {
	stamp sourceStamp
	size  int64
	sizes []int
	peeks []claudePeek
	// looks is what was found in each line, when the index looks.
	looks []claudeLooked
}

// of returns what is remembered of a file that is as it was.
func (x *ClaudeLineIndex) of(path string) (claudeIndexedFile, bool) {
	if x == nil {
		return claudeIndexedFile{}, false
	}
	x.mu.Lock()
	file, known := x.files[path]
	x.mu.Unlock()
	if !known {
		return claudeIndexedFile{}, false
	}
	now, ok := stampOf(path)
	return file, ok && now == file.stamp
}

// claudeReadBytes is how much of a file one read takes.
const claudeReadBytes = 8 << 20

// lines reads the lines of the file, several ranges at a time. ok is false
// when they are not all there as they were.
func (f claudeIndexedFile) lines(path string) (lines [][]byte, ok bool) {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	text := make([]byte, f.size)
	reads := int((f.size + claudeReadBytes - 1) / claudeReadBytes)
	errs := make([]error, reads)
	claudeEach(reads, func(index int) {
		from := int64(index) * claudeReadBytes
		_, errs[index] = io.ReadFull(io.NewSectionReader(file, from, claudeReadBytes), text[from:min(f.size, from+claudeReadBytes)])
	})
	for _, err := range errs {
		if err != nil {
			return nil, false
		}
	}
	lines = make([][]byte, len(f.sizes))
	at := 0
	for index, size := range f.sizes {
		lines[index] = text[at : at+size : at+size]
		at += size
		if lines[index][size-1] != '\n' {
			return nil, false
		}
	}
	return lines, true
}

// readClaudeFileAtOnce is readClaudeFile with the lines decoded several at a
// time. It keeps no place to go on from: nothing it read is cached.
// What its lines are is remembered in index, when there is one.
func readClaudeFileAtOnce(path string, wanted map[string]struct{}, index *ClaudeLineIndex) claudeFile {
	return readClaudeFileInWindows(path, wanted, index, claudeWindow)
}

func readClaudeFileInWindows(path string, wanted map[string]struct{}, remember *ClaudeLineIndex, size int) claudeFile {
	before, stamped := stampOf(path)
	indexed := claudeIndexedFile{stamp: before}
	out := claudeFile{path: path, calls: map[string]string{}, runs: map[string]claudeRun{}}
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		out.openErr = err
		return out
	}
	defer file.Close()
	fold := newClaudeFold(out, wanted, false)
	// What a command printed is searched for commits once the lines are put
	// together: only then is it known which results are a command's.
	type output struct {
		content       json.RawMessage
		item, command int
	}
	var outputs []output
	fold.later = func(content json.RawMessage, item, command int) {
		outputs = append(outputs, output{content, item, command})
	}
	var look *claudeLook
	if remember != nil {
		look = remember.look
	}
	number := 0
	err = claudeWindows(file, size, false, func(lines [][]byte) error {
		parsed := make([]claudeParsedLine, len(lines))
		claudeEachLine(lines, func(index int) { parsed[index] = readClaudeLine(lines[index], look) })
		for index := range parsed {
			number++
			fold.take(number, parsed[index])
			if remember != nil {
				indexed.size += int64(len(lines[index]))
				indexed.sizes = append(indexed.sizes, len(lines[index]))
				indexed.peeks = append(indexed.peeks, parsed[index].peek)
				if look != nil {
					indexed.looks = append(indexed.looks, parsed[index].looked)
				}
			}
		}
		tokens := make([][]string, len(outputs))
		claudeEach(len(outputs), func(index int) { tokens[index] = claudeResultTokens(outputs[index].content) })
		for index, each := range outputs {
			fold.out.items[each.item].Commands[each.command].Tokens = tokens[index]
		}
		outputs = outputs[:0]
		return nil
	})
	if err != nil {
		fold.out.readErr = err
	} else if after, ok := stampOf(path); remember != nil && stamped && ok && after == before {
		// A file that changed while it was read is not remembered.
		remember.mu.Lock()
		remember.files[path] = indexed
		remember.mu.Unlock()
	}
	return fold.file()
}
