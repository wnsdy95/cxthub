package gitctx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// TrackedStrings returns those of values that occur in a file the repository
// at root tracks at HEAD, as text (git grep -F -I). The values reach Git on
// its standard input, never on its command line, and nothing is written. A
// repository without a commit tracks nothing. Git answers from the objects the
// folder has and fetches none.
func TrackedStrings(ctx context.Context, root string, values []string) (map[string]bool, error) {
	out := map[string]bool{}
	var patterns bytes.Buffer
	for _, value := range values {
		if value == "" || strings.ContainsAny(value, "\r\n") {
			continue
		}
		patterns.WriteString(value)
		patterns.WriteByte('\n')
	}
	if patterns.Len() == 0 {
		return out, nil
	}
	if err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}").Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return out, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", root, "grep", "--no-color", "-F", "-I", "-o", "-h", "-f", "-", "HEAD", "--")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = &patterns
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		// Git's message names no value: it says what went wrong.
		return nil, errors.New("git grep: " + strings.TrimSpace(firstLine(stderr.String())))
	}
	// Git prints each match once, the longest pattern where several match at
	// one place, so a value is tracked when any match holds it.
	matched := map[string]bool{}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if line != "" {
			matched[line] = true
		}
	}
	for _, value := range values {
		if matched[value] {
			out[value] = true
			continue
		}
		for match := range matched {
			if strings.Contains(match, value) {
				out[value] = true
				break
			}
		}
	}
	return out, nil
}

func firstLine(s string) string {
	if index := strings.IndexByte(s, '\n'); index >= 0 {
		return s[:index]
	}
	return s
}
