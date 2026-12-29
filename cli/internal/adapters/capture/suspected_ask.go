package capture

import (
	"errors"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// PrepareSuspected scrubs events read with only the listed values
// masked by the steps before the one for suspected strings: the local paths
// and the standard patterns.
func PrepareSuspected(repoRoot string, doc domain.CIRDocument) domain.CIRDocument {
	r := SuspectedReading{root: repoRoot}
	if !LoadScrubOptions(repoRoot).KeepLocalPaths {
		r.paths = UploadPathsFor(repoRoot)
	}
	doc.Events = r.scrub(doc)
	return doc
}

// SuspectedTexts calls do with every text of events the scrub masks.
func SuspectedTexts(events []domain.Event, do func(text string)) { eachSuspectedText(events, do) }

// MaskSuspectedText masks in a text that is shown to a person the values
// given, whatever the rules find, but for paths, and the named secrets.
func MaskSuspectedText(text string, values []string) string {
	mask := map[string]string{}
	for _, value := range values {
		mask[value] = ""
	}
	found := map[string]SuspectedKind{}
	FindSuspected(text, found)
	for value, kind := range found {
		if !SuspectedPath(kind, value) {
			mask[value] = ""
		}
	}
	return maskNamed(newSuspectedMasker(mask).mask(text, func(string, int) {}), nil)
}

// TurnSuspectedOn prepares the state of a clone for secrets.suspected ask.
// uploaded names the sessions uploaded before, with the time of the last
// record uploaded: what they hold up to then is not asked about. Where the
// step asks already, or what was held masked is not known any more, everything
// goes on being asked about.
func TurnSuspectedOn(repoRoot string, uploaded map[string]string) error {
	mode, err := LoadSuspectedMode(repoRoot)
	if err != nil {
		return err
	}
	return SuspectedStrings.Update(repoRoot, func(state *domain.SuspectedState) error {
		if !mode.Ask && !state.Asking {
			state.TurnOn(uploaded)
		}
		state.Asking = false
		return nil
	})
}

// ScanSuspectedUploaded has the records uploaded before the setting was
// turned on looked through from now on. It runs only where the step asks.
func ScanSuspectedUploaded(repoRoot string) error {
	mode, err := LoadSuspectedMode(repoRoot)
	if err != nil {
		return err
	}
	if !mode.Ask {
		return errors.New("it asks about strings only where the setting is on: cxt config secrets.suspected ask")
	}
	return SuspectedStrings.Update(repoRoot, func(state *domain.SuspectedState) error { state.ScanUploaded(); return nil })
}

// TurnSuspectedOff prepares it for the setting to be turned off, and says how
// many strings stay masked. lost says that a state could not be read before,
// so that the step goes on asking: what it held masked is not known.
func TurnSuspectedOff(repoRoot string) (held int, lost bool, err error) {
	state, found, err := SuspectedStrings.Load(repoRoot)
	if err != nil || found == SuspectedStateMissing {
		return 0, false, err
	}
	for _, question := range state.Questions {
		for _, each := range question.Strings {
			if each.Held() {
				held++
			}
		}
	}
	return held, state.Asking || found == SuspectedStateBroken, nil
}
