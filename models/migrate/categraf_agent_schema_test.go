package migrate

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

// This models the column name emitted by older R7 binaries: LastGRPCAt was
// mapped by GORM to last_g_rpc_at rather than the runtime contract name.
type legacyCategrafAgentSchema struct {
	ID                int64  `gorm:"primaryKey;autoIncrement"`
	AgentID           string `gorm:"type:varchar(64);not null;uniqueIndex:uk_categraf_agent_id"`
	Ident             string `gorm:"type:varchar(191);not null;index:idx_categraf_agent_ident"`
	Status            string `gorm:"type:varchar(24);not null;default:'pending';index:idx_categraf_agent_status"`
	LastHeartbeatAt   int64  `gorm:"not null;default:0"`
	LegacyLastGRPCAt  int64  `gorm:"column:last_g_rpc_at;not null;default:0"`
	LastRemoteWriteAt int64  `gorm:"not null;default:0"`
}

func (legacyCategrafAgentSchema) TableName() string { return "categraf_agent" }

func TestEnsureCategrafAgentSchemaMigratesLegacyGRPCColumn(t *testing.T) {
	db := sqliteMigrationDB(t)
	require.NoError(t, db.AutoMigrate(&legacyCategrafAgentSchema{}))
	require.NoError(t, db.Create(&legacyCategrafAgentSchema{
		AgentID: "agent-legacy", Ident: "node-a", Status: models.CategrafAgentActive,
		LegacyLastGRPCAt: 1797314165,
	}).Error)

	require.False(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "LastGRPCAt"))
	require.NoError(t, ensureCategrafAgentSchema(db))

	require.True(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "LastGRPCAt"))
	require.True(t, db.Migrator().HasColumn("categraf_agent", "last_grpc_at"))
	require.True(t, db.Migrator().HasColumn("categraf_agent", "last_g_rpc_at"))
	require.True(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "ReEnrolledAt"))
	require.True(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "ReEnrolledBy"))
	require.True(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "MachineFingerprint"))
	require.True(t, db.Migrator().HasColumn(&models.CategrafAgent{}, "IdentitySource"))
	require.True(t, db.Migrator().HasIndex(&models.CategrafAgent{}, "idx_categraf_agent_machine_fingerprint"))
	require.True(t, db.Migrator().HasIndex(&models.CategrafAgent{}, "idx_categraf_agent_last_grpc_at"))

	var stored legacyCategrafAgentSchema
	require.NoError(t, db.Where("agent_id = ?", "agent-legacy").First(&stored).Error)
	require.Equal(t, "node-a", stored.Ident)
	var canonicalLastGRPCAt int64
	require.NoError(t, db.Table("categraf_agent").Where("agent_id = ?", "agent-legacy").Pluck("last_grpc_at", &canonicalLastGRPCAt).Error)
	require.Equal(t, int64(1797314165), canonicalLastGRPCAt)
}
