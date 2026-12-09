package bsonql

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/tierklinik-dobersberg/apis/pkg/ql"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestBSONQL_Basic(t *testing.T) {
	query := "completed = true AND dueTime <= now"

	completedField := ql.FieldSpec{
		Name:         "completed",
		TypeResolver: ql.BooleanType(),
	}
	dueTimeField := ql.FieldSpec{
		Name: "dueTime",
	}

	q := &BSONQL{
		Schema: ql.FieldList{
			completedField,
			dueTimeField,
		},
	}

	res, err := q.Parse(query)
	require.NoError(t, err)

	expected := bson.M{
		"$and": bson.A{
			bson.M{
				"completed": bson.M{
					"$eq": true,
				},
			},
			bson.M{
				"dueTime": bson.M{
					"$lte": "now",
				},
			},
		},
	}

	require.Equal(t, expected, res)
}

func TestWithMongo(t *testing.T) {
	ctx := context.Background()
	req := testcontainers.ContainerRequest{
		Image:        "mongo:latest",
		ExposedPorts: []string{"27017/tcp"},
		WaitingFor:   wait.ForExposedPort(),
	}

	mongoC, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	testcontainers.CleanupContainer(t, mongoC)
	require.NoError(t, err)

	ep, err := mongoC.Endpoint(ctx, "")
	require.NoError(t, err)

	cli, err := mongo.Connect(ctx, options.Client().ApplyURI(fmt.Sprintf("mongodb://%s", ep)))
	require.NoError(t, err)

	err = cli.Ping(ctx, nil)
	require.NoError(t, err)

	col := cli.Database("test").Collection("foo")

	// insert some documents
	_, err = col.InsertMany(ctx, []any{
		Doc{
			Name: "foo",
		},
		Doc{
			Name: "foo",
			A:    "bar",
			I:    10,
		},
		Doc{
			Name: "foo",
			A:    "bar",
		},
		Doc{
			Name: "foo",
			I:    10,
		},
	})
	require.NoError(t, err)

	// create the query
	res, err := (&BSONQL{
		Schema: ql.FieldList{
			ql.FieldSpec{
				Name: "name",
			},
			ql.FieldSpec{
				Name: "a",
			},
			ql.FieldSpec{
				Name:         "i",
				TypeResolver: ql.IntType(),
			},
		},
	}).Parse("name = foo AND ( a = bar OR i = 10 )")
	require.NoError(t, err)

	findRes, err := col.Find(ctx, res)
	require.NoError(t, err)

	var result []Doc
	require.NoError(t, findRes.All(ctx, &result))

	require.ElementsMatch(t, []Doc{
		{Name: "foo", A: "bar", I: 10},
		{Name: "foo", A: "bar"},
		{Name: "foo", I: 10},
	}, result)
}

type Doc struct {
	Name string `bson:"name"`
	A    string `bson:"a"`
	I    int    `bson:"i"`
}

func TestBSONQL_Conversion(t *testing.T) {
	q := &BSONQL{
		Schema: ql.FieldList{
			ql.FieldSpec{Name: "name", Data: map[string]any{BSONFieldName: "profile.name"}},
			ql.FieldSpec{Name: "age", TypeResolver: ql.NullableType(ql.IntType())},
		},
	}

	cases := map[string]bson.M{
		"name != foo": {"profile.name": bson.M{"$ne": "foo"}},
		"age > 10":    {"age": bson.M{"$gt": int64(10)}},
		"age < 10":    {"age": bson.M{"$lt": int64(10)}},
		"age >= 10":   {"age": bson.M{"$gte": int64(10)}},
		"age = null":  {"age": bson.M{"$exists": false}},
		"age != null": {"age": bson.M{"$exists": true}},
		"name = a OR (name = b AND age = 1)": {"$or": bson.A{
			bson.M{"profile.name": bson.M{"$eq": "a"}},
			bson.M{"$and": bson.A{
				bson.M{"profile.name": bson.M{"$eq": "b"}},
				bson.M{"age": bson.M{"$eq": int64(1)}},
			}},
		}},
	}

	for query, expected := range cases {
		t.Run(query, func(t *testing.T) {
			res, err := q.Parse(query)
			require.NoError(t, err)
			require.Equal(t, expected, res)
		})
	}
}

func TestBSONQL_Errors(t *testing.T) {
	q := &BSONQL{
		Schema: ql.FieldList{
			ql.FieldSpec{Name: "name"},
			ql.FieldSpec{Name: "age", TypeResolver: ql.NullableType(ql.IntType())},
		},
	}

	for _, query := range []string{
		"name % foo",
		"age > null",
		"name = a AND age <= nil",
		"name = a AND",
	} {
		t.Run(query, func(t *testing.T) {
			_, err := q.Parse(query)
			require.Error(t, err)
		})
	}
}
