package mongomigrate_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/apis/pkg/mongomigrate"
	"github.com/tierklinik-dobersberg/apis/pkg/mongotest"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestSingleMigration(t *testing.T) {
	ctx, cli := mongotest.Start(t)

	migrator := mongomigrate.NewMigrator(cli.Database("test"), "")

	called := false

	migrator.Register(mongomigrate.Migration{
		Version:     1,
		Description: "create a single object",
		Database:    "test",
		Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
			called = true

			_, err := d.Collection("test").InsertOne(ctx, bson.M{"document": true})
			if err != nil {
				return err
			}
			return nil
		}),
	})

	err := migrator.Run(ctx)
	require.NoError(t, err)
	require.True(t, called)

	doc := cli.Database("test").Collection("test").FindOne(ctx, bson.M{"document": true})
	require.NoError(t, doc.Err())

	var res struct {
		Document bool `bson:"document"`
	}

	require.NoError(t, doc.Decode(&res))
	require.True(t, res.Document)
}

func TestMultipleMigrationsInOrder(t *testing.T) {
	ctx, cli := mongotest.Start(t)

	db := cli.Database("test")

	called := 0

	migrator := mongomigrate.NewMigrator(db, "")
	migrator.Register(
		mongomigrate.Migration{
			Version:     2,
			Description: "Second migration",
			Database:    "test",
			Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
				if called != 1 {
					t.Errorf("expected first migration to executed")
				}
				called++
				_, err := d.Collection("test").UpdateOne(ctx, bson.M{"document": true}, bson.M{"$set": bson.M{"foo": "bar"}})
				return err
			}),
		},

		mongomigrate.Migration{
			Version:     1,
			Description: "First migration",
			Database:    "test",
			Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
				if called != 0 {
					t.Errorf("expected no migrations yet")
				}
				called++
				_, err := d.Collection("test").InsertOne(ctx, bson.M{"document": true})
				return err
			}),
		},
	)

	err := migrator.Run(ctx)
	require.NoError(t, err)

	require.Equal(t, called, 2)

	doc := cli.Database("test").Collection("test").FindOne(ctx, bson.M{"document": true})
	require.NoError(t, doc.Err())

	var res struct {
		Document bool   `bson:"document"`
		Foo      string `bson:"foo"`
	}

	require.NoError(t, doc.Decode(&res))
	require.True(t, res.Document)
	require.Equal(t, res.Foo, "bar")
}

func TestRollback(t *testing.T) {
	ctx, cli := mongotest.Start(t)

	migrator := mongomigrate.NewMigrator(cli.Database("test2"), "")

	called := false

	migrator.Register(mongomigrate.Migration{
		Version:     1,
		Description: "create a single object",
		Database:    "test2",
		Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
			called = true

			// the insert must use the session context so it becomes part
			// of the transaction and is rolled back.
			_, err := d.Collection("test").InsertOne(sc, bson.M{"document": "foobar"})
			require.NoError(t, err)

			return errors.New("simulated")
		}),
	})

	err := migrator.Run(ctx)
	require.Error(t, err)
	require.True(t, called)

	doc := cli.Database("test2").Collection("test").FindOne(context.Background(), bson.M{"document": "foobar"})
	require.Error(t, doc.Err())
}

func TestRunIsIdempotent(t *testing.T) {
	ctx, cli := mongotest.Start(t)

	db := cli.Database("test3")
	calls := 0

	newMigrator := func() *mongomigrate.Migrator {
		m := mongomigrate.NewMigrator(db, "")
		m.Register(mongomigrate.Migration{
			Version:  1,
			Database: "test3",
			Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
				calls++
				return nil
			}),
		})
		return m
	}

	require.NoError(t, newMigrator().Run(ctx))
	require.NoError(t, newMigrator().Run(ctx))
	require.Equal(t, 1, calls)

	// a second run without pending migrations must not create another record.
	count, err := db.Collection("database-version").CountDocuments(ctx, bson.M{"database": "test3"})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// registering a new migration only applies the new one.
	m := newMigrator()
	m.Register(mongomigrate.Migration{
		Version:  2,
		Database: "test3",
		Up: mongomigrate.MigrateFunc(func(sc mongo.SessionContext, d *mongo.Database) error {
			calls += 10
			return nil
		}),
	})
	require.NoError(t, m.Run(ctx))
	require.Equal(t, 11, calls)

	var rec mongomigrate.MigrationRecord
	require.NoError(t, db.Collection("database-version").FindOne(ctx, bson.M{"database": "test3"},
		options.FindOne().SetSort(bson.D{{Key: "version", Value: -1}})).Decode(&rec))
	require.Equal(t, 2, rec.Version)
}
