package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/sessionrecords"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// newSuspectedQuestions shows the questions about strings masked as suspected
// secrets and takes the answers. It reads the records on this computer and
// Git, and needs no server.
func newSuspectedQuestions() (*app.SuspectedQuestionService, error) {
	projects, err := providerfs.ClaudeProjectsDir()
	if err != nil {
		return nil, err
	}
	codexSessions, err := providerfs.CodexSessionsDir()
	if err != nil {
		return nil, err
	}
	injectScrubOptions()
	lines := sessionrecords.NewClaudeLineIndex()
	reports := app.NewSegmentReportService(gitctx.NewSessionGitRecords(),
		sessionrecords.NewClaudeRecords(projects).Narrowed().WithLineIndex(lines),
		sessionrecords.NewCodexRecords(filepath.Dir(codexSessions), gitctx.NormalizeRemoteURL).InRanges()).ReadingAtOnce()
	rules, err := suspectedRules()
	if err != nil {
		return nil, err
	}
	claude, codex := sessionrecords.NewClaudeContent(), sessionrecords.NewCodexContent(filepath.Dir(codexSessions))
	rules.SuspectedUploaded = app.SuspectedUploaded{
		Sessions: func(ctx context.Context, cwd string) (map[string]bool, error) {
			until, err := uploadedUntil(ctx, cwd)
			sessions := map[string]bool{}
			for key := range until {
				sessions[key] = true
			}
			return sessions, err
		},
		Lift: capture.ScanSuspectedUploaded,
		Content: map[domain.ProviderKind]outbound.SessionContentSource{
			domain.ProviderClaude: claude.LearningFrom(codex),
			domain.ProviderCodex:  codex.LearningFrom(claude),
		},
	}
	return app.NewSuspectedQuestionService(reports, map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: sessionrecords.NewClaudeContent().WithoutPatternScrub().ReadingAtOnce().WithLineIndex(lines),
		domain.ProviderCodex:  sessionrecords.NewCodexContent(filepath.Dir(codexSessions)).WithoutPatternScrub(),
	}, rules, time.Now), nil
}

// suspectedRules are what the questions and their answers need of the
// masking step and of Claude Code's records.
func suspectedRules() (app.SuspectedRules, error) {
	projects, err := providerfs.ClaudeProjectsDir()
	if err != nil {
		return app.SuspectedRules{}, err
	}
	answers := sessionrecords.NewClaudeAnswers(projects)
	claude := domain.CollectorSessionKey(domain.ProviderClaude, "")
	return app.SuspectedRules{
		Load: func(root string) (domain.SuspectedState, bool, error) {
			state, found, err := capture.SuspectedStrings.Load(root)
			return state, found == capture.SuspectedStateRead, err
		},
		Update: func(root string, change func(*domain.SuspectedState) error) error {
			return capture.SuspectedStrings.Update(root, change)
		},
		Listed:   capture.LoadSecrets,
		Prepare:  capture.PrepareSuspected,
		Find:     capture.FindSuspectedAgain,
		Texts:    capture.SuspectedTexts,
		Mask:     capture.MaskSuspectedText,
		OnRemote: gitctx.CommitsOnOrigin,
		SuspectedRecords: app.SuspectedRecords{
			Place: func(session string) (string, int64) { return answers.Place(strings.TrimPrefix(session, claude)) },
			Replies: func(ctx context.Context, session string, from map[string]int64, codes []string) ([]domain.SuspectedReply, error) {
				id, ok := strings.CutPrefix(session, claude)
				if !ok {
					return nil, nil
				}
				return answers.Replies(ctx, id, from, codes)
			},
		},
	}, nil
}

// suspectedSetting reads and sets secrets.suspected with what the state of
// the clone needs for it.
func suspectedSetting() *delivcli.SuspectedSetting {
	return &delivcli.SuspectedSetting{
		Get: remotecfg.SecretsSuspected,
		InUse: func(cwd string) (bool, error) {
			mode, err := capture.LoadSuspectedMode(cwd)
			return mode.Ask || mode.State.HoldsAny(), err
		},
		On: func(ctx context.Context, cwd string) error {
			uploaded, err := uploadedUntil(ctx, cwd)
			if err != nil {
				return err
			}
			// The state first: were the setting on before it, a session
			// could be asked about from its start.
			if err := capture.TurnSuspectedOn(cwd, uploaded); err != nil {
				return err
			}
			return remotecfg.SetSecretsSuspected(ctx, cwd, capture.SuspectedAsk)
		},
		Off: func(ctx context.Context, cwd string) (int, bool, error) {
			held, lost, err := capture.TurnSuspectedOff(cwd)
			if err != nil {
				return 0, false, err
			}
			value := ""
			if held > 0 || lost {
				value = capture.SuspectedOff
			}
			return held, lost, remotecfg.SetSecretsSuspected(ctx, cwd, value)
		},
	}
}

// uploadedUntil says, for each session whose conversation this clone has
// uploaded, when the last record uploaded was written.
func uploadedUntil(ctx context.Context, cwd string) (map[string]string, error) {
	kept := storage.NewSessionUploadFiles(gitctx.ContextRoot)
	keys, err := kept.ListSessionUploads(ctx, cwd)
	if err != nil {
		return nil, err
	}
	until := map[string]string{}
	for _, key := range keys {
		// A record that cannot be read leaves its session to be looked
		// through whole.
		record, err := kept.ReadSessionUpload(ctx, cwd, key, false)
		if err == nil && record.Report != nil && record.Report.Content != nil && record.Report.EndedAt != "" {
			until[domain.CollectorSessionKey(key.Provider, key.SessionID)] = record.Report.EndedAt
		}
	}
	return until, nil
}

// suspectedHookLine tells an agent session, at its start and at the first
// prompt after new questions, that strings were masked and wait for a
// person's answer. told remembers it once the line was given. A run without
// a person, such as claude -p or codex exec, is told nothing.
func suspectedHookLine(ctx context.Context, provider domain.ProviderKind, cwd, sessionID string, start bool) (line string, told func()) {
	root, enabled := gitctx.ContextRoot(ctx, cwd)
	if !enabled {
		return "", nil
	}
	// A state that cannot be read keeps the strings masked and says nothing.
	mode, err := capture.LoadSuspectedMode(root)
	if err != nil || !mode.Ask {
		return "", nil
	}
	listed, err := capture.LoadSecrets(root)
	if err != nil {
		return "", nil
	}
	codes, open := mode.State.OpenCodes(listed)
	if open == 0 || !personReads(provider, sessionID) {
		return "", nil
	}
	given := gitctx.NewSuspectedTold()
	if !start && !given.New(ctx, root, sessionID, codes) {
		return "", nil
	}
	return domain.SuspectedHookLine(open, len(codes)), func() { given.Tell(ctx, root, sessionID, codes) }
}

// personReads reports whether a person reads what the session says: not in a
// run such as claude -p or codex exec.
func personReads(provider domain.ProviderKind, sessionID string) bool {
	switch provider {
	case domain.ProviderClaude:
		return !strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk-")
	case domain.ProviderCodex:
		sessions, err := providerfs.CodexSessionsDir()
		return err == nil && !sessionrecords.CodexWithoutPerson(sessions, sessionID)
	}
	return false
}

// uploadsFailingHookLine tells an agent session, at its start and at the first
// prompt after it is so, that the automatic uploads of its repository have
// failed for hours: the collector runs in the background, where nobody sees
// it. told remembers it once the line was given, until an upload ends well and
// they begin to fail anew.
func uploadsFailingHookLine(ctx context.Context, provider domain.ProviderKind, cwd, sessionID string, start bool) (line string, told func()) {
	root, enabled := gitctx.ContextRoot(ctx, cwd)
	if !enabled || !remotecfg.SegmentsAuto(root) {
		return "", nil
	}
	if _, connected := remotecfg.Origin(root); !connected && os.Getenv("CXT_REMOTE") == "" {
		return "", nil
	}
	state, err := gitctx.NewCollectorFiles().LoadCollectorState(ctx, root)
	if err != nil {
		return "", nil
	}
	since, long := state.FailingLong()
	if !long || !personReads(provider, sessionID) {
		return "", nil
	}
	given, period := gitctx.NewFailingTold(), []string{state.FailingSince}
	if !start && !given.New(ctx, root, sessionID, period) {
		return "", nil
	}
	return domain.UploadsFailingLine(since), func() { given.Tell(ctx, root, sessionID, period) }
}
