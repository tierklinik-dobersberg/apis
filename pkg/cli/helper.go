package cli

import (
	"errors"
	"fmt"

	"github.com/bufbuild/connect-go"
	idmv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/idm/v1"
)

// ResolveRole tries to load a IDM role either by ID or by Name. If the role does
// not exist a nil result and a nil error is returned. Otherwise, either the role or
// any other error is returned.
func (root *Root) ResolveRole(roleNameOrId string) (*idmv1.Role, error) {
	cli := root.Roles()

	role, err := cli.GetRole(root.Context(), connect.NewRequest(&idmv1.GetRoleRequest{
		Search: &idmv1.GetRoleRequest_Id{
			Id: roleNameOrId,
		},
	}))

	var cerr *connect.Error
	if err == nil {
		return role.Msg.Role, nil
	} else if !errors.As(err, &cerr) || cerr.Code() != connect.CodeNotFound {
		return nil, err
	}

	role, err = cli.GetRole(root.Context(), connect.NewRequest(&idmv1.GetRoleRequest{
		Search: &idmv1.GetRoleRequest_Name{
			Name: roleNameOrId,
		},
	}))

	if err == nil {
		return role.Msg.Role, nil
	}

	if errors.As(err, &cerr) && cerr.Code() == connect.CodeNotFound {
		return nil, nil
	}

	return nil, err
}

func (root *Root) MustResolveRoleIds(roleIdOrNames []string) []string {
	result := make([]string, len(roleIdOrNames))

	for idx, r := range roleIdOrNames {
		role, err := root.ResolveRole(r)
		if err != nil {
			root.fatal("failed to resolve role", "role", r, "error", err)
		}

		if role == nil {
			root.fatal("failed to resolve role: role not found", "role", r)
		}

		result[idx] = role.Id
	}

	return result
}

func (root *Root) ResolveUser(userNameOrId string) (*idmv1.User, error) {
	cli := root.Users()

	user, err := cli.GetUser(root.Context(), connect.NewRequest(&idmv1.GetUserRequest{
		Search: &idmv1.GetUserRequest_Id{
			Id: userNameOrId,
		},
	}))

	var cerr *connect.Error
	if err == nil {
		return userFromResponse(user.Msg)
	}

	if !errors.As(err, &cerr) || cerr.Code() != connect.CodeNotFound {
		return nil, err
	}

	user, err = cli.GetUser(root.Context(), connect.NewRequest(&idmv1.GetUserRequest{
		Search: &idmv1.GetUserRequest_Name{
			Name: userNameOrId,
		},
	}))

	if err == nil {
		return userFromResponse(user.Msg)
	}

	if errors.As(err, &cerr) && cerr.Code() == connect.CodeNotFound {
		return nil, nil
	}

	return nil, err
}

func (root *Root) MustResolveUserToId(userNameOrId string) string {
	user, err := root.ResolveUser(userNameOrId)
	if err != nil {
		root.fatal("failed to resolve user", "user", userNameOrId, "error", err)
	}

	if user == nil {
		root.fatal("user not found", "user", userNameOrId)
	}

	return user.Id
}

func (root *Root) MustResolveUserIds(userNamesOrIds []string) []string {
	result := make([]string, len(userNamesOrIds))

	for idx, u := range userNamesOrIds {
		id := root.MustResolveUserToId(u)
		result[idx] = id
	}

	return result
}

func userFromResponse(res *idmv1.GetUserResponse) (*idmv1.User, error) {
	u := res.GetProfile().GetUser()
	if u == nil {
		return nil, fmt.Errorf("invalid response: missing user profile")
	}

	return u, nil
}
