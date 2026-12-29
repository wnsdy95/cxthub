package capture

import "github.com/wnsdy95/cxthub-cli/internal/domain"

// ScrubNativeMemory returns the tool's own memory with secret values hidden
// by the steps a capture applies to it: the repository's listed secret
// values, the local paths (domain.UploadPaths) unless the repository keeps
// them, the pattern scrub of the configured tier, and the suspected strings
// where the repository asks about them. When the listed
// values cannot be read it returns LoadSecrets' error, and the memory must
// not be used.
func ScrubNativeMemory(root string, native domain.NativeMemory) (domain.NativeMemory, error) {
	secrets, err := LoadSecrets(root)
	if err != nil {
		return domain.NativeMemory{}, err
	}
	opt := LoadScrubOptions(root)
	tier := opt.Tier
	var paths *domain.UploadPaths
	if !opt.KeepLocalPaths {
		paths = UploadPathsFor(root)
	}
	suspected, err := maskSuspectedMemory(root)
	if err != nil {
		return domain.NativeMemory{}, err
	}
	mask := func(value string) string {
		clean := string(scrubValues([]byte(value), secrets, root))
		if suspected != nil {
			return suspected(clean)
		}
		if paths != nil {
			clean = paths.Hide(clean)
		}
		if tier == ScrubOff {
			return clean
		}
		return maskNamed(maskString(clean, tier), nil)
	}
	out := native
	out.Text = mask(out.Text)
	out.AutoLoadedPrefix = mask(out.AutoLoadedPrefix)
	if native.Structured != nil {
		out.Structured = make(map[string]string, len(native.Structured))
		for key, value := range native.Structured {
			out.Structured[key] = mask(value)
		}
	}
	return out, nil
}
