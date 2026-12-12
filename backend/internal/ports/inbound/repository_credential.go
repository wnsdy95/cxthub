package inbound

import "context"

// RepositoryCredentialCheck decides whether the credential carried by the
// context may reach a repository for an actor that already holds a role in
// it. It refuses with an error; nil means the credential is acceptable.
type RepositoryCredentialCheck func(ctx context.Context, repositoryID, actor string) error

type repositoryCredentialKey struct{}
type repositoryCredential struct {
	token string
	check RepositoryCredentialCheck
}

// WithRepositoryCredential carries the exact credential that authenticated the
// request (a session or MCP access token, or "" for an upload token) and the
// check that enterprise access policies apply to it. The token stays in
// process memory; it is never logged or returned.
func WithRepositoryCredential(ctx context.Context, token string, check RepositoryCredentialCheck) context.Context {
	return context.WithValue(ctx, repositoryCredentialKey{}, repositoryCredential{token: token, check: check})
}

// RepositoryCredential answers the credential the request was authenticated
// with, and whether one was recorded at all.
func RepositoryCredential(ctx context.Context) (string, bool) {
	credential, ok := ctx.Value(repositoryCredentialKey{}).(repositoryCredential)
	return credential.token, ok
}

// CheckRepositoryCredential applies the recorded check. A context without one
// (a system worker, or a server without enterprise policies) passes.
func CheckRepositoryCredential(ctx context.Context, repositoryID, actor string) error {
	credential, ok := ctx.Value(repositoryCredentialKey{}).(repositoryCredential)
	if !ok || credential.check == nil {
		return nil
	}
	return credential.check(ctx, repositoryID, actor)
}
