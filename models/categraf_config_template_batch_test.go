package models_test

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestCategrafRemoteConfigAddBatchIsAtomic(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CategrafRemoteConfig{}, &models.CategrafConfigTemplate{}))
	c := &ctx.Context{DB: db, IsCenter: true}

	template := &models.CategrafConfigTemplate{
		Name: "Redis base", Plugin: "redis", Category: "数据库", Format: "toml",
		Content: "[[instances]]\naddress = '127.0.0.1:6379'", ScopeType: models.CategrafTemplateScopeShared,
	}
	require.NoError(t, models.CategrafConfigTemplateAdd(c, template))

	hostTemplate := &models.CategrafConfigTemplate{
		Name: "Host MySQL", Plugin: "mysql", Category: "数据库", Format: "toml",
		Content: "[[instances]]\naddress = '127.0.0.1:3306'", ScopeType: models.CategrafTemplateScopeHost,
		TargetIdent: "db-node-01",
	}
	require.NoError(t, models.CategrafConfigTemplateAdd(c, hostTemplate))

	badHostTarget := []models.CategrafRemoteConfig{{
		Name: "wrong-host-mysql", Plugin: "mysql", TemplateID: hostTemplate.ID, Format: "toml",
		Content: hostTemplate.Content, ScopeType: models.CategrafConfigScopeHost, TargetIdents: []string{"db-node-02"},
	}}
	require.Error(t, models.CategrafRemoteConfigAddBatch(c, badHostTarget), "host templates must not be deployable to another ident")

	badBatch := []models.CategrafRemoteConfig{
		{Name: "cpu-a", Plugin: "cpu", Format: "toml", Content: "collect_per_cpu = false", ScopeType: models.CategrafConfigScopeAll},
		{Name: "bad-plugin", Plugin: "../redis", Format: "toml", Content: "[[instances]]", ScopeType: models.CategrafConfigScopeAll},
	}
	require.Error(t, models.CategrafRemoteConfigAddBatch(c, badBatch))
	var count int64
	require.NoError(t, db.Model(&models.CategrafRemoteConfig{}).Count(&count).Error)
	require.Zero(t, count, "a failed batch must not leave a partial set")

	goodBatch := []models.CategrafRemoteConfig{
		{Name: "redis-a", Plugin: "redis", TemplateID: template.ID, Format: "toml", Content: "[[instances]]\naddress = '127.0.0.1:6379'", ScopeType: models.CategrafConfigScopeHost, TargetIdents: []string{"node-a"}},
		{Name: "cpu-a", Plugin: "cpu", TemplateID: -2, Format: "toml", Content: "collect_per_cpu = false", ScopeType: models.CategrafConfigScopeHost, TargetIdents: []string{"node-a"}},
	}
	require.NoError(t, models.CategrafRemoteConfigAddBatch(c, goodBatch))
	require.NoError(t, db.Model(&models.CategrafRemoteConfig{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
}
