package capture

import (
	"crypto/rand"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedCodeLetters leaves out the letters and digits people take for
// one another.
const suspectedCodeLetters = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// newSuspectedCode is a code, as S-7Q4K, that no question of the state has.
func newSuspectedCode(state *domain.SuspectedState) string {
	used := map[string]bool{}
	for _, question := range state.Questions {
		used[question.Code] = true
	}
	for length := 4; ; {
		// Four characters name a million questions; a fifth is added should
		// they ever be hard to find.
		for range 64 {
			raw := make([]byte, length)
			_, _ = rand.Read(raw)
			for index := range raw {
				raw[index] = suspectedCodeLetters[int(raw[index])%len(suspectedCodeLetters)]
			}
			if code := "S-" + string(raw); !used[code] {
				return code
			}
		}
		length++
	}
}
