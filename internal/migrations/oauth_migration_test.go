package migrations_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"savvy/internal/migrations"
	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/testutil"
)

// migratedDB runs the real migration list the way the server does (prepared
// statements, default options) on an empty throwaway database. A schema would
// not do: several migrations look constraints up database-wide in pg_constraint
// and would skip them because of the shared test tables in public.
func migratedDB(t *testing.T) *gorm.DB {
	t.Helper()
	testutil.NewTestDB(t) // skips without PostgreSQL
	rawURL, err := testutil.DatabaseURL()
	require.NoError(t, err)
	dbURL, err := url.Parse(rawURL)
	require.NoError(t, err)

	// CREATE DATABASE cannot run inside the test transaction.
	server, err := gorm.Open(postgres.Open(rawURL), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	serverSQL, err := server.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSQL.Close() })

	name := "test_migrations_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, server.Exec("CREATE DATABASE "+name).Error)
	t.Cleanup(func() {
		assert.NoError(t, server.Exec("DROP DATABASE "+name+" WITH (FORCE)").Error)
	})

	dbURL.Path = "/" + name
	db, err := gorm.Open(postgres.Open(dbURL.String()), &gorm.Config{
		Logger:      logger.Discard,
		PrepareStmt: true,
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, gormigrate.New(db, gormigrate.DefaultOptions, migrations.GetMigrations()).Migrate())
	return db
}

func TestMigrations_OAuthRowsCascadeWithUser(t *testing.T) {
	db := migratedDB(t)
	repo := repository.NewOAuthRepository(db)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour)

	user := &models.User{Email: "cascade@example.com", PasswordHash: "hashed", FirstName: "Test", LastName: "User"}
	require.NoError(t, db.Create(user).Error)
	client := &models.OAuthClient{ClientID: uuid.NewString(), RedirectURIs: []string{"https://example.org/cb"}}
	require.NoError(t, repo.CreateClient(ctx, client))
	require.NoError(t, repo.CreateCode(ctx, &models.OAuthAuthorizationCode{
		CodeHash: "code", OAuthClientID: client.ID, UserID: user.ID,
		RedirectURI: "https://example.org/cb", CodeChallenge: "c", Scope: "cards:read", ExpiresAt: exp,
	}))
	require.NoError(t, repo.CreateGrant(ctx, &models.OAuthGrant{
		OAuthClientID: client.ID, UserID: user.ID, Scope: "cards:read", AuthorizedAt: time.Now(),
		AccessTokenHash: "access", AccessExpiresAt: exp, RefreshTokenHash: "refresh", RefreshExpiresAt: exp,
	}))

	require.NoError(t, db.Unscoped().Delete(user).Error)

	for _, model := range []any{&models.OAuthAuthorizationCode{}, &models.OAuthGrant{}} {
		var count int64
		require.NoError(t, db.Model(model).Count(&count).Error)
		assert.Zero(t, count, "%T must go with its user", model)
	}
}
