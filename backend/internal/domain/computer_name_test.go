package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

// The uploader is always told its computers' names; any other reader only
// while the uploader shows them, and a hidden computer otherwise: stable, the
// same for one computer, different for two, and not computable without the
// account's key.
func TestComputerNamesAsEachReaderIsToldThem(t *testing.T) {
	key := []byte("key-of-member-a-")
	settings := map[string]ComputerNameSetting{"member-a": {Key: key}}
	alex := "Alex-Kims-MacBook-Pro"
	for _, reader := range []string{"", "member-b"} {
		names := ComputerNames{Reader: reader, Settings: settings}
		got := names.Label("member-a", alex)
		if got == alex || !IsHiddenComputer(got) || got != HiddenComputer(key, alex, 0) || names.Shows("member-a") {
			t.Fatalf("reader %q is told %q", reader, got)
		}
		if again := names.Label("member-a", alex); again != got {
			t.Fatalf("a hidden computer is not stable: %q %q", got, again)
		}
		if other := names.Label("member-a", "build-box"); other == got || !IsHiddenComputer(other) {
			t.Fatalf("two computers are not told apart: %q %q", got, other)
		}
		if names.Label("member-a", "") != "" || names.Label("member-x", alex) != "" {
			t.Fatal("no name, or an account the server does not know, is told a computer")
		}
		if back, ok := names.Resolve("member-a", got, []string{"build-box", alex}); !ok || back != alex {
			t.Fatalf("a hidden computer is not mapped back: %q %v", back, ok)
		}
		if _, ok := names.Resolve("member-a", HiddenComputer([]byte("another-key-...."), alex, 0), []string{alex}); ok {
			t.Fatal("a hidden computer made with another key is mapped back")
		}
	}
	// A hidden computer is not a plain hash of the name: without the key it
	// cannot be made from a guessed name.
	if HiddenComputer([]byte("another-key-...."), alex, 0) == HiddenComputer(key, alex, 0) || HiddenComputer(nil, alex, 0) != "" {
		t.Fatal("the hidden computer does not depend on the key")
	}
	own := ComputerNames{Reader: "member-a", Settings: settings}
	if own.Label("member-a", alex) != alex || !own.Shows("member-a") {
		t.Fatal("the uploader is not told its own computer's name")
	}
	settings["member-a"] = ComputerNameSetting{Shown: true, Key: key}
	if got := (ComputerNames{Reader: "member-b", Settings: settings}).Label("member-a", alex); got != alex {
		t.Fatalf("a shown name is hidden: %q", got)
	}
	// A numbered computer carries its number, and is still mapped back.
	settings["member-a"] = ComputerNameSetting{Key: key, Numbers: map[string]int{ComputerDigest(key, "build-box"): 2}}
	numbered := ComputerNames{Reader: "member-b", Settings: settings}
	if got := numbered.Label("member-a", "build-box"); got != "computer-2-"+ComputerDigest(key, "build-box") || !IsHiddenComputer(got) || !numbered.Numbered("member-a", "build-box") || numbered.Numbered("member-a", alex) {
		t.Fatalf("numbered computer %q", got)
	}
	if back, ok := numbered.Resolve("member-a", numbered.Label("member-a", "build-box"), []string{alex, "build-box"}); !ok || back != "build-box" {
		t.Fatalf("a numbered hidden computer is not mapped back: %q", back)
	}
	if IsHiddenComputer("computer-0-"+ComputerDigest(key, alex)) || IsHiddenComputer("computer-XYZ") || IsHiddenComputer("laptop") || IsHiddenComputer(HiddenComputer(key, alex, 0)+"0") {
		t.Fatal("hidden computer form")
	}
}

// Another reader of a session is told the label it is given in place of the
// machine label, and the computer where each shown part was worked only when
// the uploader shows its computers' names.
func TestAnotherReaderIsToldTheSessionsComputerOnlyWhenShown(t *testing.T) {
	body := anchoredOriginBody()
	body.Machine = "Alex-Kims-MacBook-Pro"
	session := AnchoredSession{Provider: ProviderClaude, SessionID: "s1", Uploader: "member-a", Body: body}
	open := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 5}}
	view, ok := session.OpenView(open)
	summary, listed := session.OpenSummary(open)
	if !ok || !listed {
		t.Fatal("nothing is open")
	}
	hidden := HiddenComputer([]byte("key-of-member-a-"), body.Machine, 0)
	for name, encoded := range map[string]any{
		"view":    session.ShowComputer(view, hidden, false),
		"summary": session.ShowComputerInSummary(summary, hidden, false),
	} {
		raw, _ := json.Marshal(encoded)
		if strings.Contains(string(raw), "Alex") || strings.Contains(string(raw), "workstation") || !strings.Contains(string(raw), `"machine":"`+hidden+`"`) {
			t.Fatalf("hidden %s: %s", name, raw)
		}
	}
	shown := session.ShowComputer(view, body.Machine, true)
	if shown.Body.Machine != body.Machine || shown.Body.Segments[1].Origin.Computer != "workstation" || shown.Body.Uncommitted.Origin.Computer != "workstation" ||
		shown.Body.Segments[0].Origin.Computer != "" {
		t.Fatalf("shown view: %+v", shown.Body)
	}
	if view.Body.Segments[1].Origin.Computer != "" || view.Body.Uncommitted.Origin.Computer != "" {
		t.Fatal("ShowComputer changed the view it was given")
	}
	listedShown := session.ShowComputerInSummary(summary, body.Machine, true)
	if listedShown.Machine != body.Machine || listedShown.Commits[1].Origin.Computer != "workstation" || listedShown.Uncommitted.Origin.Computer != "workstation" {
		t.Fatalf("shown summary: %+v", listedShown)
	}
	if summary.Commits[1].Origin.Computer != "" {
		t.Fatal("ShowComputerInSummary changed the summary it was given")
	}
}
