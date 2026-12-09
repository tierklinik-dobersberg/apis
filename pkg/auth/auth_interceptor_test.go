package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bufbuild/connect-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	idmv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/idm/v1"
	_ "github.com/tierklinik-dobersberg/apis/gen/go/tkd/pbx3cx/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"
)

const (
	createMailbox = "/tkd.pbx3cx.v1.VoiceMailService/CreateMailbox"
	listMailboxes = "/tkd.pbx3cx.v1.VoiceMailService/ListMailboxes"
)

func roleResolver(ctx context.Context, id string) (*idmv1.Role, error) {
	return &idmv1.Role{Id: id, Name: id + "-name"}, nil
}

// call starts a test server serving procedure using the auth interceptor
// and calls it once. It returns the remote user seen by the handler.
func call(t *testing.T, reg *protoregistry.Files, procedure string, resolver RoleResolverFunc, usr RemoteUser) (*RemoteUser, error) {
	t.Helper()

	var seen *RemoteUser

	interceptor := NewAuthAnnotationInterceptor(reg, resolver, func(context.Context, connect.AnyRequest) (RemoteUser, error) {
		return usr, nil
	})

	mux := http.NewServeMux()
	mux.Handle(procedure, connect.NewUnaryHandler(procedure, func(ctx context.Context, _ *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
		seen = From(ctx)
		return connect.NewResponse(&emptypb.Empty{}), nil
	}, connect.WithInterceptors(interceptor)))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cli := connect.NewClient[emptypb.Empty, emptypb.Empty](srv.Client(), srv.URL+procedure)
	_, err := cli.CallUnary(context.Background(), connect.NewRequest(&emptypb.Empty{}))

	return seen, err
}

func TestAdminRequirement(t *testing.T) {
	reg := protoregistry.GlobalFiles

	_, err := call(t, reg, createMailbox, roleResolver, RemoteUser{})
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	_, err = call(t, reg, createMailbox, roleResolver, RemoteUser{ID: "user", RoleIDs: []string{"other"}})
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	usr, err := call(t, reg, createMailbox, roleResolver, RemoteUser{ID: "user", RoleIDs: []string{"idm_superuser"}})
	require.NoError(t, err)
	assert.True(t, usr.Admin)
	require.Len(t, usr.ResolvedRoles, 1)
}

func TestAdminFlagFromExtractorIsKept(t *testing.T) {
	// e.g. the service account used on the admin port of pkg/service.
	usr, err := call(t, protoregistry.GlobalFiles, createMailbox, roleResolver, RemoteUser{ID: "service-account", Admin: true})
	require.NoError(t, err)
	assert.True(t, usr.Admin)
}

func TestRequiredRequirement(t *testing.T) {
	_, err := call(t, protoregistry.GlobalFiles, listMailboxes, roleResolver, RemoteUser{})
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	usr, err := call(t, protoregistry.GlobalFiles, listMailboxes, roleResolver, RemoteUser{ID: "user"})
	require.NoError(t, err)
	assert.False(t, usr.Admin)
}

func TestUnknownMethod(t *testing.T) {
	_, err := call(t, protoregistry.GlobalFiles, "/tkd.pbx3cx.v1.VoiceMailService/DoesNotExist", roleResolver, RemoteUser{ID: "user"})
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))

	_, err = call(t, protoregistry.GlobalFiles, "/tkd.pbx3cx.v1.DoesNotExist/CreateMailbox", roleResolver, RemoteUser{ID: "user"})
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestRoleResolverHasDeadline(t *testing.T) {
	var hadDeadline bool

	_, err := call(t, protoregistry.GlobalFiles, listMailboxes, func(ctx context.Context, id string) (*idmv1.Role, error) {
		_, hadDeadline = ctx.Deadline()
		return nil, errors.New("not found")
	}, RemoteUser{ID: "user", RoleIDs: []string{"role"}})

	assert.Error(t, err)
	assert.True(t, hadDeadline, "role lookups must not block forever")
}

// newTestRegistry creates a registry containing test.v1.TestService with
// a single method Do using the given auth decorator.
func newTestRegistry(t *testing.T, pkg string, auth *commonv1.AuthDecorator) *protoregistry.Files {
	t.Helper()

	methodOpts := &descriptorpb.MethodOptions{}
	proto.SetExtension(methodOpts, commonv1.E_Auth, auth)

	fdp := &descriptorpb.FileDescriptorProto{
		Name:       proto.String(pkg + "/test.proto"),
		Package:    proto.String(pkg),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/empty.proto"},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("TestService"),
			Method: []*descriptorpb.MethodDescriptorProto{{
				Name:       proto.String("Do"),
				InputType:  proto.String(".google.protobuf.Empty"),
				OutputType: proto.String(".google.protobuf.Empty"),
				Options:    methodOpts,
			}},
		}},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	require.NoError(t, err)

	reg := new(protoregistry.Files)
	require.NoError(t, reg.RegisterFile(fd))

	return reg
}

func TestUnknownRequirementIsDenied(t *testing.T) {
	reg := newTestRegistry(t, "test.v1", &commonv1.AuthDecorator{Require: commonv1.AuthRequirement(99)})

	_, err := call(t, reg, "/test.v1.TestService/Do", roleResolver, RemoteUser{ID: "user"})
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestMethodLookupUsesFullServiceName(t *testing.T) {
	// two packages where one is a prefix of the other both define
	// TestService.Do with different requirements.
	reg := newTestRegistry(t, "test.v1", &commonv1.AuthDecorator{Require: commonv1.AuthRequirement_AUTH_REQ_UNSPECIFIED})

	strict := newTestRegistry(t, "test.v1.strict", &commonv1.AuthDecorator{Require: commonv1.AuthRequirement_AUTH_REQ_ADMIN})
	strict.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		require.NoError(t, reg.RegisterFile(fd))
		return true
	})

	_, err := call(t, reg, "/test.v1.strict.TestService/Do", roleResolver, RemoteUser{ID: "user"})
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	_, err = call(t, reg, "/test.v1.TestService/Do", roleResolver, RemoteUser{ID: "user"})
	assert.NoError(t, err)
}

