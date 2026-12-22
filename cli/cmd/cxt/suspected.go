package main

import (
	"context"
	"path/filepath"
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
	return app.NewSuspectedQuestionService(reports, map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: sessionrecords.NewClaudeContent().WithoutPatternScrub().ReadingAtOnce().WithLineIndex(lines),
		domain.ProviderCodex:  sessionrecords.NewCodexContent(filepath.Dir(codexSessions)).WithoutPatternScrub(),
	}, app.SuspectedRules{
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
	}, time.Now), nil
}

// suspectedSetting reads and sets secrets.suspected with what the state of
// the clone needs for it.
func suspectedSetting() *delivcli.SuspectedSetting {
	return &delivcli.SuspectedSetting{
		Get: remotecfg.SecretsSuspected,
		InUse: func(cwd string) (bool, error) {
			mode, err := capture.LoadSuspectedMode(cwd)
			return mode.Active, err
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
