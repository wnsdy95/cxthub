// Package domain holds the rules of cxt that need no files, network or tool:
// sessions and their conversation documents, how a session is cut at the
// commits it made, branch IDs, summaries and what is uploaded.
//
// A content hash names its content: two documents with the same hash are the
// same document. The package imports only the Go standard library.
package domain
