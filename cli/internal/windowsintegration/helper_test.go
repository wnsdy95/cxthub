//go:build windowsintegration

package windowsintegration

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
)

// TestMain lets the test binary be the other process of a test, as
// CXT_WININT_HELPER says. The helper reads commands from its standard input,
// one a line, and answers each on its standard output when it is done:
//   - "lock <path>": open path and take an exclusive lock of it;
//   - "hold <path>": open path with os.Open, which keeps other processes
//     from renaming or removing it on Windows;
//   - "close": close what it opened, which releases a lock;
//   - "rename <old> <new>": rename old to new with os.Rename.
//
// It exits when its standard input ends.
func TestMain(m *testing.M) {
	if os.Getenv("CXT_WININT_HELPER") != "1" {
		os.Exit(m.Run())
	}
	var held *os.File
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		fields := strings.Fields(in.Text())
		var err error
		switch {
		case len(fields) == 2 && fields[0] == "lock":
			held, err = platform.OpenNoFollow(fields[1], os.O_CREATE|os.O_RDWR, 0o600)
			if err == nil {
				var busy bool
				busy, err = platform.TryLock(held, platform.Exclusive)
				if err == nil && busy {
					err = fmt.Errorf("the lock is busy")
				}
			}
		case len(fields) == 2 && fields[0] == "hold":
			held, err = os.Open(fields[1])
		case len(fields) == 1 && fields[0] == "close":
			if held != nil {
				err = held.Close()
				held = nil
			}
		case len(fields) == 3 && fields[0] == "rename":
			err = os.Rename(fields[1], fields[2])
		default:
			err = fmt.Errorf("unknown command %q", in.Text())
		}
		if err != nil {
			fmt.Println("error", err)
			continue
		}
		fmt.Println("done")
	}
	os.Exit(0)
}

// helper is the other process of a test.
type helper struct {
	t     *testing.T
	cmd   *exec.Cmd
	in    *os.File
	out   *bufio.Scanner
	ended bool
}

// startHelper starts the test binary as the other process. It is stopped
// when the test ends.
func startHelper(t *testing.T) *helper {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "CXT_WININT_HELPER=1")
	cmd.Stderr = os.Stderr
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = inRead
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = inRead.Close()
	h := &helper{t: t, cmd: cmd, in: inWrite, out: bufio.NewScanner(stdout)}
	t.Cleanup(func() {
		if !h.ended {
			_ = h.in.Close()
			_ = h.cmd.Process.Kill()
			_ = h.cmd.Wait()
		}
	})
	return h
}

// do sends one command and fails the test unless the helper did it. It
// calls t.Fatal, so only the test's own goroutine may call it; another one
// calls send.
func (h *helper) do(command string) {
	h.t.Helper()
	if err := h.send(command); err != nil {
		h.t.Fatal(err)
	}
}

// send sends one command and says whether the helper did it, within ten
// seconds.
func (h *helper) send(command string) error {
	if _, err := fmt.Fprintln(h.in, command); err != nil {
		return err
	}
	answer := make(chan string, 1)
	go func() {
		if h.out.Scan() {
			answer <- h.out.Text()
		} else {
			answer <- "the helper ended"
		}
	}()
	select {
	case got := <-answer:
		if got != "done" {
			return fmt.Errorf("helper %q: %s", command, got)
		}
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("helper %q: no answer", command)
	}
}

// kill ends the helper at once, as a crash would, and waits for it.
func (h *helper) kill() {
	h.t.Helper()
	h.ended = true
	// Killed while it waits for its next command, before its input closes:
	// a helper whose input closes ends by itself, and TerminateProcess of a
	// process that has ended fails with "Access is denied".
	if err := h.cmd.Process.Kill(); err != nil {
		h.t.Fatal(err)
	}
	_ = h.in.Close()
	_ = h.cmd.Wait()
}
