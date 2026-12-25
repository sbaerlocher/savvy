package database

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestGormLoggerConfig_KeepsDefaultsWithoutValues(t *testing.T) {
	cfg := gormLoggerConfig("INFO")

	assert.True(t, cfg.ParameterizedQueries)
	assert.Equal(t, logger.Warn, cfg.LogLevel)
	assert.Equal(t, 200*time.Millisecond, cfg.SlowThreshold)
	assert.Equal(t, logger.Info, gormLoggerConfig("DEBUG").LogLevel)
}

// GORM asks the logger to filter the bound values before it renders SQL for
// the log; with parameterized queries they are dropped.
func TestNewGormLogger_DropsBoundValues(t *testing.T) {
	filter, ok := newGormLogger("DEBUG").(gorm.ParamsFilter)
	require.True(t, ok)

	sql, params := filter.ParamsFilter(context.Background(), "SELECT * FROM cards WHERE card_number = $1", "4711-SECRET")

	assert.Equal(t, "SELECT * FROM cards WHERE card_number = $1", sql)
	assert.Empty(t, params)
}
