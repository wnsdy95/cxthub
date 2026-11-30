// Package gitctx reads Git for cxt by running the git command: repository
// roots, branches, commits, the remote cxt follows and what was pushed to it.
//
// It also keeps the few things cxt records in Git itself, such as the branch
// IDs in a branch's configuration, and the collector's state under the
// repository's Git directory.
package gitctx
