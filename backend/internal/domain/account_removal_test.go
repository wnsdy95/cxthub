package domain

import "testing"

func TestDeletedAccountHandle(t *testing.T) {
	made := NewDeletedAccountHandle()
	for slug, want := range map[string]bool{made: true, "deleted-abcd1234": true, "deleted-zzzzzzzz": true, "deleted-abc": false, "deleted-abcd12345": false,
		"deleted-abc-1234": false, "deleted": false, "un-deleted-abcd1234": false, DeletedSlug("ns_1"): false} {
		if DeletedAccountHandle(slug) != want {
			t.Errorf("%s: %v", slug, !want)
		}
	}
	if !ValidNamespaceSlug(made) {
		t.Errorf("%s is no handle", made)
	}
	if (User{Username: made, Email: "a@example.test"}).AccountRemoved() || !(User{Username: made}).AccountRemoved() {
		t.Error("an account is removed when its address is gone too")
	}
}
