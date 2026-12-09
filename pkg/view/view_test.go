package view

import (
	"testing"

	"github.com/stretchr/testify/assert"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	idmv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/idm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestApply(t *testing.T) {
	newUser := func() *idmv1.User {
		return &idmv1.User{Id: "id", DisplayName: "name", FirstName: "first"}
	}

	msg := newUser()
	assert.NotPanics(t, func() { Apply(msg, nil) })
	assert.True(t, proto.Equal(newUser(), msg))

	msg = newUser()
	Apply(msg, &commonv1.View{})
	assert.True(t, proto.Equal(newUser(), msg))

	msg = newUser()
	Apply(msg, &commonv1.View{FieldMask: &fieldmaskpb.FieldMask{Paths: []string{"id"}}})
	assert.True(t, proto.Equal(&idmv1.User{Id: "id"}, msg))

	msg = newUser()
	Apply(msg, &commonv1.View{Prune: true, FieldMask: &fieldmaskpb.FieldMask{Paths: []string{"id"}}})
	assert.True(t, proto.Equal(&idmv1.User{DisplayName: "name", FirstName: "first"}, msg))

	list := []*idmv1.User{newUser(), newUser()}
	ApplyList(list, &commonv1.View{FieldMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}}})
	for _, u := range list {
		assert.True(t, proto.Equal(&idmv1.User{DisplayName: "name"}, u))
	}
}
