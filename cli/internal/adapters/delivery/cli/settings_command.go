package cli

import (
	"context"
	"fmt"
)

// runSettings is cxt settings pull|list|restore.
func runSettings(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	// Receive team default settings bundles and overwrite local .claude/.agents/.codex (upload via web About ⚙).
	switch parsed.first() {
	case "list":
		cur1, cur2, cur3, err := inspectSettingsHashes(cwd)
		if err != nil {
			return err
		}
		fmt.Printf("current: claude=%s agents=%s codex=%s\n", shortHash(cur1), shortHash(cur2), shortHash(cur3))
		backups := loadBackups(cwd)
		if len(backups) == 0 {
			fmt.Println("(No backup — one is kept each time cxt settings pull or cxt setup replaces a settings folder)")
			return nil
		}
		for i, b := range backups {
			fmt.Printf("backup@{%d}: %s claude=%s agents=%s codex=%s — %s\n",
				i, b.At.Local().Format("01-02 15:04"), shortHash(b.Claude), shortHash(b.Agents), shortHash(b.Codex), b.Note)
		}
		return nil
	case "restore":
		idx := 0
		if pos := parsed.positionals; len(pos) > 1 {
			fmt.Sscanf(pos[1], "%d", &idx)
		}
		return restoreSettingsBackup(ctx, c, cwd, idx)
	case "pull":
		// Continue with the existing logic.
	default:
		return fmt.Errorf("Usage: cxt settings pull|list|restore [n]")
	}
	if err := requireRemote(cwd); err != nil {
		return err
	}
	repo, err := c.Connection.Connect(ctx, cwd)
	if err != nil {
		return err
	}
	team := applyTeamSettings(ctx, c, cwd, string(repo.Repo.ID), "before settings pull")
	for _, kind := range team.Kinds {
		fmt.Printf("applied .%s/ — %d files overwritten\n", kind, team.Files[kind])
	}
	if team.Applied > 0 {
		fmt.Println("the folders as they were are kept: cxt settings list, cxt settings restore")
	}
	mark, line := describeKeptHooks(team)
	if mark != "" {
		fmt.Printf("%s %s\n", mark, line)
	}
	switch {
	case team.Err != nil && team.Applied > 0:
		return fmt.Errorf("settings pull failed after applying %d file(s); earlier folders remain applied: %w", team.Applied, team.Err)
	case team.Err != nil:
		return fmt.Errorf("settings pull %w", team.Err)
	case mark == setupMissing:
		return fmt.Errorf("the team's settings were applied, but %s", line)
	case team.Applied == 0:
		fmt.Println("no team settings to apply — upload claude/agents/codex folder to web About ⚙")
	}
	return nil
}
