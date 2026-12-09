package privacy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	idmv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/idm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestCheckACL(t *testing.T) {
	user := &idmv1.User{Id: "owner", DisplayName: "name"}

	cases := []struct {
		name    string
		acl     *commonv1.PrivacyACL
		user    string
		roles   []string
		allowed bool
		err     bool
	}{
		{name: "no acl", acl: nil, allowed: true},
		{name: "owner", acl: &commonv1.PrivacyACL{OwnerFieldName: "id"}, user: "owner", allowed: true},
		{name: "other user", acl: &commonv1.PrivacyACL{OwnerFieldName: "id"}, user: "other"},
		{name: "allowed role", acl: &commonv1.PrivacyACL{OwnerFieldName: "id", AllowedRoles: []string{"admin"}}, user: "other", roles: []string{"user", "admin"}, allowed: true},
		{name: "other role", acl: &commonv1.PrivacyACL{AllowedRoles: []string{"admin"}}, roles: []string{"user"}},
		{name: "unknown owner field", acl: &commonv1.PrivacyACL{OwnerFieldName: "does_not_exist"}, user: "owner", err: true},
		{name: "owner path through scalar", acl: &commonv1.PrivacyACL{OwnerFieldName: "id.foo"}, user: "owner", err: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			allowed, err := checkACL(user, c.acl, c.user, c.roles)
			if c.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, c.allowed, allowed)
		})
	}
}

func TestCheckACLAnonymousIsNotOwnerOfUnownedMessage(t *testing.T) {
	// a message without owner must not be readable by an anonymous user
	// just because both IDs are empty.
	allowed, err := checkACL(&idmv1.User{}, &commonv1.PrivacyACL{OwnerFieldName: "id"}, "", nil)
	require.NoError(t, err)
	assert.False(t, allowed)
}

func TestApplyFieldMask(t *testing.T) {
	msg := &idmv1.User{Id: "id", DisplayName: "name", FirstName: "first"}
	applyFieldMask(msg, &commonv1.PrivacyACL{FieldMask: &fieldmaskpb.FieldMask{Paths: []string{"id"}}})
	assert.True(t, proto.Equal(&idmv1.User{Id: "id"}, msg))

	// without a field mask nothing is readable
	msg = &idmv1.User{Id: "id", DisplayName: "name", FirstName: "first"}
	assert.NotPanics(t, func() { applyFieldMask(msg, &commonv1.PrivacyACL{}) })
	assert.True(t, proto.Equal(&idmv1.User{}, msg))
}

func TestFilterAllowedFieldsAnonymous(t *testing.T) {
	msg := &idmv1.User{DisplayName: "name", FirstName: "first"}
	require.NoError(t, FilterAllowedFields(msg, "", nil))
	assert.Empty(t, msg.FirstName)
	assert.Equal(t, "name", msg.DisplayName)
}
