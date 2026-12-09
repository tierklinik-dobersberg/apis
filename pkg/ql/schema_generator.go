package ql

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var (
	ErrSkipField = errors.New("skip field")
)

type (
	FieldNameResolverFunc func(parent string, field reflect.StructField) string
)

func TagNameResolver(tagName string) FieldNameResolverFunc {
	return func(parent string, field reflect.StructField) string {
		tag := field.Tag.Get(tagName)
		if tag == "" {
			return ""
		}

		parts := strings.Split(tag, ",")
		if parts[0] == "" || parts[0] == "-" {
			return ""
		}

		// nested fields must include the path of their parent so queries
		// target the correct (e.g. bson) path.
		if parent != "" {
			return parent + "." + parts[0]
		}

		return parts[0]
	}
}

var (
	BSONTagNameResolver = TagNameResolver("bson")
	JSONTagNameResolver = TagNameResolver("json")
	YAMLTagNameResolver = TagNameResolver("yaml")
)

func SchemaFromModel(model any, nameResolver FieldNameResolverFunc) (FieldList, error) {
	if model == nil {
		return nil, errors.New("expected a struct type but got nil")
	}

	val := derefType(reflect.TypeOf(model))

	if val.Kind() != reflect.Struct {
		return nil, fmt.Errorf("expected a struct type but got %s", val.String())
	}

	spec, err := generateSchema("", val, nameResolver, map[reflect.Type]bool{})
	if err != nil {
		return nil, err
	}

	return spec.Children.(FieldList), nil
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	return t
}

// generateSchema generates the FieldSpec for val. visiting contains all
// struct types that are currently being generated and is used to stop
// recursion for self-referencing types.
func generateSchema(name string, val reflect.Type, nameResolver FieldNameResolverFunc, visiting map[reflect.Type]bool) (*FieldSpec, error) {
	val = derefType(val)

	spec := &FieldSpec{
		Name:         name,
		TypeResolver: getTypeResolver(val),
	}

	// time.Time is a leaf value and recursive types are not expanded again.
	if val.Kind() == reflect.Struct && val != timeType && !visiting[val] {
		visiting[val] = true
		defer delete(visiting, val)

		list := FieldList{}
		for idx := 0; idx < val.NumField(); idx++ {
			field := val.Field(idx)

			if !field.IsExported() {
				continue
			}

			fieldName := field.Name

			if nameResolver != nil {
				fieldName = nameResolver(name, field)
			} else if name != "" {
				fieldName = fmt.Sprintf("%s.%s", name, field.Name)
			}

			if fieldName == "" {
				continue
			}

			fieldSpec, err := generateSchema(fieldName, field.Type, nameResolver, visiting)
			if err != nil {
				return spec, err
			}

			if fieldSpec != nil {
				list = append(list, fieldSpec)
			}
		}

		spec.Children = list
	}

	return spec, nil
}

var (
	timeType = reflect.TypeOf(time.Time{})
)

func getTypeResolver(val reflect.Type) TypeResolver {
	if val == timeType {
		return TimeType()
	}

	switch val.Kind() {
	case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int8, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return IntType()

	case reflect.Float32, reflect.Float64:
		return FloatType()
	}

	return nil
}
