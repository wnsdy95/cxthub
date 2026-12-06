package domain

import "errors"

// ErrInvitationRequired: a person who is not a member of an organization
// becomes one only by accepting an invitation. An owner or admin invites;
// changing the role of someone who is not a member adds nobody.
var ErrInvitationRequired = errors.New("invite this person: they join the organization by accepting the invitation")
