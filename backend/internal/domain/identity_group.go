package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Groups of an identity provider. A group is what another service says about
// people: who is in it, by that service's own name for them. By itself it gives
// nobody access; what an owner maps it to does (identity_group_access.go).

// IdentityGroupSource is the service a group comes from.
type IdentityGroupSource string

// IdentityGroupSCIM is a group an enterprise's identity provider sends over
// SCIM 2.0 (RFC 7643 §4.2). Its members are the IDs of provisioned
// identities (SCIMUser.ID), and its SourceID the provider's externalId, which
// may be empty.
const IdentityGroupSCIM IdentityGroupSource = "scim"

// IdentityGroupGitHub is a team of the GitHub organization that one of the
// enterprise's organizations is connected to. Its members are the numeric IDs
// of GitHub accounts, as text, and its SourceID the team's.
const IdentityGroupGitHub IdentityGroupSource = "github"

const (
	// SCIMMaxGroups is how many SCIM groups an enterprise holds.
	SCIMMaxGroups = 1000
	// SCIMMaxGroupMembers is how many members a group has.
	SCIMMaxGroupMembers = 5000
	// SCIMMaxGroupBody is the largest request body for a group, in bytes: a
	// full group with every member's name fits.
	SCIMMaxGroupBody = 1 << 20
	// SCIMMaxGroupOperations is the most operations a PATCH of a group
	// holds: Okta sends one operation for each member it removes.
	SCIMMaxGroupOperations = 1000
	// SCIMMaxListedMembers is how many members one page of groups holds in
	// all. A page that would hold more ends earlier, and says so in
	// itemsPerPage.
	SCIMMaxListedMembers = 20000
)

type IdentityGroup struct {
	ID           string
	EnterpriseID string
	// OrganizationID is set for a GitHub team, EnterpriseID for others.
	OrganizationID string
	Source         IdentityGroupSource
	SourceID       string
	DisplayName    string
	// Members is sorted and has no repeats. nil: not read.
	Members   []string
	Version   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func ValidateIdentityGroupID(id string) error { return validatePrefixedHexID(id, "idgrp_", 32) }

// ETag is the resource's weak entity tag (RFC 7644 §3.14).
func (g IdentityGroup) ETag() string { return scimETag(g.Version) }

// MatchesETag says whether an If-Match header admits the current version.
func (g IdentityGroup) MatchesETag(ifMatch string) bool { return scimMatchesETag(g.Version, ifMatch) }

// Validate checks the attributes the provider sets.
func (g IdentityGroup) Validate() error {
	if err := scimText("displayName", g.DisplayName, 256, true); err != nil {
		return err
	}
	if err := scimText("externalId", g.SourceID, 512, false); err != nil {
		return err
	}
	if g.SourceID != strings.TrimSpace(g.SourceID) {
		return scimInvalid("invalidValue", "externalId has no leading or trailing spaces")
	}
	if len(g.Members) > SCIMMaxGroupMembers {
		return scimInvalid("invalidValue", "a group has at most %d members", SCIMMaxGroupMembers)
	}
	return nil
}

// MembersChanged answers who joined and who left from old to g.
func (g IdentityGroup) MembersChanged(old IdentityGroup) (added, removed []string) {
	was, is := scimMemberSet(old.Members), scimMemberSet(g.Members)
	for _, member := range g.Members {
		if !was[member] {
			added = append(added, member)
		}
	}
	for _, member := range old.Members {
		if !is[member] {
			removed = append(removed, member)
		}
	}
	return added, removed
}

func scimMemberSet(members []string) map[string]bool {
	set := make(map[string]bool, len(members))
	for _, member := range members {
		set[member] = true
	}
	return set
}

func scimMemberList(set map[string]bool) []string {
	members := make([]string, 0, len(set))
	for member := range set {
		members = append(members, member)
	}
	slices.Sort(members)
	return members
}

// SCIMGroupResource is the wire form of a Group (RFC 7643 §4.2). Members is
// left out when it was not read, and an empty list for an empty group.
type SCIMGroupResource struct {
	Schemas     []string          `json:"schemas"`
	ID          string            `json:"id"`
	ExternalID  string            `json:"externalId,omitempty"`
	DisplayName string            `json:"displayName"`
	Members     []SCIMGroupMember `json:"members,omitzero"`
	Meta        SCIMMetadata      `json:"meta"`
}

type SCIMGroupMember struct {
	Value string `json:"value"`
	Ref   string `json:"$ref"`
	Type  string `json:"type"`
}

// SCIMResource is the group as SCIM answers it; base is the enterprise's
// SCIM base URL.
func (g IdentityGroup) SCIMResource(base string) SCIMGroupResource {
	r := SCIMGroupResource{Schemas: []string{SCIMSchemaGroup}, ID: g.ID, ExternalID: g.SourceID, DisplayName: g.DisplayName,
		Meta: SCIMMetadata{ResourceType: "Group", Created: g.CreatedAt, LastModified: g.UpdatedAt, Location: base + "/Groups/" + g.ID, Version: g.ETag()}}
	if g.Members != nil {
		r.Members = make([]SCIMGroupMember, 0, len(g.Members))
		for _, member := range g.Members {
			r.Members = append(r.Members, SCIMGroupMember{Value: member, Ref: base + "/Users/" + member, Type: "User"})
		}
	}
	return r
}

// SCIMGroupInput is the body of a POST or PUT of a group. An attribute the
// provider left out is nil: a PUT keeps it, so that a rename that does not
// list the members never empties the group.
type SCIMGroupInput struct {
	DisplayName string
	ExternalID  *string
	Members     []string
}

// ParseSCIMGroup reads the body of a POST or PUT. Attributes CXTHub does not
// keep are ignored.
func ParseSCIMGroup(raw []byte) (SCIMGroupInput, error) {
	var fields map[string]json.RawMessage
	if err := scimDecode(raw, &fields); err != nil {
		return SCIMGroupInput{}, err
	}
	if schemas, ok := scimField(fields, "schemas"); ok {
		var list []string
		if json.Unmarshal(schemas, &list) != nil || !scimContains(list, SCIMSchemaGroup) {
			return SCIMGroupInput{}, scimInvalid("invalidValue", "schemas must include %s", SCIMSchemaGroup)
		}
	}
	var in SCIMGroupInput
	for key, value := range fields {
		attr, _ := scimPath(key)
		switch attr {
		case "displayname":
			name, err := scimString("displayName", value)
			if err != nil {
				return SCIMGroupInput{}, err
			}
			in.DisplayName = name
		case "externalid":
			id, err := scimString("externalId", value)
			if err != nil {
				return SCIMGroupInput{}, err
			}
			in.ExternalID = &id
		case "members":
			members, err := scimMembers(value, true)
			if err != nil {
				return SCIMGroupInput{}, err
			}
			in.Members = scimMemberList(scimMemberSet(members))
		}
	}
	return in, in.Apply(IdentityGroup{}).Validate()
}

// Apply answers g with the attributes the provider sent.
func (in SCIMGroupInput) Apply(g IdentityGroup) IdentityGroup {
	g.DisplayName = in.DisplayName
	if in.ExternalID != nil {
		g.SourceID = *in.ExternalID
	}
	if in.Members != nil {
		g.Members = in.Members
	}
	return g
}

// scimMembers reads a list of members, or one member: the IDs of
// provisioned identities. strict refuses what cannot be one, a group
// included; a removal only skips it, because it is no member.
func scimMembers(value json.RawMessage, strict bool) ([]string, error) {
	type member struct {
		Value string `json:"value"`
		Type  string `json:"type"`
	}
	var list []member
	if json.Unmarshal(value, &list) != nil {
		var one member
		if json.Unmarshal(value, &one) != nil {
			return nil, scimInvalid("invalidValue", "members is a list of objects with a value")
		}
		list = []member{one}
	}
	ids := make([]string, 0, len(list))
	for _, m := range list {
		if strings.EqualFold(m.Type, "Group") || ValidateIdentityGroupID(m.Value) == nil {
			if strict {
				return nil, scimInvalid("invalidValue", "a group cannot be a member of a group; send the people in it")
			}
			continue
		}
		if ValidateSCIMUserID(m.Value) != nil {
			if strict {
				return nil, scimInvalid("invalidValue", "a member's value is the id of a User of this SCIM service")
			}
			continue
		}
		ids = append(ids, m.Value)
	}
	return ids, nil
}

// ParseSCIMGroupPatch reads the body of a PATCH of a group.
func ParseSCIMGroupPatch(raw []byte) ([]SCIMPatchOperation, error) {
	return parseSCIMPatch(raw, SCIMMaxGroupOperations)
}

// ApplySCIMGroupPatch applies the operations to a copy of g, all or none.
// Supported paths are displayName, externalId, members and
// members[value eq "..."] (remove); other attributes are ignored. A remove
// of members takes out the members its value lists (as Microsoft Entra ID
// sends it), or every member when it has no value (RFC 7644 §3.5.2.2).
func ApplySCIMGroupPatch(g IdentityGroup, ops []SCIMPatchOperation) (IdentityGroup, error) {
	next, members := g, scimMemberSet(g.Members)
	for _, op := range ops {
		if op.Path == "" {
			var fields map[string]json.RawMessage
			if err := scimDecode(op.Value, &fields); err != nil {
				return g, scimInvalid("invalidValue", "an operation without a path has an object value")
			}
			for key, value := range fields {
				attr, sub := scimPath(key)
				if err := next.patch(members, op.Op, attr, sub, value); err != nil {
					return g, err
				}
			}
			continue
		}
		attr, sub := scimPath(op.Path)
		if err := next.patch(members, op.Op, attr, sub, op.Value); err != nil {
			return g, err
		}
	}
	next.Members = scimMemberList(members)
	return next, next.Validate()
}

func (g *IdentityGroup) patch(members map[string]bool, op, attr, sub string, value json.RawMessage) error {
	switch attr {
	case "displayname":
		if op == "remove" {
			return scimInvalid("mutability", "displayName cannot be removed")
		}
		name, err := scimString("displayName", value)
		g.DisplayName = name
		return err
	case "externalid":
		if op == "remove" {
			g.SourceID = ""
			return nil
		}
		id, err := scimString("externalId", value)
		g.SourceID = id
		return err
	case "members":
		return scimPatchMembers(members, op, sub, value)
	}
	return nil
}

func scimPatchMembers(members map[string]bool, op, sub string, value json.RawMessage) error {
	if sub != "" {
		filter, ended := strings.CutSuffix(strings.TrimPrefix(sub, "["), "]")
		if op != "remove" || !strings.HasPrefix(sub, "[") || !ended {
			return scimInvalid("invalidPath", "only members, and remove with members[value eq \"...\"], are supported")
		}
		attr, id, err := parseSCIMEq(filter)
		if err != nil || attr != "value" {
			return scimInvalid("invalidPath", "only members[value eq \"...\"] is supported")
		}
		delete(members, id)
		return nil
	}
	none := len(value) == 0 || string(value) == "null"
	if op == "remove" && none {
		clear(members)
		return nil
	}
	var ids []string
	if !none {
		var err error
		if ids, err = scimMembers(value, op != "remove"); err != nil {
			return err
		}
	}
	if op == "replace" {
		clear(members)
	}
	for _, id := range ids {
		if op == "remove" {
			delete(members, id)
		} else {
			members[id] = true
		}
	}
	return nil
}

// ParseSCIMGroupFilter reads the filter parameter of a list of groups.
func ParseSCIMGroupFilter(filter string) (SCIMFilter, error) {
	if strings.TrimSpace(filter) == "" {
		return SCIMFilter{}, nil
	}
	attr, value, err := parseSCIMEq(filter)
	if err != nil {
		return SCIMFilter{}, err
	}
	switch attr {
	case "displayname", "externalid", "id":
		return SCIMFilter{Attribute: attr, Value: value}, nil
	}
	return SCIMFilter{}, scimInvalid("invalidFilter", "only displayName, externalId or id eq \"value\" is supported")
}

// SCIMWantsMembers says whether an answer holds a group's members (RFC 7644
// §3.9): not when excludedAttributes names them, nor when attributes names
// others only.
func SCIMWantsMembers(attributes, excludedAttributes string) bool {
	// "members.display" asks for the members; excluding it leaves out only
	// that part of each, which an answer never has.
	named := func(list string, parts bool) bool {
		for _, name := range strings.Split(list, ",") {
			if attr, sub := scimPath(name); attr == "members" && (parts || sub == "") {
				return true
			}
		}
		return false
	}
	if named(excludedAttributes, false) {
		return false
	}
	return strings.TrimSpace(attributes) == "" || named(attributes, true)
}
