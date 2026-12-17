package router

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/center/ibexgrpc"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// agentRegistryInternalAuth protects Center-only endpoints used by Edge/PushGW/Alert.
// It is deliberately separate from per-Agent credentials and from optional Agent BasicAuth.
func (rt *Router) agentRegistryInternalAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := strings.TrimSpace(rt.Ibex.AgentRegistryInternalToken)
		provided := strings.TrimSpace(c.GetHeader("X-N9E-Internal-Token"))
		if expected == "" || provided == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "internal service authentication required"}})
			return
		}
		c.Next()
	}
}

type agentHeartbeatResponse struct {
	AgentID             string `json:"agent_id"`
	AgentCredential     string `json:"agent_credential,omitempty"`
	CredentialExpiresAt int64  `json:"credential_expires_at,omitempty"`
	Status              string `json:"status"`
	AgentStatus         string `json:"agent_status"`
	Message             string `json:"message,omitempty"`
}

type agentRegistryHTTPError struct {
	statusCode int
	message    string
}

func (e *agentRegistryHTTPError) Error() string { return e.message }

func agentRegistryError(statusCode int, message string) error {
	return &agentRegistryHTTPError{statusCode: statusCode, message: message}
}

func classifyAgentRegistryError(err error) (statusCode int, message string, retryable bool) {
	statusCode = http.StatusInternalServerError
	message = "agent registry operation failed"
	var requestErr *agentRegistryHTTPError
	switch {
	case errors.As(err, &requestErr):
		return requestErr.statusCode, requestErr.message, false
	case models.IsSQLiteBusyError(err):
		return http.StatusServiceUnavailable, "agent registry database is busy; retry heartbeat", true
	default:
		return statusCode, message, false
	}
}

func randomAgentSecret(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (rt *Router) agentHeartbeat(c *gin.Context) {
	req, err := DecodeHeartbeat(c, rt.Alert.Heartbeat.EngineName)
	if err != nil {
		ginx.NewRender(c, http.StatusBadRequest).Message(err)
		return
	}
	result, agent, err := rt.enrollOrTouchAgent(req)
	if err != nil {
		statusCode, message, retryable := classifyAgentRegistryError(err)
		if retryable {
			c.Header("Retry-After", "1")
		} else if statusCode >= http.StatusInternalServerError {
			log.Printf("E! Categraf agent registry heartbeat failed agent_id=%s: %v", strings.TrimSpace(req.AgentID), err)
		}
		ginx.NewRender(c, statusCode).Message(message)
		return
	}
	result.AgentStatus = result.Status
	if result.Status != models.CategrafAgentActive {
		c.Header("Cache-Control", "no-store")
		ginx.NewRender(c).Data(result, nil)
		return
	}

	// Do not keep registration or credential material in Redis meta cache.
	req.AgentID = ""
	req.EnrollmentToken = ""
	req.AgentCredential = ""
	ApplyHeartbeat(req, c, rt.Ctx, rt.MetaSet, rt.IdentSet, rt.TargetCache)
	rt.ensureRegisteredTargetGroups(req.Hostname, agent)

	payload := rt.HeartbeatHook(req.Hostname)
	if payload == nil {
		payload = make(map[string]interface{})
	}
	payload["agent_id"] = result.AgentID
	payload["status"] = result.Status
	payload["agent_status"] = result.Status
	if result.AgentCredential != "" {
		payload["agent_credential"] = result.AgentCredential
		payload["credential_expires_at"] = result.CredentialExpiresAt
	}
	c.Header("Cache-Control", "no-store")
	ginx.NewRender(c).Data(payload, nil)
}

func (rt *Router) enrollOrTouchAgent(meta models.HostMeta) (*agentHeartbeatResponse, *models.CategrafAgent, error) {
	requestedAgentID := strings.TrimSpace(meta.AgentID)
	agentID := requestedAgentID
	ident := strings.TrimSpace(meta.Hostname)
	enrollmentToken := strings.TrimSpace(meta.EnrollmentToken)
	credential := strings.TrimSpace(meta.AgentCredential)
	if agentID == "" || len(agentID) > 64 {
		return nil, nil, agentRegistryError(http.StatusBadRequest, "agent_id is required")
	}
	if ident == "" || len(ident) > 191 {
		return nil, nil, agentRegistryError(http.StatusBadRequest, "valid hostname/ident is required")
	}
	if meta.MachineFingerprint != "" {
		if len(meta.MachineFingerprint) != 64 {
			return nil, nil, agentRegistryError(http.StatusBadRequest, "machine_fingerprint must be a 64-character SHA-256 hex digest")
		}
		if _, decodeErr := hex.DecodeString(meta.MachineFingerprint); decodeErr != nil {
			return nil, nil, agentRegistryError(http.StatusBadRequest, "machine_fingerprint must be hexadecimal")
		}
	}
	if len(meta.IdentitySource) > 64 {
		return nil, nil, agentRegistryError(http.StatusBadRequest, "identity_source is too long")
	}

	now := time.Now().Unix()
	var agent models.CategrafAgent
	var response agentHeartbeatResponse
	response.AgentID = agentID
	reEnrollRetired := false

	var err error
	for attempt := 0; attempt < 2; attempt++ {
		agentID = requestedAgentID
		agent = models.CategrafAgent{}
		response = agentHeartbeatResponse{AgentID: agentID}
		reEnrollRetired = false
		err = models.DB(rt.Ctx).Transaction(func(tx *gorm.DB) error {
			findErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("agent_id = ?", agentID).First(&agent).Error
			exists := findErr == nil
			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}

			if exists {
				if agent.MachineFingerprint != "" && meta.MachineFingerprint != "" && subtle.ConstantTimeCompare([]byte(agent.MachineFingerprint), []byte(meta.MachineFingerprint)) != 1 {
					return agentRegistryError(http.StatusConflict, "agent_id is bound to a different machine fingerprint")
				}
				if agent.Ident != ident {
					if agent.MachineFingerprint == "" || meta.MachineFingerprint == "" {
						return agentRegistryError(http.StatusConflict, "agent_id is already bound to another ident; machine fingerprint is unavailable for safe rename")
					}
					var other int64
					if err := tx.Model(&models.CategrafAgent{}).Where("ident = ? AND status IN ? AND id <> ?", ident, []string{models.CategrafAgentPending, models.CategrafAgentActive}, agent.ID).Count(&other).Error; err != nil {
						return err
					}
					if other > 0 {
						return agentRegistryError(http.StatusConflict, "new ident is already assigned to another active or pending agent")
					}
					if err := tx.Model(&models.CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{"ident": ident, "hostname": ident, "update_at": now}).Error; err != nil {
						return err
					}
					agent.Ident = ident
					agent.Hostname = ident
				}
				switch agent.Status {
				case models.CategrafAgentRetired:
					// A retired identity is denied by default. A newly issued Enrollment
					// Ticket is the explicit administrator authorization to re-enroll
					// this same machine identity. The old Agent credentials remain revoked.
					if enrollmentToken == "" {
						response.Status = agent.Status
						return agentRegistryError(http.StatusForbidden, "agent is retired; a fresh enrollment token is required")
					}
					reEnrollRetired = true
				case models.CategrafAgentRevoked:
					response.Status = agent.Status
					return agentRegistryError(http.StatusForbidden, "agent is revoked; administrator action is required")
				case models.CategrafAgentQuarantined:
					response.Status = agent.Status
					return agentRegistryError(http.StatusForbidden, "agent is quarantined; administrator action is required")
				}
			}

			// A previously issued per-agent credential is the normal path. Weak
			// networks only affect activity timestamps; they never revoke identity.
			if credential != "" && exists && agent.Status == models.CategrafAgentActive {
				var current models.CategrafAgentCredential
				authErr := tx.Where("agent_id = ? AND digest = ? AND revoked_at = 0", agentID, models.CategrafAgentCredentialDigest(credential)).First(&current).Error
				if authErr != nil && !errors.Is(authErr, gorm.ErrRecordNotFound) {
					return authErr
				}
				if authErr == nil && (current.ExpiresAt == 0 || current.ExpiresAt > now) {
					_ = tx.Model(&models.CategrafAgentCredential{}).Where("id = ?", current.ID).Update("last_used_at", now).Error
					agent.LastHeartbeatAt = now
					agent.Hostname = ident
					agent.HostIP = meta.HostIp
					agent.OS = meta.OS
					agent.Arch = meta.Arch
					agent.AgentVersion = meta.AgentVersion
					agent.UpdateAt = now
					if err := tx.Model(&models.CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{
						"machine_fingerprint": meta.MachineFingerprint, "identity_source": meta.IdentitySource,
						"last_heartbeat_at": now, "hostname": ident, "host_ip": meta.HostIp,
						"os": meta.OS, "arch": meta.Arch, "agent_version": meta.AgentVersion, "update_at": now,
					}).Error; err != nil {
						return err
					}
					response.Status = models.CategrafAgentActive
					return nil
				}
			}

			if enrollmentToken == "" {
				if credential != "" {
					return agentRegistryError(http.StatusUnauthorized, "agent_credential_rejected: agent credential is invalid; enrollment token is required")
				}
				return agentRegistryError(http.StatusUnauthorized, "agent credential is missing; enrollment token is required")
			}
			var ticket models.CategrafEnrollmentTicket
			ticketErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("token_digest = ?", models.CategrafAgentCredentialDigest(enrollmentToken)).First(&ticket).Error
			if ticketErr != nil {
				if errors.Is(ticketErr, gorm.ErrRecordNotFound) {
					return agentRegistryError(http.StatusUnauthorized, "invalid enrollment token")
				}
				return ticketErr
			}
			if ticket.RevokedAt > 0 {
				return agentRegistryError(http.StatusForbidden, "enrollment token has been revoked")
			}
			if ticket.ExpiresAt > 0 && ticket.ExpiresAt <= now {
				// A ticket may finish an already-approved first enrollment after
				// expiration only if no credential was ever issued. Existing
				// agents cannot use an expired bootstrap ticket as a permanent
				// recovery secret after losing/expiring their Agent credential.
				var issued int64
				if exists {
					if err := tx.Model(&models.CategrafAgentCredential{}).Where("agent_id = ?", agentID).Count(&issued).Error; err != nil {
						return err
					}
				}
				if issued > 0 {
					return agentRegistryError(http.StatusUnauthorized, "enrollment token has expired; administrator must issue a replacement ticket")
				}
				if !exists || agent.Status != models.CategrafAgentActive {
					return agentRegistryError(http.StatusUnauthorized, "enrollment token has expired")
				}
			}
			// R14 recovery: a reinstall may derive a new deterministic AgentID
			// while the registry still has the pre-R13 random ID. Reuse the old
			// row only when ident AND the previously recorded machine fingerprint
			// match exactly. Legacy rows with no fingerprint are deliberately not
			// auto-adopted; they require an administrator to retire/reconcile them.
			if !exists && meta.MachineFingerprint != "" {
				var candidates []models.CategrafAgent
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ident = ? AND status IN ?", ident, []string{models.CategrafAgentPending, models.CategrafAgentActive}).Limit(2).Find(&candidates).Error; err != nil {
					return err
				}
				if len(candidates) == 1 {
					if candidates[0].MachineFingerprint == "" {
						return agentRegistryError(http.StatusConflict, "legacy agent identity has no machine fingerprint; administrator reconciliation is required")
					}
					if subtle.ConstantTimeCompare([]byte(candidates[0].MachineFingerprint), []byte(meta.MachineFingerprint)) != 1 {
						return agentRegistryError(http.StatusConflict, "ident belongs to a different machine fingerprint")
					}
					agent = candidates[0]
					agentID = agent.AgentID // preserve historical/server-canonical AgentID
					exists = true
					response.AgentID = agentID
				} else if len(candidates) > 1 {
					return agentRegistryError(http.StatusConflict, "multiple active or pending agents share ident; administrator reconciliation is required")
				}
			}

			if !exists {
				if ticket.ExpiresAt > 0 && ticket.ExpiresAt <= now {
					return agentRegistryError(http.StatusUnauthorized, "enrollment token has expired")
				}
				if ticket.MaxUses > 0 && ticket.UsedCount >= ticket.MaxUses {
					return agentRegistryError(http.StatusForbidden, "enrollment token usage limit reached")
				}
				var other int64
				if err := tx.Model(&models.CategrafAgent{}).Where("ident = ? AND status IN ?", ident, []string{models.CategrafAgentPending, models.CategrafAgentActive}).Count(&other).Error; err != nil {
					return err
				}
				if other > 0 {
					return agentRegistryError(http.StatusConflict, "ident is already assigned to another active or pending agent")
				}
				status := models.CategrafAgentPending
				if ticket.AutoApprove {
					status = models.CategrafAgentActive
				}
				agent = models.CategrafAgent{
					AgentID: agentID, Ident: ident, Hostname: ident, Status: status,
					MachineFingerprint: meta.MachineFingerprint, IdentitySource: meta.IdentitySource,
					HostIP: meta.HostIp, OS: meta.OS, Arch: meta.Arch, AgentVersion: meta.AgentVersion,
					GroupIDs: ticket.GroupIDs, EnrollmentTicketID: ticket.ID,
					FirstSeenAt: now, LastHeartbeatAt: now, CreateAt: now, UpdateAt: now,
				}
				if status == models.CategrafAgentActive {
					agent.EnrolledAt = now
					agent.ApprovedAt = now
					agent.ApprovedBy = "enrollment-ticket"
				}
				if err := tx.Create(&agent).Error; err != nil {
					return err
				}
				if err := tx.Model(&ticket).Update("used_count", ticket.UsedCount+1).Error; err != nil {
					return err
				}
			} else if reEnrollRetired {
				// Re-enrollment of a retired identity must use a different, valid
				// ticket. Reusing the old ticket cannot undo an administrative retirement.
				if ticket.ID == agent.EnrollmentTicketID {
					return agentRegistryError(http.StatusForbidden, "retired agent requires a newly issued enrollment token")
				}
				if ticket.MaxUses > 0 && ticket.UsedCount >= ticket.MaxUses {
					return agentRegistryError(http.StatusForbidden, "enrollment token usage limit reached")
				}
				var other int64
				if err := tx.Model(&models.CategrafAgent{}).Where("ident = ? AND status IN ? AND id <> ?", ident, []string{models.CategrafAgentPending, models.CategrafAgentActive}, agent.ID).Count(&other).Error; err != nil {
					return err
				}
				if other > 0 {
					return agentRegistryError(http.StatusConflict, "ident is already assigned to another active or pending agent")
				}
				status := models.CategrafAgentPending
				if ticket.AutoApprove {
					status = models.CategrafAgentActive
				}
				groupIDsJSON, err := json.Marshal(ticket.GroupIDs)
				if err != nil {
					return err
				}
				updates := map[string]interface{}{
					"status": status, "enrollment_ticket_id": ticket.ID, "group_ids": string(groupIDsJSON),
					"hostname": ident, "host_ip": meta.HostIp, "os": meta.OS, "arch": meta.Arch,
					"agent_version": meta.AgentVersion, "last_heartbeat_at": now, "update_at": now,
					"re_enrolled_at": now, "re_enrolled_by": "enrollment-ticket",
				}
				if status == models.CategrafAgentActive {
					updates["approved_at"] = now
					updates["approved_by"] = "enrollment-ticket"
					updates["enrolled_at"] = now
				} else {
					updates["approved_at"] = 0
					updates["approved_by"] = ""
					updates["enrolled_at"] = 0
				}
				if err := tx.Model(&models.CategrafAgent{}).Where("id = ? AND status = ?", agent.ID, models.CategrafAgentRetired).Updates(updates).Error; err != nil {
					return err
				}
				if err := tx.Model(&models.CategrafEnrollmentTicket{}).Where("id = ?", ticket.ID).Update("used_count", ticket.UsedCount+1).Error; err != nil {
					return err
				}
				agent.Status = status
				agent.EnrollmentTicketID = ticket.ID
				agent.GroupIDs = ticket.GroupIDs
				agent.HostIP = meta.HostIp
				agent.OS = meta.OS
				agent.Arch = meta.Arch
				agent.AgentVersion = meta.AgentVersion
			} else {
				if agent.EnrollmentTicketID != ticket.ID {
					// An administrator may issue a fresh batch ticket to recover an
					// Active Agent whose local credential was lost/revoked. This path
					// still requires the new ticket and consumes one ticket use.
					if agent.Status != models.CategrafAgentActive && agent.Status != models.CategrafAgentPending {
						return agentRegistryError(http.StatusForbidden, "enrollment token does not match this agent")
					}
					if ticket.MaxUses > 0 && ticket.UsedCount >= ticket.MaxUses {
						return agentRegistryError(http.StatusForbidden, "enrollment token usage limit reached")
					}
					if err := tx.Model(&models.CategrafAgent{}).Where("id = ?", agent.ID).Update("enrollment_ticket_id", ticket.ID).Error; err != nil {
						return err
					}
					if err := tx.Model(&models.CategrafEnrollmentTicket{}).Where("id = ?", ticket.ID).Update("used_count", ticket.UsedCount+1).Error; err != nil {
						return err
					}
					agent.EnrollmentTicketID = ticket.ID
				}
				if agent.Status == models.CategrafAgentPending {
					if !ticket.AutoApprove {
						response.Status = models.CategrafAgentPending
						response.Message = "waiting for administrator approval"
						return nil
					}
					if err := tx.Model(&models.CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{
						"status": models.CategrafAgentActive, "approved_at": now, "approved_by": "enrollment-ticket", "enrolled_at": now,
					}).Error; err != nil {
						return err
					}
					agent.Status = models.CategrafAgentActive
				}
			}

			agent.LastHeartbeatAt = now
			agent.HostIP = meta.HostIp
			agent.OS = meta.OS
			agent.Arch = meta.Arch
			agent.AgentVersion = meta.AgentVersion
			agent.UpdateAt = now
			if err := tx.Model(&models.CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{
				"machine_fingerprint": meta.MachineFingerprint, "identity_source": meta.IdentitySource,
				"last_heartbeat_at": now, "host_ip": meta.HostIp, "os": meta.OS,
				"arch": meta.Arch, "agent_version": meta.AgentVersion, "update_at": now,
			}).Error; err != nil {
				return err
			}

			if agent.Status == models.CategrafAgentPending {
				response.Status = models.CategrafAgentPending
				response.Message = "waiting for administrator approval"
				return nil
			}
			if agent.Status != models.CategrafAgentActive {
				return agentRegistryError(http.StatusForbidden, "agent is not active")
			}
			// If the previous enrollment response was lost, the agent will retry
			// with its enrollment ticket. Revoke an undelivered credential before
			// issuing a replacement, so retries do not accumulate active secrets.
			if exists {
				if err := revokeAgentCredentialsTx(tx, agentID, 0, now); err != nil {
					return err
				}
			}
			token, err := rt.issueAgentCredentialTx(tx, agentID, now)
			if err != nil {
				return err
			}
			response.Status = models.CategrafAgentActive
			response.AgentCredential = token
			response.CredentialExpiresAt = 0
			return nil
		})
		if !models.IsSQLiteBusyError(err) || attempt == 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return nil, nil, err
	}

	if response.Status == models.CategrafAgentActive {
		// Identity was authorized before the host is placed into the normal
		// target-discovery pipeline.
		ibexgrpc.NotifyConfigsChanged()
	}
	return &response, &agent, nil
}

func revokeAgentCredentialsTx(tx *gorm.DB, agentID string, exceptID int64, now int64) error {
	q := tx.Model(&models.CategrafAgentCredential{}).Where("agent_id = ? AND revoked_at = 0", agentID)
	if exceptID > 0 {
		q = q.Where("id <> ?", exceptID)
	}
	return q.Update("revoked_at", now).Error
}

// Credentials have no fixed expiry in this rollout. This avoids stranding weak-network
// Agents when they are offline longer than a TTL. Security revocation is immediate;
// scheduled rotation can be added with a pending-credential + ACK protocol.
func (rt *Router) issueAgentCredentialTx(tx *gorm.DB, agentID string, now int64) (string, error) {
	token, err := randomAgentSecret(32)
	if err != nil {
		return "", err
	}
	row := models.CategrafAgentCredential{
		AgentID:   agentID,
		Digest:    models.CategrafAgentCredentialDigest(token),
		Scopes:    "heartbeat,grpc,remote_write,config,task_report",
		ExpiresAt: 0,
		CreateAt:  now,
	}
	if err := tx.Create(&row).Error; err != nil {
		return "", err
	}
	return token, nil
}

func (rt *Router) ensureRegisteredTargetGroups(ident string, agent *models.CategrafAgent) {
	if agent == nil || len(agent.GroupIDs) == 0 {
		return
	}

	// Target rows must be created by the existing IdentSet.UpdateTargets
	// pipeline only. ApplyHeartbeat has already queued this ident there.
	// Creating the target here with FirstOrCreate races that asynchronous
	// pipeline (and PushGW /target-update forwarding), which can make both
	// paths observe a missing row and insert duplicate targets when the
	// database was initialized without the legacy unique index.
	// Group associations are keyed by ident and can safely be prepared before
	// the target row appears; the normal target-discovery pipeline will create
	// exactly one target row, and the next cache sync will load its groups.
	existing, err := models.TargetGroupIdsGetByIdent(rt.Ctx, ident)
	if err != nil {
		return // retried on the next authenticated heartbeat
	}
	have := make(map[int64]struct{}, len(existing))
	for _, id := range existing {
		have[id] = struct{}{}
	}
	missing := make([]int64, 0, len(agent.GroupIDs))
	for _, id := range agent.GroupIDs {
		if _, ok := have[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	if err := models.TargetBindBgids(rt.Ctx, []string{ident}, missing, nil); err != nil {
		// Group binding is retried on the next authenticated heartbeat.
	}
}

type agentAuthorizeForm struct {
	AgentID    string `json:"agent_id"`
	Ident      string `json:"ident"`
	Credential string `json:"credential"`
	Scope      string `json:"scope"`
}

func (rt *Router) categrafAgentAuthorize(c *gin.Context) {
	var form agentAuthorizeForm
	ginx.BindJSON(c, &form)
	agent, err := models.CategrafAgentAuthenticate(rt.Ctx, form.AgentID, form.Ident, form.Credential, form.Scope)
	if err != nil {
		statusCode := http.StatusInternalServerError
		message := "agent credential validation failed"
		switch {
		case models.IsSQLiteBusyError(err):
			statusCode = http.StatusServiceUnavailable
			message = "agent registry database is busy; retry authorization"
			c.Header("Retry-After", "1")
		case models.IsCategrafAgentAuthError(err):
			statusCode = http.StatusUnauthorized
			message = err.Error()
		default:
			log.Printf("E! Categraf Agent credential authorization failed agent_id=%s: %v", form.AgentID, err)
		}
		ginx.NewRender(c, statusCode).Message(message)
		return
	}
	ginx.NewRender(c).Data(gin.H{"agent_id": agent.AgentID, "ident": agent.Ident, "status": agent.Status, "group_ids": agent.GroupIDs}, nil)
}

func (rt *Router) categrafAgentGets(c *gin.Context) {
	rows, err := models.CategrafAgentGets(rt.Ctx, c.Query("status"), c.Query("query"), 500)
	if err != nil {
		ginx.Dangerous(err)
		return
	}
	now := time.Now().Unix()
	for i := range rows {
		if rows[i].Status == models.CategrafAgentActive && now-rows[i].LastHeartbeatAt > 900 {
			// Connectivity is a derived display state; do not change authorization state.
			rows[i].Status = "offline"
		} else if rows[i].Status == models.CategrafAgentActive && now-rows[i].LastHeartbeatAt > 180 {
			rows[i].Status = "suspect"
		}
	}
	ginx.NewRender(c).Data(rows, nil)
}

func (rt *Router) categrafEnrollmentTicketGets(c *gin.Context) {
	rows, err := models.CategrafEnrollmentTicketGets(rt.Ctx)
	ginx.NewRender(c).Data(rows, err)
}

type createEnrollmentTicketForm struct {
	Name        string  `json:"name"`
	MaxUses     int     `json:"max_uses"`
	TTLSeconds  int64   `json:"ttl_seconds"`
	AutoApprove bool    `json:"auto_approve"`
	GroupIDs    []int64 `json:"group_ids"`
}

func (rt *Router) categrafEnrollmentTicketAdd(c *gin.Context) {
	var form createEnrollmentTicketForm
	ginx.BindJSON(c, &form)
	form.Name = strings.TrimSpace(form.Name)
	if form.Name == "" {
		form.Name = "Categraf enrollment batch"
	}
	if form.MaxUses <= 0 {
		form.MaxUses = 1
	}
	if form.MaxUses > 100000 {
		ginx.Bomb(http.StatusBadRequest, "max_uses is too large")
	}
	if form.TTLSeconds <= 0 {
		form.TTLSeconds = 24 * 3600
	}
	if form.TTLSeconds > 90*24*3600 {
		ginx.Bomb(http.StatusBadRequest, "ticket TTL cannot exceed 90 days")
	}
	token, err := randomAgentSecret(32)
	ginx.Dangerous(err)
	me := c.MustGet("user").(*models.User)
	row := models.CategrafEnrollmentTicket{
		Name:        form.Name,
		TokenDigest: models.CategrafAgentCredentialDigest(token),
		MaxUses:     form.MaxUses,
		AutoApprove: form.AutoApprove,
		GroupIDs:    form.GroupIDs,
		ExpiresAt:   time.Now().Unix() + form.TTLSeconds,
		CreateAt:    time.Now().Unix(),
		CreateBy:    me.Username,
	}
	if err := models.DB(rt.Ctx).Create(&row).Error; err != nil {
		ginx.Dangerous(err)
		return
	}
	c.Header("Cache-Control", "no-store")
	ginx.NewRender(c).Data(gin.H{"ticket": row, "token": token}, nil)
}

func (rt *Router) categrafEnrollmentTicketRevoke(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		ginx.Bomb(http.StatusBadRequest, "invalid ticket id")
	}
	ginx.NewRender(c).Message(models.CategrafAgentDeleteEnrollmentTicket(rt.Ctx, id))
}

func (rt *Router) categrafAgentApprove(c *gin.Context) {
	me := c.MustGet("user").(*models.User)
	if err := models.CategrafAgentApprove(rt.Ctx, c.Param("agent_id"), me.Username); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ibexgrpc.NotifyConfigsChanged()
	ginx.NewRender(c).Message(nil)
}

func (rt *Router) categrafAgentRetire(c *gin.Context) {
	me := c.MustGet("user").(*models.User)
	agent, err := models.CategrafAgentGetByAgentID(rt.Ctx, c.Param("agent_id"))
	if err != nil {
		ginx.Dangerous(err)
		return
	}
	if agent == nil {
		ginx.Bomb(http.StatusNotFound, "Categraf Agent not found")
	}
	if err := models.CategrafAgentRetire(rt.Ctx, c.Param("agent_id"), me.Username); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ibexgrpc.NotifyAgentRetired(agent.Ident)
	ibexgrpc.NotifyConfigsChanged()
	ginx.NewRender(c).Message(nil)
}
