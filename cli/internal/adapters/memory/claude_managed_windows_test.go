package memory

import "testing"

func TestClaudeManagedSettingsPathOnWindows(t *testing.T) {
	t.Setenv("CLAUDE_CODE_MANAGED_SETTINGS_PATH", "")
	if got, want := knownClaudeManagedSettingsPath(), `C:\Program Files\ClaudeCode\managed-settings.json`; got != want {
		t.Fatalf("knownClaudeManagedSettingsPath() = %q, want %q", got, want)
	}
}
