package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// SCIM 2.0 provisioning (RFC 7643, RFC 7644) of an enterprise. The identity
// provider provisions a SCIMUser: a provisioned identity, not an account.
// It names the provider's subject for a person (ExternalID) and the
// provider's user name. A CXTHub account is linked to it only by an OIDC or
// SAML binding in the same enterprise whose verified subject equals
// ExternalID; matching e-mail or user name never links an account. While the
// identity is active, its linked account is a member of the enterprise;
// deactivating or deleting the identity removes the account's memberships
// in the enterprise and its organizations, never the account or its data.

const (
	SCIMSchemaUser         = "urn:ietf:params:scim:schemas:core:2.0:User"
	SCIMSchemaGroup        = "urn:ietf:params:scim:schemas:core:2.0:Group"
	SCIMSchemaListResponse = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	SCIMSchemaPatchOp      = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	SCIMSchemaError        = "urn:ietf:params:scim:api:messages:2.0:Error"
	SCIMSchemaSPConfig     = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	SCIMSchemaResourceType = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	SCIMSchemaSchema       = "urn:ietf:params:scim:schemas:core:2.0:Schema"

	// SCIMTokenPrefix starts every SCIM bearer token.
	SCIMTokenPrefix = "cxtscim_"
	// SCIMActiveTokens is how many unrevoked tokens an enterprise holds.
	SCIMActiveTokens = 5
	// SCIMMaxResults is the largest page of a list.
	SCIMMaxResults = 100
	// SCIMMaxBody is the largest request body, in bytes.
	SCIMMaxBody = 64 << 10
	// SCIMMaxOperations is the most operations one PATCH holds.
	SCIMMaxOperations = 50
	// SCIMMaxEmails is the most e-mail addresses an identity keeps.
	SCIMMaxEmails = 10
)

// ErrSCIMUnavailable: this server keeps no SCIM provisioning (the FS store).
var ErrSCIMUnavailable = errors.New("SCIM provisioning unavailable")

// ErrSCIMPrecondition: an If-Match header names another version (412).
var ErrSCIMPrecondition = errors.New("the resource changed: If-Match does not match its current version")

// SCIMError is a SCIM protocol error (RFC 7644 §3.12): the HTTP status and,
// for 400 and 409, the scimType.
type SCIMError struct {
	Status int
	Type   string
	Detail string
}

func (e *SCIMError) Error() string { return e.Detail }

func scimInvalid(scimType, format string, args ...any) error {
	return &SCIMError{Status: http.StatusBadRequest, Type: scimType, Detail: fmt.Sprintf(format, args...)}
}

// SCIMToken is a bearer token of an enterprise's identity provider. The
// token itself is shown once; Hash is what is kept.
type SCIMToken struct {
	ID           string     `json:"id"`
	EnterpriseID string     `json:"enterprise_id"`
	Hash         string     `json:"-"`
	Name         string     `json:"name"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	RevokedBy    string     `json:"revoked_by,omitempty"`
}

// Actor names the token in audit events.
func (t SCIMToken) Actor() string { return "scim:" + t.ID }

func ValidateSCIMTokenID(id string) error { return validatePrefixedHexID(id, "scimtok_", 32) }
func ValidateSCIMUserID(id string) error  { return validatePrefixedHexID(id, "scimu_", 32) }

// NewSCIMToken returns a new token and the record that keeps its hash.
func NewSCIMToken(enterpriseID, name, createdBy string, now time.Time) (string, SCIMToken) {
	raw := SCIMTokenPrefix + NewID("") + NewID("")
	return raw, SCIMToken{ID: NewID("scimtok_"), EnterpriseID: enterpriseID, Hash: HashToken(raw), Name: name, CreatedBy: createdBy, CreatedAt: now}
}

// ValidSCIMTokenSyntax says whether raw could be a SCIM token, before any
// lookup.
func ValidSCIMTokenSyntax(raw string) bool {
	hex := strings.TrimPrefix(raw, SCIMTokenPrefix)
	if hex == raw || len(hex) != 64 {
		return false
	}
	for _, r := range hex {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// NormalizeSCIMTokenName trims a token's name: 1 to 100 printable characters.
func NormalizeSCIMTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 || !scimPrintable(name) {
		return "", fmt.Errorf("%w: a token's name is 1 to 100 printable characters", ErrValidation)
	}
	return name, nil
}

type SCIMName struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type SCIMEmail struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary bool   `json:"primary,omitempty"`
}

// SCIMProfile is what the provider sent beyond the identifiers, kept for
// display only.
type SCIMProfile struct {
	DisplayName string      `json:"displayName,omitempty"`
	Name        SCIMName    `json:"name,omitzero"`
	Emails      []SCIMEmail `json:"emails,omitempty"`
}

type SCIMUser struct {
	ID              string      `json:"id"`
	EnterpriseID    string      `json:"enterprise_id"`
	ExternalID      string      `json:"external_id"`
	UserName        string      `json:"user_name"`
	Active          bool        `json:"active"`
	Profile         SCIMProfile `json:"profile"`
	Version         int64       `json:"version"`
	LinkedUserID    string      `json:"linked_user_id,omitempty"`
	LinkedAt        *time.Time  `json:"linked_at,omitempty"`
	DeprovisionedAt *time.Time  `json:"deprovisioned_at,omitempty"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

// ETag is the resource's weak entity tag (RFC 7644 §3.14).
func (u SCIMUser) ETag() string { return scimETag(u.Version) }

// MatchesETag says whether an If-Match header admits the current version:
// an empty header or "*" always does.
func (u SCIMUser) MatchesETag(ifMatch string) bool { return scimMatchesETag(u.Version, ifMatch) }

func scimETag(version int64) string { return `W/"` + strconv.FormatInt(version, 10) + `"` }

func scimMatchesETag(version int64, ifMatch string) bool {
	ifMatch = strings.TrimSpace(ifMatch)
	if ifMatch == "" || ifMatch == "*" {
		return true
	}
	for _, tag := range strings.Split(ifMatch, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if tag == `"`+strconv.FormatInt(version, 10)+`"` {
			return true
		}
	}
	return false
}

func scimPrintable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func scimText(field, value string, max int, required bool) error {
	if required && strings.TrimSpace(value) == "" {
		return scimInvalid("invalidValue", "%s is required", field)
	}
	if utf8.RuneCountInString(value) > max || !scimPrintable(value) {
		return scimInvalid("invalidValue", "%s is at most %d printable characters", field, max)
	}
	return nil
}

// Validate checks the attributes the provider sets.
func (u SCIMUser) Validate() error {
	if err := scimText("userName", u.UserName, 256, true); err != nil {
		return err
	}
	if err := scimText("externalId", u.ExternalID, 512, true); err != nil {
		return err
	}
	if u.ExternalID != strings.TrimSpace(u.ExternalID) {
		return scimInvalid("invalidValue", "externalId has no leading or trailing spaces")
	}
	p := u.Profile
	for field, value := range map[string]string{"displayName": p.DisplayName, "name.formatted": p.Name.Formatted, "name.givenName": p.Name.GivenName, "name.familyName": p.Name.FamilyName} {
		if err := scimText(field, value, 256, false); err != nil {
			return err
		}
	}
	if len(p.Emails) > SCIMMaxEmails {
		return scimInvalid("invalidValue", "at most %d emails", SCIMMaxEmails)
	}
	for _, e := range p.Emails {
		if err := scimText("emails.value", e.Value, 320, true); err != nil {
			return err
		}
		if err := scimText("emails.type", e.Type, 32, false); err != nil {
			return err
		}
	}
	return nil
}

// UserNameKey is the user name as uniqueness compares it: RFC 7643 makes
// userName case-insensitive.
func (u SCIMUser) UserNameKey() string { return strings.ToLower(u.UserName) }

// SCIMUserResource is the wire form of a User (RFC 7643 §4.1).
type SCIMUserResource struct {
	Schemas     []string     `json:"schemas"`
	ID          string       `json:"id,omitempty"`
	ExternalID  string       `json:"externalId,omitempty"`
	UserName    string       `json:"userName"`
	DisplayName string       `json:"displayName,omitempty"`
	Name        *SCIMName    `json:"name,omitempty"`
	Emails      []SCIMEmail  `json:"emails,omitempty"`
	Active      bool         `json:"active"`
	Meta        SCIMMetadata `json:"meta"`
}

type SCIMMetadata struct {
	ResourceType string    `json:"resourceType"`
	Created      time.Time `json:"created"`
	LastModified time.Time `json:"lastModified"`
	Location     string    `json:"location"`
	Version      string    `json:"version"`
}

// Resource is the identity as SCIM answers it; base is the enterprise's
// SCIM base URL.
func (u SCIMUser) Resource(base string) SCIMUserResource {
	r := SCIMUserResource{Schemas: []string{SCIMSchemaUser}, ID: u.ID, ExternalID: u.ExternalID, UserName: u.UserName, DisplayName: u.Profile.DisplayName,
		Emails: u.Profile.Emails, Active: u.Active,
		Meta: SCIMMetadata{ResourceType: "User", Created: u.CreatedAt, LastModified: u.UpdatedAt, Location: base + "/Users/" + u.ID, Version: u.ETag()}}
	if u.Profile.Name != (SCIMName{}) {
		name := u.Profile.Name
		r.Name = &name
	}
	return r
}

// scimDecode reads one JSON value strictly enough: one value, no trailing
// data, numbers kept as written.
func scimDecode(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		return scimInvalid("invalidSyntax", "the body is not a JSON object: %v", err)
	}
	if d.More() {
		return scimInvalid("invalidSyntax", "the body holds more than one JSON value")
	}
	return nil
}

// ParseSCIMUser reads the body of a POST or PUT. Attributes outside the
// core User schema that CXTHub keeps (for example the enterprise extension
// or roles) are ignored; active defaults to true.
func ParseSCIMUser(raw []byte) (SCIMUser, error) {
	var fields map[string]json.RawMessage
	if err := scimDecode(raw, &fields); err != nil {
		return SCIMUser{}, err
	}
	u := SCIMUser{Active: true}
	if schemas, ok := scimField(fields, "schemas"); ok {
		var list []string
		if json.Unmarshal(schemas, &list) != nil || !scimContains(list, SCIMSchemaUser) {
			return SCIMUser{}, scimInvalid("invalidValue", "schemas must include %s", SCIMSchemaUser)
		}
	}
	for key, value := range fields {
		attr := strings.ToLower(strings.TrimPrefix(strings.ToLower(key), strings.ToLower(SCIMSchemaUser)+":"))
		if attr == "schemas" || attr == "id" || attr == "meta" {
			continue
		}
		if err := u.set(attr, "", value); err != nil {
			return SCIMUser{}, err
		}
	}
	return u, u.Validate()
}

func scimField(fields map[string]json.RawMessage, name string) (json.RawMessage, bool) {
	for key, value := range fields {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return nil, false
}

func scimContains(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

func scimString(field string, value json.RawMessage) (string, error) {
	if string(value) == "null" {
		return "", nil
	}
	var s string
	if json.Unmarshal(value, &s) != nil {
		return "", scimInvalid("invalidValue", "%s is a string", field)
	}
	return s, nil
}

// scimBool reads a boolean; Microsoft Entra ID sends "True" and "False" as
// strings in PATCH.
func scimBool(field string, value json.RawMessage) (bool, error) {
	var b bool
	if json.Unmarshal(value, &b) == nil {
		return b, nil
	}
	var s string
	if json.Unmarshal(value, &s) == nil {
		switch strings.ToLower(s) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return false, scimInvalid("invalidValue", "%s is a boolean", field)
}

// set applies one attribute; sub is a sub-attribute of name (name.givenName)
// or an e-mail selector already resolved by the caller. Unknown attributes
// are ignored.
func (u *SCIMUser) set(attr, sub string, value json.RawMessage) error {
	var err error
	switch attr {
	case "username":
		u.UserName, err = scimString("userName", value)
	case "externalid":
		u.ExternalID, err = scimString("externalId", value)
	case "active":
		if string(value) == "null" {
			return scimInvalid("invalidValue", "active is a boolean")
		}
		u.Active, err = scimBool("active", value)
	case "displayname":
		u.Profile.DisplayName, err = scimString("displayName", value)
	case "name":
		if sub != "" {
			return u.setName(sub, value)
		}
		if string(value) == "null" {
			u.Profile.Name = SCIMName{}
			return nil
		}
		var parts map[string]json.RawMessage
		if json.Unmarshal(value, &parts) != nil {
			return scimInvalid("invalidValue", "name is an object")
		}
		for key, part := range parts {
			if err := u.setName(strings.ToLower(key), part); err != nil {
				return err
			}
		}
	case "emails":
		if string(value) == "null" {
			u.Profile.Emails = nil
			return nil
		}
		var emails []SCIMEmail
		if json.Unmarshal(value, &emails) != nil {
			return scimInvalid("invalidValue", "emails is a list of objects with a value")
		}
		u.Profile.Emails = emails
	}
	return err
}

func (u *SCIMUser) setName(sub string, value json.RawMessage) error {
	s, err := scimString("name."+sub, value)
	if err != nil {
		return err
	}
	switch sub {
	case "formatted":
		u.Profile.Name.Formatted = s
	case "givenname":
		u.Profile.Name.GivenName = s
	case "familyname":
		u.Profile.Name.FamilyName = s
	}
	return nil
}

// SCIMPatchOperation is one operation of a PATCH (RFC 7644 §3.5.2).
type SCIMPatchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

// ParseSCIMPatch reads the body of a PATCH of a User.
func ParseSCIMPatch(raw []byte) ([]SCIMPatchOperation, error) {
	return parseSCIMPatch(raw, SCIMMaxOperations)
}

func parseSCIMPatch(raw []byte, limit int) ([]SCIMPatchOperation, error) {
	var body struct {
		Schemas    []string             `json:"schemas"`
		Operations []SCIMPatchOperation `json:"Operations"`
	}
	if err := scimDecode(raw, &body); err != nil {
		return nil, err
	}
	if !scimContains(body.Schemas, SCIMSchemaPatchOp) {
		return nil, scimInvalid("invalidValue", "schemas must include %s", SCIMSchemaPatchOp)
	}
	if len(body.Operations) == 0 || len(body.Operations) > limit {
		return nil, scimInvalid("invalidValue", "a PATCH holds 1 to %d operations", limit)
	}
	for i := range body.Operations {
		op := &body.Operations[i]
		op.Op = strings.ToLower(op.Op)
		if op.Op != "add" && op.Op != "replace" && op.Op != "remove" {
			return nil, scimInvalid("invalidSyntax", "op is add, replace or remove")
		}
		if op.Op != "remove" && len(op.Value) == 0 {
			return nil, scimInvalid("invalidSyntax", "%s needs a value", op.Op)
		}
		if op.Op == "remove" && op.Path == "" {
			return nil, scimInvalid("noTarget", "remove needs a path")
		}
	}
	return body.Operations, nil
}

// ApplySCIMPatch applies the operations to a copy of u, all or none.
// Supported paths are the attributes CXTHub keeps: userName, externalId,
// active, displayName, name and its sub-attributes, emails and
// emails[type eq "..."].value; others are ignored. userName and externalId
// cannot be removed.
func ApplySCIMPatch(u SCIMUser, ops []SCIMPatchOperation) (SCIMUser, error) {
	next := u
	next.Profile.Emails = append([]SCIMEmail(nil), u.Profile.Emails...)
	for _, op := range ops {
		if op.Path == "" {
			var fields map[string]json.RawMessage
			if err := scimDecode(op.Value, &fields); err != nil {
				return u, scimInvalid("invalidValue", "an operation without a path has an object value")
			}
			for key, value := range fields {
				attr, sub := scimPath(key)
				if err := next.patch(op.Op, attr, sub, value); err != nil {
					return u, err
				}
			}
			continue
		}
		attr, sub := scimPath(op.Path)
		if attr == "emails" && strings.Contains(sub, "[") {
			if err := next.patchEmail(op.Op, sub, op.Value); err != nil {
				return u, err
			}
			continue
		}
		if err := next.patch(op.Op, attr, sub, op.Value); err != nil {
			return u, err
		}
	}
	return next, next.Validate()
}

// scimPath splits a path into its attribute and the rest, both lower-case
// except a filter's value: "name.givenName" is ("name", "givenname");
// `emails[type eq "work"].value` is ("emails", `[type eq "work"].value`).
func scimPath(path string) (string, string) {
	path = strings.TrimSpace(path)
	for _, schema := range []string{SCIMSchemaUser, SCIMSchemaGroup} {
		if len(path) > len(schema) && path[len(schema)] == ':' && strings.EqualFold(path[:len(schema)], schema) {
			path = path[len(schema)+1:]
			break
		}
	}
	if i := strings.IndexByte(path, '['); i >= 0 {
		return strings.ToLower(path[:i]), path[i:]
	}
	if i := strings.IndexByte(path, '.'); i >= 0 {
		return strings.ToLower(path[:i]), strings.ToLower(path[i+1:])
	}
	return strings.ToLower(path), ""
}

func (u *SCIMUser) patch(op, attr, sub string, value json.RawMessage) error {
	if op == "remove" {
		switch attr {
		case "username", "externalid":
			return scimInvalid("mutability", "%s cannot be removed", attr)
		case "active":
			return scimInvalid("mutability", "active cannot be removed; replace it with false")
		}
		value = json.RawMessage("null")
	}
	if attr == "emails" && op == "add" && sub == "" {
		var emails []SCIMEmail
		if json.Unmarshal(value, &emails) != nil {
			return scimInvalid("invalidValue", "emails is a list of objects with a value")
		}
		u.Profile.Emails = append(u.Profile.Emails, emails...)
		return nil
	}
	return u.set(attr, sub, value)
}

// patchEmail handles emails[type eq "work"].value and emails[type eq "work"].
func (u *SCIMUser) patchEmail(op, selector string, value json.RawMessage) error {
	end := strings.IndexByte(selector, ']')
	if end < 0 {
		return scimInvalid("invalidPath", "an unterminated filter in the path")
	}
	filter, rest := selector[1:end], strings.ToLower(strings.TrimPrefix(selector[end+1:], "."))
	attr, want, err := parseSCIMEq(filter)
	if err != nil || attr != "type" {
		return scimInvalid("invalidPath", "only emails[type eq \"...\"] is supported")
	}
	if rest != "" && rest != "value" {
		return nil
	}
	index := -1
	for i, e := range u.Profile.Emails {
		if strings.EqualFold(e.Type, want) {
			index = i
			break
		}
	}
	if op == "remove" {
		if index >= 0 {
			u.Profile.Emails = append(u.Profile.Emails[:index], u.Profile.Emails[index+1:]...)
		}
		return nil
	}
	var email SCIMEmail
	if rest == "value" {
		s, err := scimString("emails.value", value)
		if err != nil {
			return err
		}
		email = SCIMEmail{Value: s, Type: want}
		if index >= 0 {
			email.Primary = u.Profile.Emails[index].Primary
		}
	} else if json.Unmarshal(value, &email) != nil {
		return scimInvalid("invalidValue", "an e-mail is an object with a value")
	}
	if index >= 0 {
		u.Profile.Emails[index] = email
	} else {
		u.Profile.Emails = append(u.Profile.Emails, email)
	}
	return nil
}

// SCIMFilter is the one filter a list supports: attribute eq value, on
// userName (a User), displayName (a Group), externalId or id.
type SCIMFilter struct {
	Attribute string // "username", "displayname", "externalid", "id" or ""
	Value     string
}

// ParseSCIMFilter reads a list's filter parameter.
func ParseSCIMFilter(filter string) (SCIMFilter, error) {
	if strings.TrimSpace(filter) == "" {
		return SCIMFilter{}, nil
	}
	attr, value, err := parseSCIMEq(filter)
	if err != nil {
		return SCIMFilter{}, err
	}
	switch attr {
	case "username", "externalid", "id":
		return SCIMFilter{Attribute: attr, Value: value}, nil
	}
	return SCIMFilter{}, scimInvalid("invalidFilter", "only userName, externalId or id eq \"value\" is supported")
}

// parseSCIMEq reads `attribute eq "value"`; the attribute is answered in
// lower case, without its schema's prefix.
func parseSCIMEq(filter string) (string, string, error) {
	filter = strings.TrimSpace(filter)
	fields := strings.SplitN(filter, " ", 3)
	if len(fields) != 3 || !strings.EqualFold(fields[1], "eq") {
		return "", "", scimInvalid("invalidFilter", "only attribute eq \"value\" is supported")
	}
	var value string
	if err := json.Unmarshal([]byte(strings.TrimSpace(fields[2])), &value); err != nil {
		return "", "", scimInvalid("invalidFilter", "the value is a quoted string")
	}
	attr, _ := scimPath(fields[0])
	return attr, value, nil
}

// SCIMIdentityView is a provisioned identity as the enterprise's owners and
// admins see it in settings.
type SCIMIdentityView struct {
	ID              string     `json:"id"`
	UserName        string     `json:"user_name"`
	DisplayName     string     `json:"display_name,omitempty"`
	Active          bool       `json:"active"`
	State           string     `json:"state"` // pending, linked, deactivated
	LinkedUser      *User      `json:"linked_user,omitempty"`
	LinkedAt        *time.Time `json:"linked_at,omitempty"`
	DeprovisionedAt *time.Time `json:"deprovisioned_at,omitempty"`
	// RemainingAccess lists what a deactivated identity's account still
	// holds in the enterprise, which deprovisioning did not remove: the
	// last owner of the enterprise or an organization, or the creator of a
	// repository in one of its organizations.
	RemainingAccess []string  `json:"remaining_access,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SCIMView is the enterprise's SCIM settings.
type SCIMView struct {
	Available  bool               `json:"available"`
	BaseURL    string             `json:"base_url,omitempty"`
	JoinURL    string             `json:"join_url,omitempty"`
	Tokens     []SCIMToken        `json:"tokens"`
	Identities []SCIMIdentityView `json:"identities"`
	Total      int                `json:"total"`
}
