package privacy

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-multierror"
	"github.com/mennanov/fmutils"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	"golang.org/x/exp/slices"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func FilterAllowedFields(msg proto.Message, currentUser string, currentRoles []string) error {
	return filterAllowedFields(msg, currentUser, currentRoles, false)
}

func filterAllowedFields(msg proto.Message, currentUser string, currentRoles []string, isAlreadyAllowed bool) error {
	var errs = new(multierror.Error)

	msgOpts := readableACL(msg)

	hasPermission, err := checkACL(msg, msgOpts, currentUser, currentRoles)
	if err != nil {
		// an invalid ACL definition denies access but is still reported.
		errs.Errors = append(errs.Errors, err)
	}

	// if there is no constraint on the allowed user/roles
	// we fall back to whether or not access has been allowed
	// by a parent message.
	if !hasPermission && err == nil && msgOpts.GetOwnerFieldName() == "" && len(msgOpts.GetAllowedRoles()) == 0 {
		hasPermission = isAlreadyAllowed
	}

	if !hasPermission {
		applyFieldMask(msg, msgOpts)
	}

	rtf := msg.ProtoReflect()

	// recursively check sub-messages for PrivacyACL options and apply them as well.
	rtf.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if !v.IsValid() {
			return true
		}

		if fd.Kind() == protoreflect.MessageKind {
			// skip map message here as the cannot have the PrivacyACL specified.
			if fd.IsMap() {
				return true
			}

			if fd.IsList() {
				list := v.List()
				for i := 0; i < list.Len(); i++ {
					if err := filterAllowedFields(list.Get(i).Message().Interface(), currentUser, currentRoles, hasPermission); err != nil {
						errs.Errors = append(errs.Errors, err)
					}
				}

				return true
			}

			if err := filterAllowedFields(v.Message().Interface(), currentUser, currentRoles, hasPermission); err != nil {
				errs.Errors = append(errs.Errors, err)
			}
		}

		return true
	})

	return errs.ErrorOrNil()
}

// readableACL returns the PrivacyACL of msg or nil if msg does not have
// one.
func readableACL(msg proto.Message) *commonv1.PrivacyACL {
	opts := msg.ProtoReflect().Descriptor().Options()
	if opts == nil {
		return nil
	}

	msgOpts, _ := proto.GetExtension(opts, commonv1.E_Readable).(*commonv1.PrivacyACL)

	return msgOpts
}

// applyFieldMask removes all fields from msg that are not part of the
// field mask of msgOpts. An ACL without field mask does not expose any
// fields so the whole message is cleared.
func applyFieldMask(msg proto.Message, msgOpts *commonv1.PrivacyACL) {
	paths := msgOpts.GetFieldMask().GetPaths()
	if len(paths) == 0 {
		proto.Reset(msg)

		return
	}

	fmutils.NestedMaskFromPaths(paths).Filter(msg)
}

// checkACL reports whether the current user is allowed to read all fields of
// msg. A nil ACL always grants access.
func checkACL(msg proto.Message, msgOpts *commonv1.PrivacyACL, currentUser string, currentRoles []string) (bool, error) {
	if msgOpts == nil {
		return true, nil
	}

	if msgOpts.OwnerFieldName != "" {
		ownerValue, err := getValueFromPath(msg, strings.Split(msgOpts.OwnerFieldName, "."))
		if err != nil {
			return false, fmt.Errorf("%s: invalid owner_field_name %q: %w", msg.ProtoReflect().Descriptor().FullName(), msgOpts.OwnerFieldName, err)
		}

		if currentUser != "" && ownerValue.IsValid() && ownerValue.String() == currentUser {
			return true, nil
		}
	}

	for _, role := range msgOpts.AllowedRoles {
		if slices.Contains(currentRoles, role) {
			return true, nil
		}
	}

	return false, nil
}

func getValueFromPath(msg proto.Message, path []string) (protoreflect.Value, error) {
	rtm := msg.ProtoReflect()
	fieldDesc := rtm.Descriptor().Fields().ByName(protoreflect.Name(path[0]))
	if fieldDesc == nil {
		return protoreflect.Value{}, fmt.Errorf("unknown field %q", path[0])
	}

	val := rtm.Get(fieldDesc)

	if len(path) == 1 {
		return val, nil
	}

	if fieldDesc.Kind() == protoreflect.MessageKind && !fieldDesc.IsList() && !fieldDesc.IsMap() {
		return getValueFromPath(val.Message().Interface(), path[1:])
	}

	return protoreflect.Value{}, fmt.Errorf("field %q: unexpected protobuf field type %s, expected a singular message", path[0], fieldDesc.Kind())
}
