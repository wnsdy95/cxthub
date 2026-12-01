package domain

import (
	"reflect"
	"strings"
	"testing"
)

// All commands below are synthetic.

func TestRecordedCommandReadsWhereItsTextRan(t *testing.T) {
	commit := func(folder, subject string) CommandCommit {
		return CommandCommit{Folder: folder, Verb: "commit", Subject: subject}
	}
	// A commit in a folder the text does not name keeps its message.
	unnamed := []CommandCommit{commit("", "x")}
	for _, tc := range []struct {
		name    string
		folder  string
		text    string
		moved   bool
		folders []string
		commits []CommandCommit
	}{
		{"a commit where the tool recorded it", "/work/app", "git commit -q -m 'fix: one'", false, nil,
			[]CommandCommit{commit("/work/app", "fix: one")}},
		{"a message from a here-document in a substitution", "/work/app",
			"git commit -m \"$(cat <<'EOF'\nfix: one (it's done)\n\nThe body.\nEOF\n)\" && cd /work/app-feature",
			true, []string{"/work/app"}, []CommandCommit{commit("/work/app", "fix: one (it's done)")}},
		{"a message file the text wrote", "/work/app",
			"P=/tmp/s; cat > $P/msg.txt <<'EOF'\nfix: from the file\n\nThe body.\nEOF\ncd /work/app-feature && git commit -q -F $P/msg.txt && git commit -q -F ../app/notes",
			true, []string{"/work/app", "/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "fix: from the file"), commit("/work/app-feature", "")}},
		{"a message file written again", "/work/app",
			"cat <<'EOF' > msg\nfix: first\nEOF\necho more >> msg; git commit -F msg",
			false, nil, []CommandCommit{commit("/work/app", "")}},
		{"a relative message file after git -C", "/work/app",
			"cat > /work/app-feature/m <<'EOF'\nfix: there\nEOF\ngit -C ../app-feature commit -F m",
			true, []string{"/work/app", "/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "fix: there")}},
		{"the home folder when it is known", "/work/app", "cd ~/app-feature && git commit -m x && cd && git commit -m y",
			true, []string{"/home/me/app-feature", "/home/me"}, []CommandCommit{commit("/home/me/app-feature", "x"), commit("/home/me", "y")}},
		{"a repository the text made", "/work/app",
			"git commit -m a; mkdir -p /tmp/v && cd /tmp/v && git init -q && git commit -m b; cd /work/app && git commit -m c",
			true, []string{"/work/app", "/tmp/v"}, []CommandCommit{commit("/work/app", "a"), commit("/work/app", "c")}},
		{"a clone the text made", "/work/app",
			"cd /tmp && git clone -q --depth 1 https://example.test/o/repo.git && cd repo && git commit -m b && git clone /work/app copy && git -C copy commit -m c && git -C /work/app commit -m d",
			true, []string{"/tmp", "/tmp/repo", "/tmp/repo/copy", "/work/app"}, []CommandCommit{commit("/work/app", "d")}},
		{"a repository made where the text does not say", "/work/app",
			"cd \"$(mktemp -d)\" && git init -q && git commit -m b; git -C /work/app commit -m c",
			true, []string{"/work/app"}, nil},
		{"a leading cd and a message on standard input", "/work/app",
			"cd /work/app-feature && git add -A && git commit -q -F - <<'EOF'\nfix: one\n\nThe body.\nEOF",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "fix: one")}},
		{"cd then ;", "/work/app", "cd /work/app-feature; git commit -qm 'fix: one'",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "fix: one")}},
		{"a relative cd and a message file", "/work/app/pkg", "cd ../../app-feature && git commit -q -F msg.txt",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "")}},
		{"a variable set to a literal", "/work/app", "WT=/work/app-feature; cd $WT && git commit -q -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"a variable built from another", "/work/app", "S=/work; WT=\"$S/app-feature\"\ngit -C ${WT} commit -q -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"export", "/work/app", "export WT=/work/app-feature && cd \"$WT\" && git commit -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"git -C relative to the folder", "/work/app", "git -C ../app-feature commit -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"git -C after cd", "/work/app", "cd /work && git -c user.name=x -C app-feature commit -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"a substitution is not read", "/work/app", "cd $(git rev-parse --show-toplevel)/../x && git commit -m x", true, nil, unnamed},
		{"a variable the text did not set", "/work/app", "cd $WT && git commit -m x", true, nil, unnamed},
		{"a variable set again from a substitution", "/work/app", "WT=/work/app-feature; WT=$(mktemp -d); cd $WT && git commit -m x", true, nil, unnamed},
		{"a tilde without the home folder", "/work/app", "cd ~/app && git commit -m x", true, nil, unnamed},
		{"a pattern", "/work/app", "cd /work/app-*/ && git commit -m x", true, nil, unnamed},
		{"a special parameter", "/work/app", "cd /tmp/try.$$ && git commit -m x", true, nil, unnamed},
		{"cd - to a folder the text did not name", "/work/app", "cd - && git commit -m x", true, nil, unnamed},
		{"a cd only some runs make", "/work/app", "test -d /work/app-feature && cd /work/app-feature; git commit -m x",
			true, []string{"/work/app"}, unnamed},
		{"what follows a cd in the same && list", "/work/app", "make && cd /work/app-feature && git commit -m x",
			true, []string{"/work/app", "/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"cd or exit", "/work/app", "cd /work/app-feature || exit 1; git commit -m x",
			true, []string{"/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"cd or cd", "/work/app", "cd /work/a || cd /work/b; git commit -m x", true, nil, unnamed},
		{"cd in an if", "/work/app", "if true; then cd /work/app-feature; fi; git commit -m x", true, []string{"/work/app"}, unnamed},
		{"cd in a case", "/work/app", "case $x in a) cd /work/a;; esac; git commit -m x", true, nil, unnamed},
		{"a function that changes folder", "/work/app", "f() { cd /work/app-feature; }; f; git commit -m x", true, []string{"/work/app"}, unnamed},
		{"a function defined but not called", "/work/app", "f() {\n  cd /work/app-feature && git commit -m y\n}\ngit commit -m x",
			false, nil, []CommandCommit{commit("/work/app", "x")}},
		{"a function defined with the keyword over several lines", "/work/app", "function go_wt {\n  cd /tmp/w1\n  if true; then { cd /tmp/w2; }; fi\n}\ngit commit -q -m x; go_wt; git commit -m x",
			true, []string{"/work/app"}, []CommandCommit{commit("/work/app", "x"), commit("", "x")}},
		{"a function defined with the keyword and parentheses", "/work/app", "function go_wt()\n{\n  cd /work/app-feature\n  case $1 in a) cd /x;; esac\n}\nsleep 8; ls",
			false, nil, nil},
		{"cd - back to a folder the text named", "/work/app-feature/pkg",
			"cd /tmp/scratch && python3 gen.py; cd - >/dev/null && git add -A && git commit -q -m x",
			true, []string{"/tmp/scratch", "/work/app-feature/pkg"}, []CommandCommit{commit("/work/app-feature/pkg", "x")}},
		{"popd back to the folder pushd left", "/work/app-feature",
			"pushd /tmp/scratch >/dev/null && python3 gen.py && popd >/dev/null && git commit -q -am x",
			true, []string{"/tmp/scratch", "/work/app-feature"}, []CommandCommit{commit("/work/app-feature", "x")}},
		{"pushd alone swaps", "/work/app", "pushd /work/app-feature && pushd && git commit -m x",
			true, []string{"/work/app"}, []CommandCommit{commit("/work/app", "x")}},
		{"pushd turning the stack is not read", "/work/app", "pushd /tmp/a >/dev/null; pushd /tmp/b >/dev/null; pushd +1 >/dev/null && git commit -q -m x",
			true, nil, unnamed},
		{"popd with an empty stack", "/work/app", "popd; git commit -m x", true, nil, unnamed},
		{"the top of the worktree stays in its worktree", "/work/app-feature/pkg",
			"cd \"$(git rev-parse --show-toplevel)\" && git commit -q -am x && git -C $(git rev-parse --show-toplevel) commit -m y",
			false, nil, []CommandCommit{commit("/work/app-feature/pkg", "x"), commit("/work/app-feature/pkg", "y")}},
		{"a subshell gives its folder back", "/work/app", "(cd /work/app-feature && git commit -m x) && git commit -m y",
			true, []string{"/work/app-feature", "/work/app"}, []CommandCommit{commit("/work/app-feature", "x"), commit("/work/app", "y")}},
		{"a pipe", "/work/app", "printf 'y\\nn\\n' | git add -p && git commit -q -m x | tail -1", false, nil,
			[]CommandCommit{commit("/work/app", "x")}},
		{"a here-document body is not commands", "/work/app",
			"cat > notes <<'EOF'\ncd /elsewhere && git commit -m nope\nEOF\ngit commit -m real", false, nil,
			[]CommandCommit{commit("/work/app", "real")}},
		{"only standard input is the message", "/work/app", "git commit -F - 3<<'A' <<'B'\nnot this\nA\nthe subject\nB", false, nil,
			[]CommandCommit{commit("/work/app", "the subject")}},
		{"a here-document the shell expands", "/work/app", "git commit -F - <<EOF\nfix: $NAME\nEOF", false, nil,
			[]CommandCommit{commit("/work/app", "")}},
		{"a here-string", "/work/app", "git commit -F - <<< 'fix: here'", false, nil, []CommandCommit{commit("/work/app", "fix: here")}},
		{"standard input from a file", "/work/app", "git commit -F - < msg.txt", false, nil, []CommandCommit{commit("/work/app", "")}},
		{"several messages", "/work/app", "git commit -m 'fix: first' -m 'The body.'", false, nil, []CommandCommit{commit("/work/app", "fix: first")}},
		{"a first paragraph of two lines", "/work/app", "git commit -m 'fix: one\nand two\n\nbody'", false, nil,
			[]CommandCommit{commit("/work/app", "fix: one and two")}},
		{"short options together", "/work/app", "git commit -qam 'fix: all'", false, nil, []CommandCommit{commit("/work/app", "fix: all")}},
		{"a message written into its option", "/work/app", "git commit --message='fix: inline' && git commit -m\"fix: glued\"", false, nil,
			[]CommandCommit{commit("/work/app", "fix: inline"), commit("/work/app", "fix: glued")}},
		{"an amend keeping its message", "/work/app", "git commit --amend --no-edit", false, nil, []CommandCommit{commit("/work/app", "")}},
		{"a message from another commit", "/work/app", "git commit -C HEAD@{1}", false, nil, []CommandCommit{commit("/work/app", "")}},
		{"an edited message", "/work/app", "git commit -e -m x", false, nil, []CommandCommit{commit("/work/app", "")}},
		{"a dry run", "/work/app", "git commit --dry-run -m x", false, nil, nil},
		{"a merge with a message", "/work/app", "git merge --no-ff -m 'Merge topic' topic", false, nil,
			[]CommandCommit{{Folder: "/work/app", Verb: "merge", Subject: "Merge topic"}}},
		{"a merge with Git's own message", "/work/app", "git merge --no-ff -q topic && git merge a b", false, nil,
			[]CommandCommit{{Folder: "/work/app", Verb: "merge", MergeOf: "topic"}, {Folder: "/work/app", Verb: "merge"}}},
		{"commands that make no commit of their own", "/work/app",
			"git merge --ff-only origin/main; git merge --squash topic; git merge-base a b; git rebase -q main; git pull; git stash; git cherry-pick -n abc; git revert --no-commit abc",
			false, nil, nil},
		{"cherry-pick, revert and am", "/work/app", "git cherry-pick abc && git revert -x def && git am < series.mbox", false, nil,
			[]CommandCommit{{Folder: "/work/app", Verb: "cherry-pick"}, {Folder: "/work/app", Verb: "revert"}, {Folder: "/work/app", Verb: "am"}}},
		{"git in another repository", "/work/app", "GIT_DIR=/elsewhere/.git git commit -m x; git --git-dir=/x/.git commit -m y; git --work-tree /x -C /work/app-feature commit -m z",
			true, nil, nil},
		{"git pointed elsewhere for the rest of the text", "/work/app", "export GIT_WORK_TREE=/x; git commit -m x", true, nil, nil},
		{"git by its path and behind env", "/work/app", "/usr/bin/git commit -m x && env GIT_AUTHOR_NAME=me git commit -m y", false, nil,
			[]CommandCommit{commit("/work/app", "x"), commit("/work/app", "y")}},
		{"a continued line", "/work/app", "cd /work/app-feature && \\\n  git commit -m x", true, []string{"/work/app-feature"},
			[]CommandCommit{commit("/work/app-feature", "x")}},
		{"a list going on on the next line", "/work/app", "cd /work/app-feature &&\ngit commit -m x", true, []string{"/work/app-feature"},
			[]CommandCommit{commit("/work/app-feature", "x")}},
		{"a comment", "/work/app", "# cd /elsewhere\ngit commit -m x # cd /there", false, nil, []CommandCommit{commit("/work/app", "x")}},
		{"a cd to where the tool recorded it", "/work/app", "cd /work/app && git commit -m x", false, nil, []CommandCommit{commit("/work/app", "x")}},
		{"a text that neither moves nor runs git", "/work/app", "go test ./...", false, nil, nil},
		{"a recorded folder that is not an absolute path", `C:\work\app`, "cd /work/app-feature && git commit -m x", false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := RecordedCommand{Folder: tc.folder}
			command.ReadTextFrom(tc.text, "")
			if strings.HasPrefix(tc.name, "the home folder") {
				command.ReadTextFrom(tc.text, "/home/me")
			}
			if command.Moved != tc.moved || !reflect.DeepEqual(command.Folders, tc.folders) || !reflect.DeepEqual(command.Commits, tc.commits) {
				t.Fatalf("moved=%v folders=%q commits=%+v\nwant moved=%v folders=%q commits=%+v",
					command.Moved, command.Folders, command.Commits, tc.moved, tc.folders, tc.commits)
			}
			want := tc.folders
			if !tc.moved {
				want = []string{tc.folder}
			}
			if got := command.RanIn(); !reflect.DeepEqual(got, want) {
				t.Fatalf("ran in %q, want %q", got, want)
			}
		})
	}
}
