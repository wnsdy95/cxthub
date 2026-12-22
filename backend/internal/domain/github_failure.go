package domain

import (
	"errors"
	"fmt"
)

// GitHubFailureReason says why connecting a GitHub account or installation
// did not complete, in words a person can act on. It is what the web shows
// after GitHub sends the browser back, and what the server logs.
type GitHubFailureReason string

const (
	// GitHubFailureState: the request the browser came back with is unknown,
	// expired, already used, or was started by another account (or in another
	// browser). Starting again, signed in as the account that started it,
	// works.
	GitHubFailureState GitHubFailureReason = "state"
	// GitHubFailureCancelled: the person cancelled on GitHub.
	GitHubFailureCancelled GitHubFailureReason = "cancelled"
	// GitHubFailureCode: GitHub refused the one-time authorization code
	// (expired or used). Starting again works.
	GitHubFailureCode GitHubFailureReason = "code_refused"
	// GitHubFailureAppAuth: GitHub refused the server's own App credentials
	// (its JWT, or its OAuth client secret). Nothing the person does helps;
	// the operator has to fix the App's key or secret.
	GitHubFailureAppAuth GitHubFailureReason = "app_auth"
	// GitHubFailureUnavailable: GitHub could not be reached, answered 5xx,
	// or is rate limiting the server. Trying again later works.
	GitHubFailureUnavailable GitHubFailureReason = "github_unavailable"
	// GitHubFailureInstallation: the installation is gone or suspended, or
	// the GitHub account is not one that may connect it (not its owner, or
	// not an admin of its organization).
	GitHubFailureInstallation GitHubFailureReason = "installation"
	// GitHubFailurePermission: the person may no longer manage the CXTHub
	// space the connection is for.
	GitHubFailurePermission GitHubFailureReason = "permission"
	// GitHubFailureChanged: the connection changed while the person was on
	// GitHub (another admin connected it). Starting again shows it.
	GitHubFailureChanged GitHubFailureReason = "changed"
	// GitHubFailureTaken: another CXTHub account has verified this GitHub
	// account. The person just proved it is theirs; unlinking it there works.
	GitHubFailureTaken GitHubFailureReason = "account_taken"
	// GitHubFailureAnotherAccount: the person has verified one GitHub account
	// here and came back signed in to another. Signing in to GitHub with the
	// verified one works, and so does unlinking it first.
	GitHubFailureAnotherAccount GitHubFailureReason = "another_account"
	// GitHubFailureOther: anything else.
	GitHubFailureOther GitHubFailureReason = "other"
)

// GitHubError carries why a GitHub step failed and the HTTP status GitHub
// answered (0 when GitHub was not reached or did not answer the step). It
// unwraps to the error it classifies, so errors.Is keeps working on the
// domain sentinels. It holds no response body, token, code or state.
type GitHubError struct {
	Reason GitHubFailureReason
	Status int
	Err    error
}

func (e *GitHubError) Error() string {
	cause := "GitHub request failed"
	if e.Err != nil {
		cause = e.Err.Error()
	}
	if e.Status != 0 {
		return fmt.Sprintf("%s (GitHub HTTP %d)", cause, e.Status)
	}
	return cause
}

func (e *GitHubError) Unwrap() error { return e.Err }

// GitHubFailureOf classifies an error of a GitHub connection step. A
// GitHubError that names a reason is taken as it is; one that does not is
// classified by GitHub's status; any other error by its domain sentinel.
func GitHubFailureOf(err error) (GitHubFailureReason, int) {
	if err == nil {
		return "", 0
	}
	var failure *GitHubError
	if errors.As(err, &failure) {
		if failure.Reason != "" {
			return failure.Reason, failure.Status
		}
		switch {
		case failure.Status == 0 || failure.Status == 429 || failure.Status >= 500:
			return GitHubFailureUnavailable, failure.Status
		case failure.Status == 404 || failure.Status == 403:
			return GitHubFailureInstallation, failure.Status
		}
		return GitHubFailureOther, failure.Status
	}
	switch {
	case errors.Is(err, ErrConflict):
		return GitHubFailureChanged, 0
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrNotFound):
		return GitHubFailureInstallation, 0
	}
	return GitHubFailureOther, 0
}
