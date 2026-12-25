package models

import (
	"time"

	"github.com/google/uuid"
)

// MCPToolCall records one call of a rate-limited MCP tool. The rows back a
// sliding-window limit that holds across replicas.
type MCPToolCall struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;index:idx_mcp_tool_calls_user_tool_created,priority:1" json:"user_id"`
	Tool      string    `gorm:"type:varchar(64);not null;index:idx_mcp_tool_calls_user_tool_created,priority:2" json:"tool"`
	CreatedAt time.Time `gorm:"type:timestamp with time zone;not null;index:idx_mcp_tool_calls_user_tool_created,priority:3" json:"created_at"`
}

// TableName pins the table name the migration creates.
func (MCPToolCall) TableName() string { return "mcp_tool_calls" }
