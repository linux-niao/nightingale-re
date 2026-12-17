package router

import (
	"strings"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func seedRetiredAgentForReenrollment(t *testing.T, rt *Router, status string) (models.CategrafAgent, string, string) {
	t.Helper()
	now := time.Now().Unix()
	oldTicketToken := "old-enrollment-ticket-secret"
	newTicketToken := "new-enrollment-ticket-secret"
	oldTicket := models.CategrafEnrollmentTicket{
		Name:        "old batch",
		TokenDigest: models.CategrafAgentCredentialDigest(oldTicketToken),
		MaxUses:     10,
		UsedCount:   1,
		ExpiresAt:   now + 3600,
	}
	require.NoError(t, rt.Ctx.DB.Create(&oldTicket).Error)
	newTicket := models.CategrafEnrollmentTicket{
		Name:        "re-enrollment batch",
		TokenDigest: models.CategrafAgentCredentialDigest(newTicketToken),
		MaxUses:     10,
		AutoApprove: true,
		GroupIDs:    []int64{11, 22},
		ExpiresAt:   now + 3600,
	}
	require.NoError(t, rt.Ctx.DB.Create(&newTicket).Error)

	agent := models.CategrafAgent{
		AgentID:            "agent-retired-001",
		Ident:              "retired-node-01",
		Hostname:           "retired-node-01",
		Status:             status,
		EnrollmentTicketID: oldTicket.ID,
		RetiredAt:          now - 60,
		RetiredBy:          "operator-a",
		CreateAt:           now - 3600,
		UpdateAt:           now - 60,
	}
	require.NoError(t, rt.Ctx.DB.Create(&agent).Error)
	oldCredential := models.CategrafAgentCredential{
		AgentID:   agent.AgentID,
		Digest:    models.CategrafAgentCredentialDigest("old-agent-credential"),
		Scopes:    "heartbeat,grpc,remote_write,config",
		RevokedAt: now - 60,
		CreateAt:  now - 3600,
	}
	require.NoError(t, rt.Ctx.DB.Create(&oldCredential).Error)
	return agent, oldTicketToken, newTicketToken
}

func TestRetiredAgentCanReenrollWithFreshTicket(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	agent, _, newTicketToken := seedRetiredAgentForReenrollment(t, rt, models.CategrafAgentRetired)

	response, updated, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID:         agent.AgentID,
		Hostname:        agent.Ident,
		HostIp:          "192.0.2.50",
		OS:              "linux",
		Arch:            "amd64",
		AgentVersion:    "0.5.26",
		EnrollmentToken: newTicketToken,
	})
	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Equal(t, models.CategrafAgentActive, response.Status)
	require.NotEmpty(t, response.AgentCredential)
	require.Equal(t, agent.AgentID, updated.AgentID)

	var stored models.CategrafAgent
	require.NoError(t, rt.Ctx.DB.Where("agent_id = ?", agent.AgentID).First(&stored).Error)
	require.Equal(t, models.CategrafAgentActive, stored.Status)
	require.NotZero(t, stored.ReEnrolledAt)
	require.Equal(t, "enrollment-ticket", stored.ReEnrolledBy)
	require.NotZero(t, stored.RetiredAt, "last retirement timestamp should remain available for audit")
	require.Equal(t, []int64{11, 22}, stored.GroupIDs)

	var credentials []models.CategrafAgentCredential
	require.NoError(t, rt.Ctx.DB.Where("agent_id = ?", agent.AgentID).Find(&credentials).Error)
	require.Len(t, credentials, 2)
	var validNewCredential int
	for _, credential := range credentials {
		if credential.Digest == models.CategrafAgentCredentialDigest(response.AgentCredential) && credential.RevokedAt == 0 {
			validNewCredential++
		}
		if credential.Digest == models.CategrafAgentCredentialDigest("old-agent-credential") {
			require.NotZero(t, credential.RevokedAt)
		}
	}
	require.Equal(t, 1, validNewCredential)

	var ticket models.CategrafEnrollmentTicket
	require.NoError(t, rt.Ctx.DB.Where("token_digest = ?", models.CategrafAgentCredentialDigest(newTicketToken)).First(&ticket).Error)
	require.Equal(t, 1, ticket.UsedCount)
}

func TestRetiredAgentReenrollmentRequiresFreshTicket(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	agent, oldTicketToken, _ := seedRetiredAgentForReenrollment(t, rt, models.CategrafAgentRetired)
	_, _, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: agent.AgentID, Hostname: agent.Ident, EnrollmentToken: oldTicketToken,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "newly issued enrollment token")

	var stored models.CategrafAgent
	require.NoError(t, rt.Ctx.DB.Where("agent_id = ?", agent.AgentID).First(&stored).Error)
	require.Equal(t, models.CategrafAgentRetired, stored.Status)
}

func TestRevokedAndQuarantinedAgentsCannotReenrollWithTicket(t *testing.T) {
	for _, status := range []string{models.CategrafAgentRevoked, models.CategrafAgentQuarantined} {
		t.Run(status, func(t *testing.T) {
			rt := identityRouter(t,
				&models.CategrafAgent{},
				&models.CategrafEnrollmentTicket{},
				&models.CategrafAgentCredential{},
			)
			agent, _, newTicketToken := seedRetiredAgentForReenrollment(t, rt, status)
			_, _, err := rt.enrollOrTouchAgent(models.HostMeta{
				AgentID: agent.AgentID, Hostname: agent.Ident, EnrollmentToken: newTicketToken,
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), status)
		})
	}
}

func TestRetiredAgentWithAnotherActiveIdentCannotReenroll(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	agent, _, newTicketToken := seedRetiredAgentForReenrollment(t, rt, models.CategrafAgentRetired)
	other := models.CategrafAgent{AgentID: "agent-active-002", Ident: agent.Ident, Hostname: agent.Ident, Status: models.CategrafAgentActive}
	require.NoError(t, rt.Ctx.DB.Create(&other).Error)

	_, _, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: agent.AgentID, Hostname: agent.Ident, EnrollmentToken: newTicketToken,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "already assigned")
}

func TestRetiredAgentReenrollCanWaitForApproval(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	agent, _, newTicketToken := seedRetiredAgentForReenrollment(t, rt, models.CategrafAgentRetired)
	var ticket models.CategrafEnrollmentTicket
	require.NoError(t, rt.Ctx.DB.Where("token_digest = ?", models.CategrafAgentCredentialDigest(newTicketToken)).First(&ticket).Error)
	ticket.AutoApprove = false
	require.NoError(t, rt.Ctx.DB.Save(&ticket).Error)

	pendingResponse, _, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: agent.AgentID, Hostname: agent.Ident, EnrollmentToken: newTicketToken,
	})
	require.NoError(t, err)
	require.Equal(t, models.CategrafAgentPending, pendingResponse.Status)
	require.Empty(t, pendingResponse.AgentCredential)

	var pending models.CategrafAgent
	require.NoError(t, rt.Ctx.DB.Where("agent_id = ?", agent.AgentID).First(&pending).Error)
	require.Equal(t, models.CategrafAgentPending, pending.Status)
	require.NoError(t, models.CategrafAgentApprove(rt.Ctx, agent.AgentID, "operator"))

	activeResponse, _, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: agent.AgentID, Hostname: agent.Ident, EnrollmentToken: newTicketToken,
	})
	require.NoError(t, err)
	require.Equal(t, models.CategrafAgentActive, activeResponse.Status)
	require.NotEmpty(t, activeResponse.AgentCredential)

	ticket = models.CategrafEnrollmentTicket{}
	require.NoError(t, rt.Ctx.DB.Where("token_digest = ?", models.CategrafAgentCredentialDigest(newTicketToken)).First(&ticket).Error)
	require.Equal(t, 1, ticket.UsedCount, "repeated heartbeat for the same ticket must not consume another ticket use")
}

func TestReinstallWithSameFingerprintReusesCanonicalAgentID(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	now := time.Now().Unix()
	ticketToken := "reinstall-recovery-ticket"
	ticket := models.CategrafEnrollmentTicket{
		Name: "reinstall recovery", TokenDigest: models.CategrafAgentCredentialDigest(ticketToken),
		MaxUses: 1, AutoApprove: true, ExpiresAt: now + 3600,
	}
	require.NoError(t, rt.Ctx.DB.Create(&ticket).Error)
	old := models.CategrafAgent{
		AgentID: "legacy-random-agent-id", Ident: "node-reinstall-01", Hostname: "node-reinstall-01",
		Status: models.CategrafAgentActive, MachineFingerprint: strings.Repeat("a", 64),
		EnrollmentTicketID: 999, LastHeartbeatAt: now - 3600, CreateAt: now - 7200, UpdateAt: now - 3600,
	}
	require.NoError(t, rt.Ctx.DB.Create(&old).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafAgentCredential{
		AgentID: old.AgentID, Digest: models.CategrafAgentCredentialDigest("old-credential"),
		Scopes: "heartbeat,grpc,remote_write", CreateAt: now - 7200,
	}).Error)

	response, updated, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: "new-deterministic-agent-id", Hostname: old.Ident,
		EnrollmentToken: ticketToken, MachineFingerprint: strings.Repeat("a", 64),
		IdentitySource: "smbios_system_uuid", OS: "linux", Arch: "amd64",
	})
	require.NoError(t, err)
	require.Equal(t, old.AgentID, response.AgentID)
	require.Equal(t, old.AgentID, updated.AgentID)
	require.NotEmpty(t, response.AgentCredential)

	var credentials []models.CategrafAgentCredential
	require.NoError(t, rt.Ctx.DB.Where("agent_id = ?", old.AgentID).Find(&credentials).Error)
	require.Len(t, credentials, 2)
	for _, credential := range credentials {
		if credential.Digest == models.CategrafAgentCredentialDigest("old-credential") {
			require.NotZero(t, credential.RevokedAt)
		}
	}
}

func TestReinstallWithDifferentFingerprintCannotTakeOverIdent(t *testing.T) {
	rt := identityRouter(t,
		&models.CategrafAgent{},
		&models.CategrafEnrollmentTicket{},
		&models.CategrafAgentCredential{},
	)
	now := time.Now().Unix()
	ticketToken := "wrong-machine-recovery-ticket"
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafEnrollmentTicket{
		Name: "recovery", TokenDigest: models.CategrafAgentCredentialDigest(ticketToken),
		MaxUses: 1, AutoApprove: true, ExpiresAt: now + 3600,
	}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafAgent{
		AgentID: "existing-agent", Ident: "shared-ident", Hostname: "shared-ident",
		Status: models.CategrafAgentActive, MachineFingerprint: strings.Repeat("b", 64),
		LastHeartbeatAt: now - 3600,
	}).Error)

	_, _, err := rt.enrollOrTouchAgent(models.HostMeta{
		AgentID: "new-agent", Hostname: "shared-ident", EnrollmentToken: ticketToken,
		MachineFingerprint: strings.Repeat("c", 64),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "different machine fingerprint")
}
