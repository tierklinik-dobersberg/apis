package ql

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSchemaGenerator(t *testing.T) {
	var model struct {
		ID     string
		Int    int
		Float  float64
		Nested struct {
			Field string
		}
	}

	res, err := SchemaFromModel(model, nil)
	require.NoError(t, err)

	require.Len(t, res, 4)
}

type recursiveModel struct {
	Name     string            `bson:"name"`
	Parent   *recursiveModel   `bson:"parent"`
	Children []*recursiveModel `bson:"children"`
}

func TestSchemaGeneratorRecursiveType(t *testing.T) {
	res, err := SchemaFromModel(&recursiveModel{}, BSONTagNameResolver)
	require.NoError(t, err)
	require.Len(t, res, 3)

	require.NotNil(t, res.LookupField("name"))
	require.NotNil(t, res.LookupField("parent"))
}

func TestSchemaGeneratorNestedTagNames(t *testing.T) {
	type model struct {
		Profile struct {
			Name    string    `bson:"name"`
			Age     int       `bson:"age"`
			Created time.Time `bson:"created"`
			Ignored string    `bson:"-"`
		} `bson:"profile"`
	}

	res, err := SchemaFromModel(model{}, BSONTagNameResolver)
	require.NoError(t, err)

	name := res.LookupField("profile.name")
	require.NotNil(t, name)
	require.Equal(t, "profile.name", name.Name)

	age := res.LookupField("profile.age")
	require.NotNil(t, age)
	v, err := age.TypeResolver.ResolveType("10")
	require.NoError(t, err)
	require.Equal(t, int64(10), v)

	created := res.LookupField("profile.created")
	require.NotNil(t, created)
	require.Nil(t, created.Children)
	require.NotNil(t, created.TypeResolver)

	require.Nil(t, res.LookupField("profile.ignored"))
	require.Nil(t, res.LookupField("profile.Ignored"))
}

func TestSchemaGeneratorInvalidInput(t *testing.T) {
	_, err := SchemaFromModel(nil, nil)
	require.Error(t, err)

	_, err = SchemaFromModel(10, nil)
	require.Error(t, err)

	type model struct{ A string }
	m := &model{}
	res, err := SchemaFromModel(&m, nil)
	require.NoError(t, err)
	require.Len(t, res, 1)
}
