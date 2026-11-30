// Package cli implements the cxt commands: it parses the arguments, prints the
// help and runs each command.
//
// PreflightArgs checks the arguments against the command table before anything
// is built, so help and usage errors never touch the repository, the agent
// tools' files or the network. Run runs the setup, repository, configuration
// and secret commands. The session commands (push, log, doctor, fork and the
// others) are verbs of `cxt segments` that also work at the top level; each has
// its own function, such as RunSegmentsPush, which the cxt command calls with
// only the readers that command needs. `cxt git-hook` is what the Git hooks
// run; it is internal and not in the help.
//
// The help text, `cxt help <command>`, the package comment of the cxt command
// and the command list of the CLI repository's README are rendered from one
// catalog (commands.go). Tests compare that catalog with the command table and
// with docs/CLI.md.
package cli
