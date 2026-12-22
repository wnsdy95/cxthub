package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// onOffKey is a preference that is on or off.
type onOffKey struct {
	// on is the value when nothing is set.
	on  bool
	get func(root string) bool
	set func(ctx context.Context, root, value string) error
}

var onOffKeys = map[string]onOffKey{
	// Whether hooks wake the session report collector.
	"segments.auto": {true, remotecfg.SegmentsAuto, remotecfg.SetSegmentsAuto},
	// Whether session reports name the computer a segment was worked on.
	"segments.computer": {false, remotecfg.SegmentsComputer, remotecfg.SetSegmentsComputer},
	// Whether a message from another Claude session is uploaded with its
	// words (on) or as a one-line stub that names the session (off).
	"segments.peer_messages": {true, remotecfg.SegmentsPeerMessages, remotecfg.SetSegmentsPeerMessages},
	// Whether a path in an uploaded conversation is written relative to
	// the repository's checkout or under ~ (on), or as the tools wrote
	// it, home folder and all (off).
	"segments.hide_paths": {true, remotecfg.SegmentsHidePaths, remotecfg.SetSegmentsHidePaths},
}

// configOnOff sets the preference when a value is given, "default" to what
// it is when nothing is set, and prints it.
func configOnOff(ctx context.Context, cwd, name string, key onOffKey, parsed parsedCommand) error {
	if len(parsed.positionals) == 2 {
		value := parsed.last()
		if value == "default" {
			value = ""
		}
		if err := key.set(ctx, cwd, value); err != nil {
			return err
		}
	}
	on := key.get(cwd)
	value := "off"
	if on {
		value = "on"
	}
	if on == key.on {
		value += " (default)"
	}
	fmt.Printf("%s = %s\n", name, value)
	return nil
}

// runConfig is cxt config <key> [value]: local preferences.
func runConfig(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	if key, ok := onOffKeys[parsed.first()]; ok {
		return configOnOff(ctx, cwd, parsed.first(), key, parsed)
	}
	key := parsed.first()
	val := parsed.last()
	hasVal := len(parsed.positionals) == 2
	switch key {
	case "capture.identity":
		// Every conversation is sent in the one format the server reads.
		// The key only clears a preference for root documents that an
		// earlier version stored, and says whether one is still there.
		if hasVal {
			switch val {
			case "", "default", "legacy":
				if err := remotecfg.ClearCaptureIdentity(ctx, cwd); err != nil {
					return err
				}
			case string(domain.DocumentIdentityRootV1):
				return fmt.Errorf("capture.identity is not set to %s: cxt sends every conversation in the one format the server reads, and this setting only clears an earlier preference (cxt config capture.identity legacy)", val)
			default:
				return fmt.Errorf("capture.identity takes legacy or default: %w", domain.DocumentIdentity(val).Validate())
			}
		}
		identity, err := remotecfg.CaptureIdentity(ctx, cwd)
		if err != nil {
			return err
		}
		fmt.Println("capture.identity = legacy")
		if identity != domain.DocumentIdentityLegacy {
			fmt.Printf("an earlier preference for %s is still stored in this clone and is ignored: cxt sends every conversation in the one format the server reads (to clear it: cxt config capture.identity legacy)\n", identity)
		}
		return nil
	case "secrets.scrub":
		// Pattern scrub tier (off|standard|strict). Use "default" to return to standard.
		if hasVal {
			if val == "default" {
				val = ""
			}
			if err := scrubOffNeedsAPerson(c, cwd, val); err != nil {
				return err
			}
			if err := remotecfg.SetSecretsScrub(ctx, cwd, val); err != nil {
				return err
			}
		}
		cur := remotecfg.SecretsScrub(cwd)
		if cur == "" {
			cur = "standard (default)"
		}
		fmt.Printf("secrets.scrub = %s\n", cur)
		return nil
	case "secrets.suspected":
		return configSecretsSuspected(ctx, c, cwd, val, hasVal, terminalOf(os.Stdin, os.Stdout))
	case "secrets.redact":
		// Masking replacement text customization. "default" to return to default.
		if hasVal {
			if val == "default" {
				val = ""
			}
			if err := remotecfg.SetSecretsRedact(ctx, cwd, val); err != nil {
				return err
			}
		}
		cur := remotecfg.SecretsRedact(cwd)
		if cur == "" {
			cur = capture.RedactedToken + " (default)"
		}
		fmt.Printf("secrets.redact = %s\n", cur)
		return nil
	case "secrets.minlen":
		if hasVal {
			n, cerr := strconv.Atoi(val)
			if cerr != nil {
				return fmt.Errorf("secrets.minlen must be a number: %q", val)
			}
			if err := remotecfg.SetSecretsMinLen(ctx, cwd, n); err != nil {
				return err
			}
		}
		cur := remotecfg.SecretsMinLen(cwd)
		if cur == 0 {
			fmt.Println("secrets.minlen = 4 (default)")
		} else {
			fmt.Printf("secrets.minlen = %d\n", cur)
		}
		return nil
	default:
		return fmt.Errorf("supported keys: segments.auto | segments.computer | segments.peer_messages | segments.hide_paths | capture.identity | secrets.scrub | secrets.suspected | secrets.redact | secrets.minlen")
	}
}
