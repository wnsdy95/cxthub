package domain

import (
	"errors"
)

var ErrFederationUnavailable = errors.New("enterprise identity connection unavailable")
var ErrVerifiedDomainRequired = errors.New("verify or renew this Enterprise domain before using its identity connection")
var ErrRecentIdentityLogin = errors.New("sign in to CXTHub again before linking an external identity for the first time")

// Server domain sentinel errors. Mapped from sync protocol error codes/HTTP status at delivery/http boundary.

// ErrNotFound indicates the absence of repo/snapshot/doc/ref (404).
var ErrNotFound = errors.New("not found")

// ErrIntegrity indicates an integrity violation (422 integrity_violation).
var ErrIntegrity = errors.New("integrity violation")

// ErrRefConflict indicates a mismatch in ref CAS expected (concurrent update) (409).
var ErrRefConflict = errors.New("ref conflict")

// ErrUnauthorized indicates an invalid or missing token (401).
var ErrUnauthorized = errors.New("unauthorized")

// ErrForbidden indicates authentication is valid but permission is denied (403). Example: repository non-member.
var ErrForbidden = errors.New("forbidden")

var ErrBreakGlassAuditUnavailable = errors.New("break-glass audit unavailable")

// ErrConflict indicates a duplicate creation/state conflict (409). Example: already used invite, occupied username.
var ErrConflict = errors.New("conflict")

// ErrValidation indicates an input format violation (422). Example: invalid slug username, incorrect visibility.
var ErrValidation = errors.New("validation")

// ErrConversationKept indicates a session report without its conversation
// was not taken over a stored report with one (409 conversation_kept). It
// always comes with ErrConflict. The stored report and its conversation stay;
// the client sends the report again once it can send the conversation too.
var ErrConversationKept = errors.New("the server keeps this session's conversation, which this report does not carry")

// ErrContentNotHeld indicates a session report names a conversation document
// the repository does not hold (422 content_not_held). It always comes with
// ErrValidation. A client that named a part it uploaded in an earlier run, and
// did not upload again, uploads the whole conversation again.
var ErrContentNotHeld = errors.New("a content document is not in this repository")

// ErrUnsupportedCIRVersion requires a peer upgrade before a document can be
// transferred without changing its content hash.
var ErrUnsupportedCIRVersion = errors.New("unsupported CIR version")

// ErrGitOriginMismatch indicates an attempt to connect to cxthub repo from a different folder with a different git origin (409 git_origin_mismatch). Onboarding safety measure.
var ErrGitOriginMismatch = errors.New("git origin mismatch")

// ErrStorageLimit rejects net growth while preserving existing read access.
var ErrStorageLimit = errors.New("storage limit reached; existing context remains readable")
var ErrUsageUnavailable = errors.New("storage reporting is unavailable")
var ErrDomainVerificationUnavailable = errors.New("domain verification requires transactional storage and a working DNS resolver")

// ErrRepoAddressTaken refuses a clone whose connection address now names
// another repository (409 repo_address_taken). The repository it uploaded to
// keeps everything; the clone connects again at that repository's address.
var ErrRepoAddressTaken = errors.New("this connection address now belongs to another repository")

// ErrClientUpdateRequired refuses a connection only a newer cxt can keep (409
// client_update_required): the repository's content ID is not the hash of its
// address, and an older cxt derives the ID from the address.
var ErrClientUpdateRequired = errors.New("connecting this repository needs a newer cxt")

// ErrRepositoryAddressInUse refuses a repository name that is the old address
// of a repository that moved away (409 repository_address_in_use). Taking the
// address over, when asked, ends the old address's redirect.
var ErrRepositoryAddressInUse = errors.New("this address is the old address of a repository that moved")

// ErrBillingRefundUnavailable is a payment the provider no longer refunds (it
// is too old, or was refunded already): the operator refunds it by hand.
var ErrBillingRefundUnavailable = errors.New("the payment provider no longer refunds this payment")

// ErrEnterpriseCredentialRequired refuses a repository request whose credential
// does not pass the owning Enterprise's Require SSO (and Require MFA) policy.
var ErrEnterpriseCredentialRequired = errors.New("this repository's Enterprise requires a verified single sign-on credential")

// ErrOwnerRecoveryRequired refuses turning on an enforced identity policy while
// no Enterprise owner holds a saved recovery code: an identity-provider outage
// would then leave nobody able to turn it off.
var ErrOwnerRecoveryRequired = errors.New("save an owner recovery code first: an owner of the Enterprise must hold one before Require SSO is turned on")
