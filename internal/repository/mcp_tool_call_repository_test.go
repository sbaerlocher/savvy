package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/models"
)

func TestMCPToolCallRepository_RecordAndCount(t *testing.T) {
	db := setupTestDB(t)
	repo := NewMCPToolCallRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	otherID := createTestUser(t, db)
	now := time.Now()

	// Outside the window, another tool and another user do not count.
	require.NoError(t, db.Create(&models.MCPToolCall{UserID: userID, Tool: "create_card", CreatedAt: now.Add(-61 * time.Minute)}).Error)
	require.NoError(t, db.Create(&models.MCPToolCall{UserID: userID, Tool: "update_card", CreatedAt: now}).Error)
	require.NoError(t, db.Create(&models.MCPToolCall{UserID: otherID, Tool: "create_card", CreatedAt: now}).Error)

	for want := int64(1); want <= 3; want++ {
		count, err := repo.RecordAndCount(ctx, userID, "create_card", now, time.Hour)
		require.NoError(t, err)
		assert.Equal(t, want, count, "the call itself is counted")
	}

	var stored int64
	require.NoError(t, db.Model(&models.MCPToolCall{}).Where("user_id = ? AND tool = ?", userID, "create_card").Count(&stored).Error)
	assert.Equal(t, int64(4), stored)
}

func TestMCPToolCallRepository_DeleteOlderThan(t *testing.T) {
	db := setupTestDB(t)
	repo := NewMCPToolCallRepository(db)
	userID := createTestUser(t, db)
	now := time.Now()
	require.NoError(t, db.Create(&models.MCPToolCall{UserID: userID, Tool: "create_card", CreatedAt: now.Add(-2 * time.Hour)}).Error)
	require.NoError(t, db.Create(&models.MCPToolCall{UserID: userID, Tool: "create_card", CreatedAt: now}).Error)

	deleted, err := repo.DeleteOlderThan(context.Background(), now.Add(-time.Hour))

	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	var left int64
	require.NoError(t, db.Model(&models.MCPToolCall{}).Where("user_id = ?", userID).Count(&left).Error)
	assert.Equal(t, int64(1), left)
}
