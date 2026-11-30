// Package storage keeps the files cxt writes in the repository's .cxt
// directory, at the root of the working tree. It uses no database; talking to
// the server is the job of package backendclient.
//
// Implementations:
//   - FileStore: content-addressed settings bundles and the secrets editing lock.
//   - SessionUploadFiles: what was uploaded for each session (.cxt/sessions).
//
// Dependency rules (domain model):
//   - Imports domain and the .cxt path checks of adapters/providerfs.
package storage
