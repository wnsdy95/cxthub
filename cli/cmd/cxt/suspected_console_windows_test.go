package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A person answers in a Windows console: cxt.exe runs in a pseudo console, as
// in Windows Terminal, and is typed to. The strings and the arrows of the
// listing are not ASCII, so what the console shows is looked at too.
func TestWindowsAPersonAnswersSuspectedInAConsole(t *testing.T) {
	program := filepath.Join(t.TempDir(), "cxt.exe")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	f := newSuspectedCmdFixture(t)
	t.Setenv("CXT_AUTO_UPDATE", "off")
	f.run("config", "segments.auto", "off")
	f.run("config", "secrets.suspected", "ask")
	released, masked, later := suspectedCmdValue("console released", 44), suspectedCmdValue("console masked", 44), suspectedCmdValue("console later", 44)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "first " + released},
		suspectedCmdRecord{"user", "w2", "p2", "02", "second " + masked},
		suspectedCmdRecord{"user", "w3", "p3", "03", "third " + later})
	f.run("push")

	console := startInConsole(t, program, "secrets", "suspected")
	const asked = "[Enter] Later"
	console.waitFor(asked, 1)
	console.typed("n\r")
	console.waitFor(asked, 2)
	// Anything that is no choice is asked again.
	console.typed("yes\r")
	console.waitFor(asked, 3)
	console.typed("M\r")
	console.waitFor(asked, 4)
	console.typed("\r")
	shown := console.end()
	for _, want := range []string{"suspected secret (S-", "…", "Not a secret"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the console does not show %q:\n%q", want, shown)
		}
	}
	for _, value := range []string{released, masked, later} {
		if strings.Contains(shown, value) {
			t.Error("the console shows a value")
		}
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]domain.SuspectedAnswer{}
	for _, question := range state.Questions {
		for _, held := range question.Strings {
			answers[held.HMAC] = held.Answer
		}
	}
	if len(answers) != 3 || answers[state.Of(released)] != domain.SuspectedNotSecret || answers[state.Of(masked)] != domain.SuspectedMaskHere || answers[state.Of(later)] != "" {
		t.Fatalf("answers: %v", answers)
	}
	f.run("push")
	if out := f.document("work"); !strings.Contains(out, released) || strings.Contains(out, masked) || strings.Contains(out, later) {
		t.Error("what is uploaded does not follow the answers")
	}

	// The same console, but a coding agent started the command: no question.
	t.Setenv("CODEX_THREAD_ID", "0a0a0a0a-0000-7000-8000-000000000001")
	if shown := startInConsole(t, program, "secrets", "suspected").end(); strings.Contains(shown, asked) || !strings.Contains(shown, "request_user_input") {
		t.Errorf("an agent is asked in the person's place:\n%q", shown)
	}
}

// testConsole is a program in a pseudo console.
type testConsole struct {
	t       *testing.T
	handle  uintptr
	process syscall.Handle
	in, out *os.File
	mu      sync.Mutex
	shown   bytes.Buffer
	read    chan struct{}
}

var (
	testKernel32          = syscall.NewLazyDLL("kernel32.dll")
	createPseudoConsole   = testKernel32.NewProc("CreatePseudoConsole")
	closePseudoConsole    = testKernel32.NewProc("ClosePseudoConsole")
	initAttributeList     = testKernel32.NewProc("InitializeProcThreadAttributeList")
	updateThreadAttribute = testKernel32.NewProc("UpdateProcThreadAttribute")
)

func startInConsole(t *testing.T, program string, args ...string) *testConsole {
	t.Helper()
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &testConsole{t: t, in: inWrite, out: outRead, read: make(chan struct{})}
	// A COORD of 250 columns and 60 rows, in one word.
	if result, _, _ := createPseudoConsole.Call(uintptr(60<<16|250), inRead.Fd(), outWrite.Fd(), 0, uintptr(unsafe.Pointer(&c.handle))); result != 0 {
		t.Fatalf("CreatePseudoConsole: %#x", result)
	}
	inRead.Close()
	outWrite.Close()
	go func() {
		defer close(c.read)
		buffer := make([]byte, 4096)
		for {
			n, err := outRead.Read(buffer)
			c.mu.Lock()
			c.shown.Write(buffer[:n])
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	const pseudoConsoleAttribute, extendedStartupInfo = 0x00020016, 0x00080000
	var size uintptr
	initAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	list := make([]byte, size)
	if ok, _, err := initAttributeList.Call(uintptr(unsafe.Pointer(&list[0])), 1, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		t.Fatal(err)
	}
	if ok, _, err := updateThreadAttribute.Call(uintptr(unsafe.Pointer(&list[0])), 0, pseudoConsoleAttribute, c.handle, unsafe.Sizeof(c.handle), 0, 0); ok == 0 {
		t.Fatal(err)
	}
	startup := struct {
		syscall.StartupInfo
		attributes *byte
	}{attributes: &list[0]}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// Without it the program takes the test's own redirected output.
	startup.Flags = syscall.STARTF_USESTDHANDLES
	command := syscall.EscapeArg(program)
	for _, arg := range args {
		command += " " + syscall.EscapeArg(arg)
	}
	line, err := syscall.UTF16PtrFromString(command)
	if err != nil {
		t.Fatal(err)
	}
	var info syscall.ProcessInformation
	if err := syscall.CreateProcess(nil, line, nil, nil, false, extendedStartupInfo, nil, nil, &startup.StartupInfo, &info); err != nil {
		t.Fatal(err)
	}
	syscall.CloseHandle(info.Thread)
	c.process = info.Process
	return c
}

func (c *testConsole) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.shown.String()
}

// waitFor waits until text was shown times times.
func (c *testConsole) waitFor(text string, times int) {
	c.t.Helper()
	for until := time.Now().Add(time.Minute); strings.Count(c.text(), text) < times; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			shown := c.text()
			syscall.TerminateProcess(c.process, 1)
			c.t.Fatalf("%q is not shown %d times:\n%q", text, times, shown)
		}
	}
}

func (c *testConsole) typed(text string) {
	c.t.Helper()
	if _, err := fmt.Fprint(c.in, text); err != nil {
		c.t.Fatal(err)
	}
}

// end waits for the program and returns all the console showed.
func (c *testConsole) end() string {
	c.t.Helper()
	defer syscall.CloseHandle(c.process)
	if event, err := syscall.WaitForSingleObject(c.process, 60_000); err != nil || event != syscall.WAIT_OBJECT_0 {
		syscall.TerminateProcess(c.process, 1)
		c.t.Fatalf("cxt does not end (%v, %v):\n%q", event, err, c.text())
	}
	var code uint32
	if err := syscall.GetExitCodeProcess(c.process, &code); err != nil || code != 0 {
		c.t.Errorf("exit code %d, %v", code, err)
	}
	// Closing the console writes what is left, so it is read until its end.
	closePseudoConsole.Call(c.handle)
	c.in.Close()
	<-c.read
	c.out.Close()
	return c.text()
}
