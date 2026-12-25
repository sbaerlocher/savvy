package migrations

import (
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// addMCPToolCalls creates mcp_tool_calls, the per-user call log behind the
// create_card rate limit of the MCP endpoint.
func addMCPToolCalls() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202612120002_add_mcp_tool_calls",
		Migrate: func(tx *gorm.DB) error {
			type MCPToolCall struct {
				ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
				UserID    uuid.UUID `gorm:"type:uuid;not null;index:idx_mcp_tool_calls_user_tool_created,priority:1"`
				Tool      string    `gorm:"type:varchar(64);not null;index:idx_mcp_tool_calls_user_tool_created,priority:2"`
				CreatedAt time.Time `gorm:"type:timestamp with time zone;not null;index:idx_mcp_tool_calls_user_tool_created,priority:3"`
			}
			if err := tx.Table("mcp_tool_calls").AutoMigrate(&MCPToolCall{}); err != nil {
				return err
			}
			// One statement per Exec: the server connects with PrepareStmt.
			return tx.Exec(`ALTER TABLE mcp_tool_calls
				DROP CONSTRAINT IF EXISTS fk_mcp_tool_calls_user,
				ADD CONSTRAINT fk_mcp_tool_calls_user
					FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`).Error
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Exec("DROP TABLE IF EXISTS mcp_tool_calls").Error
		},
	}
}
