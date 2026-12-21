package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// suspectedKindNames are the words the count prints for each kind.
var suspectedKindNames = map[string]string{
	"env_assignment":    "secret-named NAME=value",
	"config_assignment": "settings-style assignment",
	"entropy_run":       "random-looking string",
	"total":             "total",
}

// RunSecretsSuspectedCount prints how many strings that look like secrets the
// repository's sessions hold, and how many each filter leaves. It prints
// counts only: no string, part of one, hash or context.
func RunSecretsSuspectedCount(ctx context.Context, counter inbound.SuspectedCounter, cwd string, asJSON bool, w io.Writer) error {
	if counter == nil {
		return fmt.Errorf("session record reader unavailable")
	}
	count, err := counter.CountSuspected(ctx, cwd)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(w).Encode(count)
	}
	writeSuspectedCount(w, count)
	return nil
}

func writeSuspectedCount(w io.Writer, count domain.SuspectedCount) {
	fmt.Fprintln(w, "Strings that look like secrets in this repository's sessions")
	fmt.Fprintln(w, "Read from the records coding agents left on this computer. Nothing was written or uploaded, and no string is shown.")
	tier := count.Tier
	if tier == "" {
		tier = "standard"
	}
	fmt.Fprintf(w, "sessions read: %d", count.Sessions)
	if count.Unread > 0 {
		fmt.Fprintf(w, " · not read: %d", count.Unread)
	}
	fmt.Fprintf(w, " · secrets.scrub: %s\n\n", tier)
	fmt.Fprintf(w, "%-26s %6s %9s %7s %10s %8s %7s %6s %9s\n", "kind", "found", "sessions", "paths", "stand-ins", "tracked", "listed", "left", "sessions")
	for _, kind := range append(append([]domain.SuspectedKindCount{}, count.Kinds...), count.Total) {
		name := suspectedKindNames[kind.Kind]
		if name == "" {
			name = kind.Kind
		}
		fmt.Fprintf(w, "%-26s %6d %9d %7d %10d %8d %7d %6d %9d\n", name, kind.Found, kind.Sessions,
			kind.Found-kind.AfterPathLike, kind.AfterPathLike-kind.AfterPlaceholder, kind.AfterPlaceholder-kind.AfterTracked,
			kind.AfterTracked-kind.AfterRegistered, kind.AfterRegistered, kind.RemainingSessions)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "found: distinct strings, and the sessions that hold them. paths, stand-ins (such as <your-key>")
	fmt.Fprintln(w, "or xxxx) and tracked (in a file the repository tracks at HEAD): how many each filter leaves out,")
	fmt.Fprintln(w, "in that order; listed: values .cxtsecrets lists. left: what the step in docs/SUSPECTED_SECRETS.md")
	fmt.Fprintln(w, "would ask about, and the sessions that hold it.")
}
