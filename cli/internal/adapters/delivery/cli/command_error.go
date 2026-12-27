package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type argumentError struct{ error }

// CommandFailure is the versioned automation boundary. It does not infer a
// completed/rolled-back mutation from a human error message: mutation_state is
// "unchanged" only for arguments rejected before anything ran. Otherwise it is
// "inspect_receipts", and what a command did is read from what it records, such
// as the runs cxt segments log shows.
type CommandFailure struct {
	Version   int    `json:"version"`
	Code      string `json:"code"`
	Phase     string `json:"phase"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
	ExitCode  int    `json:"exit_code"`
	State     string `json:"mutation_state"`
}

func ClassifyCommandFailure(err error) CommandFailure {
	out := CommandFailure{Version: 1, Code: "needs_attention", Phase: "command", Message: err.Error(), ExitCode: 1, State: "inspect_receipts"}
	var args argumentError
	var status interface{ StatusCode() int }
	var coded interface{ ErrorCode() string }
	var onTheWay interface{ RefusedOnTheWay() bool }
	switch {
	case errors.As(err, &onTheWay) && onTheWay.RefusedOnTheWay():
		// A firewall or a proxy answered, not the server: it says nothing
		// about what this account may do.
		out.Code = domain.RefusedOnTheWay
	case errors.As(err, &coded) && coded.ErrorCode() == networkNotAllowedCode:
		out.Code = "network_not_allowed"
		out.ExitCode = 4
	case errors.As(err, &args):
		out.Code = "invalid_arguments"
		out.Phase = "preflight"
		out.ExitCode = 2
		out.State = "unchanged"
	case errors.Is(err, context.Canceled):
		out.Code = "cancelled"
		out.ExitCode = 130
	case errors.Is(err, context.DeadlineExceeded):
		out.Code = "timeout"
		out.Retryable = true
	case errors.Is(err, domain.ErrSelectionChanged):
		out.Code = "position_changed"
		out.ExitCode = 3
		out.Retryable = true
	case errors.Is(err, domain.ErrSyncConflict):
		out.Code = "conflict"
		out.ExitCode = 3
	case errors.Is(err, domain.ErrHashMismatch), errors.Is(err, domain.ErrInvalidCIR):
		out.Code = "source_corrupt"
		out.ExitCode = 5
	case errors.Is(err, domain.ErrUnsupportedCIRVersion):
		out.Code = "unsupported_version"
		out.ExitCode = 5
	case errors.Is(err, domain.ErrInvalidRef):
		out.Code = "invalid_ref"
		out.ExitCode = 2
	case errors.Is(err, domain.ErrNotFound):
		out.Code = "not_found"
		out.ExitCode = 1
	case errors.As(err, &status):
		switch status.StatusCode() {
		case 401, 403:
			out.Code = "permission_denied"
			out.ExitCode = 4
		case 409, 412:
			out.Code = "conflict"
			out.ExitCode = 3
		case 429, 502, 503, 504:
			out.Code = "server_unavailable"
			out.Retryable = true
		}
	}
	return out
}

// WriteCommandFailure never consumes provider-owned --json flags. Public cxt
// commands that advertise --json receive a structured error on stderr.
func WriteCommandFailure(w io.Writer, args []string, err error) int {
	failure := ClassifyCommandFailure(err)
	machine := false
	if len(args) > 1 {
		if spec, ok := commandArgSpecs[CanonicalArgs(args)[1]]; ok {
			if _, ok = spec.flags["--json"]; ok {
				for _, arg := range args[2:] {
					if arg == "--json" {
						machine = true
					}
				}
			}
		}
	}
	if machine {
		_ = json.NewEncoder(w).Encode(struct {
			Error CommandFailure `json:"error"`
		}{failure})
	} else {
		_, _ = fmt.Fprintf(w, "cxt: %v\n", err)
		if failure.Code == "network_not_allowed" {
			_, _ = fmt.Fprintln(w, networkNotAllowedHint)
		}
	}
	return failure.ExitCode
}

// networkNotAllowedCode is the server's refusal of a repository request
// from an address outside the IP allowlist of the repository's enterprise.
const networkNotAllowedCode = "enterprise_ip_not_allowed"

const networkNotAllowedHint = "cxt: this repository's enterprise accepts connections only from its approved networks.\n" +
	"     Connect from one (for example through the company VPN) and run the command again,\n" +
	"     or ask an enterprise owner to add your address to the IP allowlist (Enterprise settings → IP allowlist)."
