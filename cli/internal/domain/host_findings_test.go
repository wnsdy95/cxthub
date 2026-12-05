package domain

import (
	"strings"
	"testing"
)

func TestHostFindings(t *testing.T) {
	if got := HostFindings(HostFacts{SQLiteInstall: "winget install SQLite.SQLite"}); len(got) != 0 {
		t.Fatalf("findings of a plain folder = %+v", got)
	}
	got := HostFindings(HostFacts{HooksInWorktree: "tools/hooks", CRLFHooks: []string{"pre-push"}, OneDrive: `C:\Users\me\OneDrive`, WSLShared: true})
	codes := []string{}
	for _, finding := range got {
		codes = append(codes, finding.Code)
	}
	if strings.Join(codes, ",") != "hooks-in-worktree,onedrive-folder,wsl-shared-clone" {
		t.Fatalf("codes = %v", codes)
	}
	if !got[0].Problem || !strings.Contains(got[0].Fix, "cxt setup") || !strings.Contains(got[0].Fix, "tools/hooks/* text eol=lf") || !got[1].Problem || got[2].Problem {
		t.Fatalf("findings = %+v", got)
	}
	if warning := HostFindings(HostFacts{HooksInWorktree: "tools/hooks"}); len(warning) != 1 || warning[0].Problem {
		t.Fatalf("a tracked hooks folder without CRLF = %+v", warning)
	}
	if crlf := HostFindings(HostFacts{CRLFHooks: []string{"post-commit", "pre-push"}}); len(crlf) != 1 || crlf[0].Code != "hooks-crlf" || crlf[0].Fix != "cxt setup" {
		t.Fatalf("CRLF scripts outside the worktree = %+v", crlf)
	}
}

func TestDiagnosisNamesTheSQLiteInstallOfThisComputer(t *testing.T) {
	unread := SegmentReport{Unread: []UnreadSessionRecord{{Provider: ProviderCodex, Source: "state_5.sqlite", Reason: "the sqlite3 program is not installed, so the thread database was not read"}}}
	fixOf := func(host *HostFacts) (string, []string) {
		diagnosis := DiagnoseSegments(SegmentDiagnosisInput{SetUp: true, AutoOn: true, Report: unread, Host: host})
		for _, finding := range diagnosis.Findings {
			if finding.Code == "unread-records" {
				return finding.Fix, diagnosis.Checked
			}
		}
		t.Fatal("no unread-records finding")
		return "", nil
	}
	fix, checked := fixOf(nil)
	if fix != "install the sqlite3 program" || strings.Contains(strings.Join(checked, ","), "host") {
		t.Fatalf("without host facts: fix %q, checked %v", fix, checked)
	}
	fix, checked = fixOf(&HostFacts{SQLiteInstall: "winget install SQLite.SQLite"})
	if fix != "winget install SQLite.SQLite" || !strings.Contains(strings.Join(checked, ","), "host") {
		t.Fatalf("on Windows: fix %q, checked %v", fix, checked)
	}
}
