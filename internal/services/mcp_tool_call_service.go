package services

import (
	"context"
	"time"

	"github.com/google/uuid"

	"savvy/internal/repository"
)

// MCPToolCallServiceInterface limits how often a user may call an MCP tool.
type MCPToolCallServiceInterface interface {
	// Allow records a call of tool and reports whether the user is still within
	// limit calls per sliding window. Rejected calls count too.
	Allow(ctx context.Context, userID uuid.UUID, tool string, limit int64, window time.Duration) (bool, error)
	// CleanupOlderThan deletes the records of calls made before cutoff.
	CleanupOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}

// MCPToolCallService implements MCPToolCallServiceInterface.
type MCPToolCallService struct {
	repo repository.MCPToolCallRepository
}

// NewMCPToolCallService creates the MCP tool call service.
func NewMCPToolCallService(repo repository.MCPToolCallRepository) MCPToolCallServiceInterface {
	return &MCPToolCallService{repo: repo}
}

// Allow records the call first, so the limit holds across replicas.
func (s *MCPToolCallService) Allow(ctx context.Context, userID uuid.UUID, tool string, limit int64, window time.Duration) (bool, error) {
	count, err := s.repo.RecordAndCount(ctx, userID, tool, time.Now(), window)
	if err != nil {
		return false, err
	}
	return count <= limit, nil
}

// CleanupOlderThan deletes old call records.
func (s *MCPToolCallService) CleanupOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	return s.repo.DeleteOlderThan(ctx, cutoff)
}
