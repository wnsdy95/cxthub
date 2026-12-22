package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

var writeSetupTranscript = flag.Bool("write-setup-transcript", false, "write testdata/setup_transcript.txt again")

// setupServer stands in for everything of cxt setup that is not on this
// computer, and notes in which order it is asked.
type setupServer struct {
	settingsTestTeam
	asked      []string
	repository string
	connect    error
	pull       error
	github     domain.GitHubRepositoryConnection
	githubErr  error
}

func (s *setupServer) Init(_ context.Context, in inbound.InitInput) (inbound.InitOutput, error) {
	s.asked = append(s.asked, "init")
	store := filepath.Join(in.Cwd, ".cxt")
	if err := os.MkdirAll(store, 0o700); err != nil {
		return inbound.InitOutput{}, err
	}
	return inbound.InitOutput{RepoID: "0123456789abcdef", LocalStorePath: store}, os.WriteFile(filepath.Join(store, "HEAD"), []byte("ref: main\n"), 0o600)
}

func (s *setupServer) Connect(context.Context, string) (inbound.ConnectOutput, error) {
	s.asked = append(s.asked, "connect")
	return inbound.ConnectOutput{Repo: domain.Repo{ID: "0123456789abcdef", RepositoryID: s.repository}}, s.connect
}

func (s *setupServer) PullSettings(ctx context.Context, repo, kind string) (domain.SettingsBundle, error) {
	s.asked = append(s.asked, "settings "+kind)
	if s.pull != nil && kind == "agents" {
		return domain.SettingsBundle{}, s.pull
	}
	return s.settingsTestTeam.PullSettings(ctx, repo, kind)
}

func (s *setupServer) ReadGitHubConnection(context.Context, string) (domain.GitHubRepositoryConnection, error) {
	s.asked = append(s.asked, "github")
	return s.github, s.githubErr
}

func (s *setupServer) container() *Container {
	return &Container{
		Init: s, Connection: s, Settings: s, SettingsObjects: s, GitHub: s,
		ResolveRepo: func(context.Context, string) (domain.Repo, error) {
			s.asked = append(s.asked, "resolve")
			return domain.Repo{ID: "0123456789abcdef"}, nil
		},
		DeviceLoginClient: func(string) (outbound.DeviceLoginClient, error) {
			s.asked = append(s.asked, "login")
			return nil, errors.New("synthetic login failure")
		},
		PrepareRemoteConnection: func(_ context.Context, _, raw, _ string) (PreparedRemoteConnection, error) {
			s.asked = append(s.asked, "prepare")
			return PreparedRemoteConnection{URL: raw,
				Connect:       func(ctx context.Context) (inbound.ConnectOutput, error) { return s.Connect(ctx, "") },
				ValidateLocal: func(context.Context) error { return nil }}, nil
		},
		AskUpdateConsent: func() { s.asked = append(s.asked, "consent") },
	}
}

// What cxt setup prints, asks, returns and leaves behind, in order, in the
// situations a user meets, held as a transcript. Write it again after a
// change that is meant with: go test -run Transcript -write-setup-transcript
func TestSetupTranscript(t *testing.T) {
	const address = "https://cxthub.example/acme/project"
	connected := func(s *setupServer) {
		s.repository, s.github = "repository-1", domain.GitHubRepositoryConnection{State: domain.GitHubRepositoryConnected}
	}
	signedIn := func(t *testing.T, _, _ string) {
		if err := authcfg.Save("cxthub.example", "token"); err != nil {
			t.Fatal(err)
		}
	}
	tools := func(t *testing.T, home, _ string) {
		for _, dir := range []string{".claude", ".codex"} {
			if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	type before = func(t *testing.T, home, repo string)
	var transcript strings.Builder
	for _, situation := range []struct {
		name   string
		server func(*setupServer)
		before []before
		runs   [][]string
	}{
		{name: "nothing connected, no agent tool installed", runs: [][]string{{}}},
		{name: "connected, twice", server: connected, before: []before{signedIn, tools}, runs: [][]string{{address}, {address}}},
		{name: "without a login", server: connected, before: []before{tools}, runs: [][]string{{address, "--no-login"}, {}, {address}}},
		{name: "an upload token in the environment", server: connected, before: []before{func(t *testing.T, _, _ string) { t.Setenv("CXT_UPLOAD_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "an access token in the environment", server: connected, before: []before{func(t *testing.T, _, _ string) { t.Setenv("CXT_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "an access token in the environment, GitHub not connected", server: func(s *setupServer) {
			s.repository = "repository-1"
			s.github = domain.GitHubRepositoryConnection{State: domain.GitHubRepositoryNotConnected, ConnectURL: "https://cxthub.example/connect"}
		}, before: []before{func(t *testing.T, _, _ string) { t.Setenv("CXT_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "an access token in the environment that is refused", server: func(s *setupServer) {
			s.connect = &backendclient.HTTPError{Status: http.StatusForbidden, Message: "not a member"}
		}, before: []before{func(t *testing.T, _, _ string) { t.Setenv("CXT_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "an access token in the environment, the server is down", server: func(s *setupServer) { s.connect = errors.New("synthetic outage") }, before: []before{func(t *testing.T, _, _ string) { t.Setenv("CXT_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "an access token in the environment and a stored login", server: connected, before: []before{signedIn, func(t *testing.T, _, _ string) { t.Setenv("CXT_TOKEN", "token") }}, runs: [][]string{{address}}},
		{name: "only the MCP servers cannot be added", server: connected, before: []before{signedIn, tools, func(t *testing.T, home, repo string) {
			write(filepath.Join(repo, ".mcp.json"), "{")
			if err := os.MkdirAll(filepath.Join(home, ".codex", "config.toml"), 0o700); err != nil {
				t.Fatal(err)
			}
		}}, runs: [][]string{{address}}},
		{name: "another origin than the one configured", server: connected, before: []before{signedIn}, runs: [][]string{{address}, {"https://cxthub.example/acme/other"}}},
		{name: "a Git remote that is not there", runs: [][]string{{"--git-remote", "upstream"}}},
		{name: "GitHub not connected, no workspace", server: func(s *setupServer) {
			s.github = domain.GitHubRepositoryConnection{State: domain.GitHubRepositoryNotConnected, ConnectURL: "https://cxthub.example/connect"}
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "the server does not know of GitHub", server: func(s *setupServer) {
			connected(s)
			s.githubErr = errors.New("synthetic outage")
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "the account is refused", server: func(s *setupServer) {
			s.connect = &backendclient.HTTPError{Status: http.StatusForbidden, Message: "not a member"}
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "the server is down", server: func(s *setupServer) { s.connect = errors.New("synthetic outage") }, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "another Git origin", server: func(s *setupServer) {
			s.connect = &backendclient.HTTPError{Status: http.StatusConflict, Code: "git_origin_mismatch", Message: "another Git origin"}
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "team settings", server: func(s *setupServer) {
			connected(s)
			s.bundles = map[string]domain.SettingsBundle{"claude": {Kind: "claude", Files: []domain.SettingsFile{{Path: "settings.json", ContentB64: base64.StdEncoding.EncodeToString([]byte(`{"model":"team"}`))}}}}
		}, before: []before{signedIn, tools}, runs: [][]string{{address}}},
		{name: "team settings that fail", server: func(s *setupServer) {
			connected(s)
			s.pull = errors.New("synthetic outage")
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "team settings that fail in part", server: func(s *setupServer) {
			connected(s)
			s.bundles = map[string]domain.SettingsBundle{"claude": {Kind: "claude", Files: []domain.SettingsFile{{Path: "settings.json", ContentB64: base64.StdEncoding.EncodeToString([]byte(`{}`))}}}}
			s.pull = errors.New("synthetic outage")
		}, before: []before{signedIn}, runs: [][]string{{address}}},
		{name: "user hooks turned off, automatic upload off", server: connected, before: []before{signedIn, tools, func(t *testing.T, _, repo string) {
			if err := agenthooks.SetUserHooksOff(true); err != nil {
				t.Fatal(err)
			}
		}}, runs: [][]string{{address}, {"config"}, {}}},
		{name: "settings files that cannot be read", server: connected, before: []before{signedIn, tools, func(t *testing.T, home, repo string) {
			for _, path := range []string{filepath.Join(repo, ".claude", "settings.json"), filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".codex", "hooks.json"), filepath.Join(repo, ".mcp.json")} {
				write(path, "{")
			}
		}}, runs: [][]string{{address}}},
		{name: "hooks of an earlier version", server: connected, before: []before{signedIn, tools, func(t *testing.T, home, repo string) {
			old := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"cxt hook claude SessionStart --old"}]}]}}`
			write(filepath.Join(repo, ".claude", "settings.json"), old)
			write(filepath.Join(home, ".claude", "settings.json"), old)
		}}, runs: [][]string{{address}}},
	} {
		t.Run(situation.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, repo := filepath.Join(base, "home"), filepath.Join(base, "repo")
			for _, dir := range []string{home, repo} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			testenv.SetHome(t, home)
			for _, name := range []string{"CXT_TOKEN", "CXT_REMOTE", "CXT_UPLOAD_TOKEN", "CLAUDE_CODE_REMOTE", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
				t.Setenv(name, "")
			}
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			program := agentHookProgram
			agentHookProgram = func() string { return filepath.Join(base, "bin", "cxt") }
			defer func() { agentHookProgram = program }()
			for _, args := range [][]string{{"init", "-q", "-b", "main", repo}, {"-C", repo, "remote", "add", "origin", "https://git.example/acme/project.git"}} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			server := &setupServer{settingsTestTeam: settingsTestTeam{objects: map[domain.ContentHash]domain.SettingsBundle{}}}
			if situation.server != nil {
				situation.server(server)
			}
			for _, prepare := range situation.before {
				prepare(t, home, repo)
			}
			fmt.Fprintf(&transcript, "## %s\n", situation.name)
			for _, args := range situation.runs {
				server.asked = nil
				var failed error
				if len(args) == 1 && args[0] == "config" {
					if err := remotecfg.SetSegmentsAuto(context.Background(), repo, "off"); err != nil {
						t.Fatal(err)
					}
					continue
				}
				said := captureStdout(t, func() { failed = runSetup(context.Background(), server.container(), repo, args) })
				said = strings.NewReplacer(home, "<home>", repo, "<repo>", base, "<base>").Replace(said + fmt.Sprintf("asked: %s\nerror: %v\n", strings.Join(server.asked, ", "), failed))
				fmt.Fprintf(&transcript, "$ cxt setup %s\n%s", strings.Join(args, " "), said)
			}
			var files []string
			err = filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				name, _ := filepath.Rel(base, path)
				name = filepath.ToSlash(name)
				if name == "repo/.git" {
					return fs.SkipDir
				}
				if !entry.IsDir() {
					files = append(files, name)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&transcript, "files: %s\n\n", strings.Join(files, " "))
		})
	}
	got := regexp.MustCompile(`[ \t]+\n`).ReplaceAllString(transcript.String(), "\n")
	path := filepath.Join("testdata", "setup_transcript.txt")
	if *writeSetupTranscript {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n")
	section := ""
	for index := range max(len(gotLines), len(wantLines)) {
		var g, w string
		if index < len(gotLines) {
			g = gotLines[index]
		}
		if index < len(wantLines) {
			w = wantLines[index]
		}
		if strings.HasPrefix(w, "## ") {
			section = w
		}
		if g != w {
			t.Fatalf("%s, line %d of %s:\n got  %s\n want %s", section, index+1, path, g, w)
		}
	}
}
