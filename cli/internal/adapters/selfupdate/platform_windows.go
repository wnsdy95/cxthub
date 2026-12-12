package selfupdate

// runningTranslated is false on Windows: an amd64 cxt that Windows on Arm
// emulates keeps the amd64 build, as the messages about switching builds
// speak of Rosetta.
func runningTranslated() bool { return false }

// systemName names the system for a message.
func systemName() string { return "Windows" }
