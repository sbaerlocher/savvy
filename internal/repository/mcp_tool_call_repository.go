package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"savvy/internal/models"
)

// MCPToolCallRepository counts calls of rate-limited MCP tools per user.
type MCPToolCallRepository interface {
	// RecordAndCount stores a call at now, then returns how many calls of tool
	// the user made after now-window, this one included. Inserting first keeps
	// the limit across replicas: of two racing calls at the limit, each sees
	// the other, so at worst both are rejected.
	RecordAndCount(ctx context.Context, userID uuid.UUID, tool string, now time.Time, window time.Duration) (int64, error)
	// DeleteOlderThan removes calls made before cutoff.
	DeleteOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}

type mcpToolCallRepository struct {
	db *gorm.DB
}

// NewMCPToolCallRepository creates a new MCP tool call repository.
func NewMCPToolCallRepository(db *gorm.DB) MCPToolCallRepository {
	return &mcpToolCallRepository{db: db}
}

func (r *mcpToolCallRepository) RecordAndCount(ctx context.Context, userID uuid.UUID, tool string, now time.Time, window time.Duration) (int64, error) {
	call := &models.MCPToolCall{UserID: userID, Tool: tool, CreatedAt: now}
	if err := r.db.WithContext(ctx).Create(call).Error; err != nil {
		return 0, fmt.Errorf("record MCP tool call: %w", err)
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.MCPToolCall{}).
		Where("user_id = ? AND tool = ? AND created_at > ?", userID, tool, now.Add(-window)).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("count MCP tool calls: %w", err)
	}
	return count, nil
}

func (r *mcpToolCallRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	result := r.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&models.MCPToolCall{})
	if result.Error != nil {
		return 0, fmt.Errorf("delete MCP tool calls: %w", result.Error)
	}
	return result.RowsAffected, nil
}
