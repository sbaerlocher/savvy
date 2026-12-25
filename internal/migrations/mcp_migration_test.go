package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/models"
	"savvy/internal/repository"
)

func TestMigrations_MCPToolCallsCascadeWithUser(t *testing.T) {
	db := migratedDB(t)
	repo := repository.NewMCPToolCallRepository(db)

	user := &models.User{Email: "mcp-cascade@example.com", PasswordHash: "hashed", FirstName: "Test", LastName: "User"}
	require.NoError(t, db.Create(user).Error)
	count, err := repo.RecordAndCount(context.Background(), user.ID, "create_card", time.Now(), time.Hour)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	var indexes int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM pg_indexes
		WHERE tablename = 'mcp_tool_calls' AND indexname = 'idx_mcp_tool_calls_user_tool_created'`).Scan(&indexes).Error)
	assert.Equal(t, int64(1), indexes)

	require.NoError(t, db.Unscoped().Delete(user).Error)

	var rows int64
	require.NoError(t, db.Model(&models.MCPToolCall{}).Count(&rows).Error)
	assert.Zero(t, rows, "tool calls must go with their user")
}
