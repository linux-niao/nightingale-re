package migrate

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestEnsureCategrafTemplateSchemaRepairsLegacyRemoteConfigTable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)

	// Simulate a database created before template selection was introduced.
	require.NoError(t, db.Exec(`CREATE TABLE categraf_remote_config (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name VARCHAR(191) NOT NULL DEFAULT ''
	)`).Error)

	require.NoError(t, ensureCategrafTemplateSchema(db))
	require.True(t, db.Migrator().HasColumn(&models.CategrafRemoteConfig{}, "TemplateID"))
	require.True(t, db.Migrator().HasTable(&models.CategrafConfigTemplate{}))
	require.True(t, db.Migrator().HasIndex(&models.CategrafRemoteConfig{}, "idx_categraf_remote_config_template"))

	// Running the repair again must be safe and leave the schema unchanged.
	require.NoError(t, ensureCategrafTemplateSchema(db))
}
