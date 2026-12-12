package selfupdate

// The end-to-end update test replaces a running stand-in on Windows.
func init() { e2eStandIn = runningStandIn }
