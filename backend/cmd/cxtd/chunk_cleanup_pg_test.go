//go:build postgres && !windows

package main

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The API that runs its own workers reads CXT_CHUNK_CLEANUP once and hands that
// mode to the chunk cleanup it starts; the worker says at start which mode it
// got. Unset is report. A serve that handed the worker any other mode, such as
// delete when nothing is set, fails here.
func TestServerLifecyclePGProcessHandsTheChunkCleanupItsMode(test *testing.T) {
	fixture := newServerLifecyclePGFixture(test)
	lines := map[string]string{
		"report": "chunk cleanup reports only (CXT_CHUNK_CLEANUP=report): ",
		"delete": "chunk cleanup deletes (CXT_CHUNK_CLEANUP=delete): ",
		"off":    "chunk cleanup is off (CXT_CHUNK_CLEANUP=off): ",
	}
	for _, setting := range []struct {
		name        string
		environment []string
		want        string
	}{
		{name: "unset", want: "report"},
		{name: "empty", environment: []string{"CXT_CHUNK_CLEANUP="}, want: "report"},
		{name: "delete", environment: []string{"CXT_CHUNK_CLEANUP=delete"}, want: "delete"},
		{name: "off", environment: []string{"CXT_CHUNK_CLEANUP=off"}, want: "off"},
	} {
		test.Run(setting.name, func(test *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				test.Fatal(err)
			}
			address := listener.Addr().String()
			if err := listener.Close(); err != nil {
				test.Fatal(err)
			}
			child := startServerLifecycleProcess(test, fixture, address, "sigterm", setting.environment...)
			started := func() string {
				output, err := os.ReadFile(child.logPath)
				if err != nil {
					test.Fatal(err)
				}
				for mode, line := range lines {
					if strings.Contains(string(output), line) {
						return mode
					}
				}
				return ""
			}
			child.await(test, time.Minute, "chunk cleanup start line", func() bool { return started() != "" })
			if got := started(); got != setting.want {
				test.Fatalf("serve started the chunk cleanup in %s mode, want %s", got, setting.want)
			}
			if err := child.command.Process.Signal(syscall.SIGTERM); err != nil {
				test.Fatal(err)
			}
			child.awaitReturned(test, "sigterm", 15*time.Second)
			child.finish(test)
			output, err := os.ReadFile(child.logPath)
			if err != nil {
				test.Fatal(err)
			}
			// One start line, for the mode it was given, and no other.
			for mode, line := range lines {
				want := 0
				if mode == setting.want {
					want = 1
				}
				if count := strings.Count(string(output), line); count != want {
					test.Fatalf("%q logged %d times, want %d:\n%s", line, count, want, output)
				}
			}
		})
	}
}
