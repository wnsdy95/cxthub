package selfupdate

import (
	"io"
	"os"
	"testing"
)

// standInVariable makes a copy of the test binary act as a running cxt
// that waits for its standard input to close, as a long hook does
// (testenv.StandIn).
const standInVariable = "CXT_SELFUPDATE_STAND_IN"

func TestMain(m *testing.M) {
	if os.Getenv(standInVariable) == "wait" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
