package router

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func TestEnsureRegisteredTargetDoesNotRaceTargetDiscovery(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.TargetBusiGroup{})
	agent := &models.CategrafAgent{GroupIDs: []int64{10, 20}}
	meta := models.HostMeta{Hostname: "node-dedup", HostIp: "192.0.2.10"}

	// The registry handler must not insert into target: IdentSet.UpdateTargets
	// is the sole owner of target-row creation.
	rt.ensureRegisteredTargetGroups(meta.Hostname, agent)
	rt.ensureRegisteredTargetGroups(meta.Hostname, agent)

	var targetCount int64
	require.NoError(t, rt.Ctx.DB.Model(&models.Target{}).Where("ident = ?", meta.Hostname).Count(&targetCount).Error)
	require.Zero(t, targetCount)

	var groupRows []models.TargetBusiGroup
	require.NoError(t, rt.Ctx.DB.Where("target_ident = ?", meta.Hostname).Order("group_id").Find(&groupRows).Error)
	require.Len(t, groupRows, 2)
	require.Equal(t, int64(10), groupRows[0].GroupId)
	require.Equal(t, int64(20), groupRows[1].GroupId)

	// Simulate the normal IdentSet discovery pipeline creating the target.
	require.NoError(t, rt.Ctx.DB.Create(&models.Target{Ident: meta.Hostname}).Error)
	rt.ensureRegisteredTargetGroups(meta.Hostname, agent)

	targetCount = 0
	require.NoError(t, rt.Ctx.DB.Model(&models.Target{}).Where("ident = ?", meta.Hostname).Count(&targetCount).Error)
	require.EqualValues(t, 1, targetCount)

	groupRows = nil
	require.NoError(t, rt.Ctx.DB.Where("target_ident = ?", meta.Hostname).Find(&groupRows).Error)
	require.Len(t, groupRows, 2, "repeated authenticated heartbeats must not duplicate group bindings")
}
