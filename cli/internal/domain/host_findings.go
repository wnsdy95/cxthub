package domain

import (
	"fmt"
	"strings"
)

// HostFacts is what this computer says about the folder a repository is in
// and the programs cxt needs there, where that can stop cxt from working.
// It is read on Windows, and for a clone under /mnt/<drive> in WSL; nil
// elsewhere.
type HostFacts struct {
	// HooksInWorktree is the folder Git runs the hooks from when it is inside
	// the worktree (a core.hooksPath that the repository tracks), so that Git
	// checks the scripts out like any file; empty otherwise.
	HooksInWorktree string
	// CRLFHooks names cxt's hook scripts there that hold a carriage return.
	CRLFHooks []string
	// OneDrive is the OneDrive folder that holds the repository; empty when
	// none does.
	OneDrive string
	// WSLShared says the clone is in a folder that both Windows and WSL use:
	// a WSL folder opened from Windows (\\wsl$, \\wsl.localhost), or a
	// Windows drive opened from WSL (/mnt/<drive>).
	WSLShared bool
	// SQLiteInstall is the command that installs the sqlite3 program here,
	// for a finding about Codex records that could not be read without it;
	// empty for the general advice.
	SQLiteInstall string
}

// HostFindings says what in facts stops cxt, or may, each with what to do.
func HostFindings(facts HostFacts) []SegmentFinding {
	var out []SegmentFinding
	if facts.HooksInWorktree != "" {
		finding := SegmentFinding{Code: "hooks-in-worktree", What: "the Git hooks run from " + facts.HooksInWorktree + ", a folder inside the worktree, so Git checks the hook scripts out like any file",
			Why: "with core.autocrlf=true, which Git for Windows sets by default, Git writes them with CRLF line endings, and sh then fails on every line of a hook, which stops every push",
			Fix: "keep the folder's scripts at LF: a .gitattributes line `" + strings.TrimSuffix(facts.HooksInWorktree, "/") + "/* text eol=lf`, or a core.hooksPath outside the worktree"}
		if len(facts.CRLFHooks) > 0 {
			finding.Problem = true
			finding.What += fmt.Sprintf("; %s of cxt's scripts there hold CRLF line endings now (%s)", countWord(len(facts.CRLFHooks)), strings.Join(facts.CRLFHooks, ", "))
			finding.Fix = "cxt setup writes cxt's scripts again with LF; then " + finding.Fix
		}
		out = append(out, finding)
	} else if len(facts.CRLFHooks) > 0 {
		out = append(out, SegmentFinding{Code: "hooks-crlf", Problem: true, What: "cxt's hook scripts " + strings.Join(facts.CRLFHooks, ", ") + " hold CRLF line endings",
			Why: "sh fails on every line of such a script, which stops every push", Fix: "cxt setup"})
	}
	if facts.OneDrive != "" {
		out = append(out, SegmentFinding{Code: "onedrive-folder", Problem: true, What: "the repository is in the OneDrive folder " + facts.OneDrive,
			Why: "repositories in OneDrive-synced folders are not supported yet: a file OneDrive keeps only online is not a regular file to cxt, and is not read",
			Fix: "clone the repository into a folder OneDrive does not sync"})
	}
	if facts.WSLShared {
		out = append(out, SegmentFinding{Code: "wsl-shared-clone", What: "this clone is in a folder both Windows and WSL open",
			Why: "cxt on Windows and cxt in WSL do not see each other's locks, so two collectors may run on the clone at once if both use it",
			Fix: "use the clone from one side only, or keep a clone on each side"})
	}
	return out
}

func countWord(n int) string {
	if n == 1 {
		return "one"
	}
	return fmt.Sprint(n)
}
