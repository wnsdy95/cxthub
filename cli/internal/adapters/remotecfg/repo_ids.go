package remotecfg

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A repository's content ID never changes. cxt setup is given it by the
// server with the address the repository has now; when that address is not
// the one the ID was derived from (the repository moved, or its address was
// another repository's before), the ID is kept here, under the address, in
// repo_ids. A remote without a kept ID derives it from its address
// (RepoIDFor), as every earlier cxt does.

func keptRepoIDs(fields map[string]json.RawMessage) (map[string]string, error) {
	ids := map[string]string{}
	raw, exists := fields["repo_ids"]
	if !exists {
		return ids, nil
	}
	if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
		return nil, fmt.Errorf("invalid repo_ids in .cxt/config")
	}
	for remote, id := range ids {
		canonical, err := CanonicalURL(remote)
		if err != nil || canonical != remote || domain.ValidateContentHash(id) != nil {
			return nil, fmt.Errorf("invalid repo_ids in .cxt/config")
		}
	}
	return ids, nil
}

// RepoID is the content ID of the repository a remote address is connected
// to: the one the server gave and cxt keeps, or else the one the address
// derives.
func (o Observation) RepoID(remote string) (domain.ContentHash, error) {
	canonical, err := CanonicalURL(remote)
	if err != nil {
		return "", err
	}
	fields, err := o.fields()
	if err != nil {
		return "", err
	}
	ids, err := keptRepoIDs(fields)
	if err != nil {
		return "", err
	}
	if id, ok := ids[canonical]; ok {
		return domain.ContentHash(id), nil
	}
	return RepoIDFor(canonical), nil
}

// RepoIDOf is Observation.RepoID read from the configuration at root.
func RepoIDOf(ctx context.Context, root, remote string) (domain.ContentHash, error) {
	observed, err := Observe(ctx, root)
	if err != nil {
		return "", err
	}
	return observed.RepoID(remote)
}

// keepRepoID records id for the remote address, or forgets one when the
// address derives id itself.
func keepRepoID(fields map[string]json.RawMessage, remote string, id domain.ContentHash) error {
	ids, err := keptRepoIDs(fields)
	if err != nil {
		return err
	}
	if id == "" || id == RepoIDFor(remote) {
		delete(ids, remote)
	} else {
		if err := domain.ValidateContentHash(string(id)); err != nil {
			return err
		}
		ids[remote] = string(id)
	}
	if len(ids) == 0 {
		delete(fields, "repo_ids")
		return nil
	}
	fields["repo_ids"], _ = json.Marshal(ids)
	return nil
}

// ForgetRepoID drops the content ID kept for a remote address: the address
// derives the repository's ID again.
func ForgetRepoID(ctx context.Context, expected Observation, remote string) error {
	canonical, err := CanonicalURL(remote)
	if err != nil {
		return err
	}
	return mutate(ctx, expected.root, &expected, func(fields map[string]json.RawMessage, _ Observation) error {
		return keepRepoID(fields, canonical, "")
	})
}
