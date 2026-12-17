package models

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"gorm.io/gorm"
)

const (
	CategrafAgentPending     = "pending"
	CategrafAgentActive      = "active"
	CategrafAgentRetired     = "retired"
	CategrafAgentRevoked     = "revoked"
	CategrafAgentQuarantined = "quarantined"
)

type CategrafAgent struct {
	ID                   int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	AgentID              string  `json:"agent_id" gorm:"type:varchar(64);not null;uniqueIndex:uk_categraf_agent_id"`
	MachineFingerprint   string  `json:"machine_fingerprint" gorm:"type:char(64);not null;default:'';index:idx_categraf_agent_machine_fingerprint"`
	IdentitySource       string  `json:"identity_source" gorm:"type:varchar(64);not null;default:''"`
	Ident                string  `json:"ident" gorm:"type:varchar(191);not null;index:idx_categraf_agent_ident"`
	Hostname             string  `json:"hostname" gorm:"type:varchar(191);not null;default:''"`
	Status               string  `json:"status" gorm:"type:varchar(24);not null;default:'pending';index:idx_categraf_agent_status"`
	HostIP               string  `json:"host_ip" gorm:"type:varchar(128);not null;default:''"`
	OS                   string  `json:"os" gorm:"type:varchar(64);not null;default:''"`
	Arch                 string  `json:"arch" gorm:"type:varchar(32);not null;default:''"`
	AgentVersion         string  `json:"agent_version" gorm:"type:varchar(64);not null;default:''"`
	GroupIDs             []int64 `json:"group_ids" gorm:"type:text;serializer:json"`
	EnrollmentTicketID   int64   `json:"enrollment_ticket_id" gorm:"not null;default:0;index"`
	FirstSeenAt          int64   `json:"first_seen_at" gorm:"not null;default:0"`
	LastHeartbeatAt      int64   `json:"last_heartbeat_at" gorm:"not null;default:0;index"`
	LastGRPCAt           int64   `json:"last_grpc_at" gorm:"column:last_grpc_at;not null;default:0;index:idx_categraf_agent_last_grpc_at"`
	LastRemoteWriteAt    int64   `json:"last_remote_write_at" gorm:"not null;default:0;index"`
	EnrolledAt           int64   `json:"enrolled_at" gorm:"not null;default:0"`
	ApprovedAt           int64   `json:"approved_at" gorm:"not null;default:0"`
	ApprovedBy           string  `json:"approved_by" gorm:"type:varchar(191);not null;default:''"`
	RetiredAt            int64   `json:"retired_at" gorm:"not null;default:0"`
	RetiredBy            string  `json:"retired_by" gorm:"type:varchar(191);not null;default:''"`
	ReEnrolledAt         int64   `json:"re_enrolled_at" gorm:"not null;default:0"`
	ReEnrolledBy         string  `json:"re_enrolled_by" gorm:"type:varchar(191);not null;default:''"`
	RevokedAt            int64   `json:"revoked_at" gorm:"not null;default:0"`
	CredentialStatus     string  `json:"credential_status" gorm:"-"`
	CredentialVersion    string  `json:"credential_version" gorm:"-"`
	CredentialScopes     string  `json:"credential_scopes" gorm:"-"`
	CredentialCreatedAt  int64   `json:"credential_created_at" gorm:"-"`
	CredentialExpiresAt  int64   `json:"credential_expires_at" gorm:"-"`
	CredentialRevokedAt  int64   `json:"credential_revoked_at" gorm:"-"`
	CredentialLastUsedAt int64   `json:"credential_last_used_at" gorm:"-"`
	CreateAt             int64   `json:"create_at" gorm:"not null;default:0"`
	UpdateAt             int64   `json:"update_at" gorm:"not null;default:0"`
}

func (CategrafAgent) TableName() string { return "categraf_agent" }

type CategrafEnrollmentTicket struct {
	ID          int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	Name        string  `json:"name" gorm:"type:varchar(191);not null;default:''"`
	TokenDigest string  `json:"-" gorm:"type:char(64);not null;uniqueIndex:uk_categraf_enroll_digest"`
	MaxUses     int     `json:"max_uses" gorm:"not null;default:1"`
	UsedCount   int     `json:"used_count" gorm:"not null;default:0"`
	AutoApprove bool    `json:"auto_approve" gorm:"not null;default:false"`
	GroupIDs    []int64 `json:"group_ids" gorm:"type:text;serializer:json"`
	ExpiresAt   int64   `json:"expires_at" gorm:"not null;default:0;index"`
	RevokedAt   int64   `json:"revoked_at" gorm:"not null;default:0"`
	CreateAt    int64   `json:"create_at" gorm:"not null;default:0"`
	CreateBy    string  `json:"create_by" gorm:"type:varchar(191);not null;default:''"`
}

func (CategrafEnrollmentTicket) TableName() string { return "categraf_enrollment_ticket" }

type CategrafAgentCredential struct {
	ID         int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	AgentID    string `json:"agent_id" gorm:"type:varchar(64);not null;index:idx_categraf_credential_agent"`
	Digest     string `json:"-" gorm:"type:char(64);not null;uniqueIndex:uk_categraf_credential_digest"`
	Scopes     string `json:"scopes" gorm:"type:varchar(512);not null;default:'heartbeat,grpc,remote_write,config'"`
	ExpiresAt  int64  `json:"expires_at" gorm:"not null;default:0;index"`
	RevokedAt  int64  `json:"revoked_at" gorm:"not null;default:0;index"`
	CreateAt   int64  `json:"create_at" gorm:"not null;default:0"`
	LastUsedAt int64  `json:"last_used_at" gorm:"not null;default:0"`
}

type CategrafAgentAuthError struct {
	message string
}

func (e *CategrafAgentAuthError) Error() string { return e.message }

func NewCategrafAgentAuthError(message string) error {
	return &CategrafAgentAuthError{message: message}
}

func IsCategrafAgentAuthError(err error) bool {
	var authErr *CategrafAgentAuthError
	return errors.As(err, &authErr)
}

func (CategrafAgentCredential) TableName() string { return "categraf_agent_credential" }

// IsSQLiteBusyError reports SQLite lock-contention errors that are safe to retry.
// Do not treat these errors as invalid Agent credentials: the database may be
// temporarily unable to read or write the registry.
func IsSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToUpper(err.Error())
	return strings.Contains(message, "SQLITE_BUSY") ||
		strings.Contains(message, "SQLITE_LOCKED") ||
		strings.Contains(message, "DATABASE IS LOCKED") ||
		strings.Contains(message, "DATABASE TABLE IS LOCKED")
}

func CategrafAgentCredentialDigest(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(sum[:])
}

func CategrafAgentGetByAgentID(c *ctx.Context, agentID string) (*CategrafAgent, error) {
	var agent CategrafAgent
	err := DB(c).Where("agent_id = ?", strings.TrimSpace(agentID)).First(&agent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &agent, nil
}

// CategrafAgentAuthenticate validates a per-agent credential and its lifecycle state.
// Offline is deliberately not a persisted authorization state: a weak network must
// not revoke an otherwise active agent. Retired/revoked/quarantined are hard denies.
func CategrafAgentAuthenticate(c *ctx.Context, agentID, ident, credential string, requiredScope string) (*CategrafAgent, error) {
	agentID = strings.TrimSpace(agentID)
	ident = strings.TrimSpace(ident)
	credential = strings.TrimSpace(credential)
	if agentID == "" || ident == "" || credential == "" {
		return nil, NewCategrafAgentAuthError("agent_id, ident and credential are required")
	}
	var agent CategrafAgent
	if err := DB(c).Where("agent_id = ?", agentID).First(&agent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, NewCategrafAgentAuthError("agent record not found")
		}
		return nil, err
	}
	if agent.Ident != ident {
		return nil, NewCategrafAgentAuthError("agent identity mismatch")
	}
	if agent.Status != CategrafAgentActive {
		return nil, NewCategrafAgentAuthError("agent is not active")
	}
	var cred CategrafAgentCredential
	err := DB(c).Where("agent_id = ? AND digest = ? AND revoked_at = 0", agentID, CategrafAgentCredentialDigest(credential)).First(&cred).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, NewCategrafAgentAuthError("agent credential record not found")
		}
		return nil, err
	}
	now := time.Now().Unix()
	if cred.ExpiresAt > 0 && now >= cred.ExpiresAt {
		return nil, NewCategrafAgentAuthError("agent credential expired")
	}
	if requiredScope != "" && !scopeContains(cred.Scopes, requiredScope) {
		return nil, NewCategrafAgentAuthError("agent credential does not have required scope")
	}
	// Remote Write can arrive in many batches per second. Persist activity
	// timestamps at most once per 30 seconds per credential/agent to avoid
	// turning the authorization check into a database write amplification path.
	if now-cred.LastUsedAt >= 30 {
		_ = DB(c).Model(&CategrafAgentCredential{}).
			Where("id = ? AND last_used_at < ?", cred.ID, now-30).
			Update("last_used_at", now).Error
	}
	field := "last_grpc_at"
	if requiredScope == "heartbeat" {
		field = "last_heartbeat_at"
	}
	if requiredScope == "remote_write" {
		field = "last_remote_write_at"
	}
	var lastActivity int64
	switch field {
	case "last_heartbeat_at":
		lastActivity = agent.LastHeartbeatAt
	case "last_remote_write_at":
		lastActivity = agent.LastRemoteWriteAt
	default:
		lastActivity = agent.LastGRPCAt
	}
	if now-lastActivity >= 30 {
		_ = DB(c).Model(&CategrafAgent{}).
			Where("id = ? AND "+field+" < ?", agent.ID, now-30).
			Update(field, now).Error
	}
	return &agent, nil
}

func scopeContains(scopes, scope string) bool {
	for _, item := range strings.Split(scopes, ",") {
		if strings.TrimSpace(item) == scope || strings.TrimSpace(item) == "*" {
			return true
		}
	}
	return false
}

func CategrafAgentGets(c *ctx.Context, statusFilter, keyword string, limit int) ([]CategrafAgent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	q := DB(c).Model(&CategrafAgent{})
	if statusFilter != "" {
		q = q.Where("status = ?", statusFilter)
	}
	if keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where("ident LIKE ? OR hostname LIKE ? OR agent_id LIKE ? OR machine_fingerprint LIKE ?", like, like, like, like)
	}
	var rows []CategrafAgent
	err := q.Order("last_heartbeat_at desc, id desc").Limit(limit).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	// Load credential metadata in one query. Digest is never copied into the
	// API model; the UI receives only a non-secret row/version identifier.
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.AgentID)
	}
	var credentials []CategrafAgentCredential
	if err := DB(c).Where("agent_id IN ?", ids).Order("id desc").Find(&credentials).Error; err != nil {
		return nil, err
	}
	latest := make(map[string]CategrafAgentCredential, len(ids))
	for _, cred := range credentials {
		if _, exists := latest[cred.AgentID]; !exists {
			latest[cred.AgentID] = cred
		}
	}
	now := time.Now().Unix()
	for i := range rows {
		cred, ok := latest[rows[i].AgentID]
		if !ok {
			rows[i].CredentialStatus = "missing"
			continue
		}
		rows[i].CredentialVersion = "cred-" + strconv.FormatInt(cred.ID, 10)
		rows[i].CredentialScopes = cred.Scopes
		rows[i].CredentialCreatedAt = cred.CreateAt
		rows[i].CredentialExpiresAt = cred.ExpiresAt
		rows[i].CredentialRevokedAt = cred.RevokedAt
		rows[i].CredentialLastUsedAt = cred.LastUsedAt
		switch {
		case cred.RevokedAt > 0:
			rows[i].CredentialStatus = "revoked"
		case cred.ExpiresAt > 0 && now >= cred.ExpiresAt:
			rows[i].CredentialStatus = "expired"
		default:
			rows[i].CredentialStatus = "active"
		}
	}
	return rows, nil
}

func CategrafEnrollmentTicketGets(c *ctx.Context) ([]CategrafEnrollmentTicket, error) {
	var rows []CategrafEnrollmentTicket
	err := DB(c).Order("create_at desc").Limit(500).Find(&rows).Error
	return rows, err
}

// CategrafAgentRetireByIdent retires any active/pending Categraf identity
// when an administrator deletes the corresponding target. The tombstone stays
// in the registry so a still-running old Agent cannot recreate the Target.
func CategrafAgentRetireByIdent(c *ctx.Context, ident, operator string) error {
	now := time.Now().Unix()
	return DB(c).Transaction(func(tx *gorm.DB) error {
		var agents []CategrafAgent
		if err := tx.Where("ident = ? AND status IN ?", strings.TrimSpace(ident), []string{CategrafAgentPending, CategrafAgentActive}).Find(&agents).Error; err != nil {
			return err
		}
		for _, agent := range agents {
			if err := tx.Model(&CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{
				"status": CategrafAgentRetired, "retired_at": now, "retired_by": operator, "update_at": now,
			}).Error; err != nil {
				return err
			}
			if err := tx.Model(&CategrafAgentCredential{}).Where("agent_id = ? AND revoked_at = 0", agent.AgentID).Update("revoked_at", now).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func CategrafAgentRetire(c *ctx.Context, agentID, operator string) error {
	now := time.Now().Unix()
	return DB(c).Transaction(func(tx *gorm.DB) error {
		var agent CategrafAgent
		if err := tx.Where("agent_id = ?", agentID).First(&agent).Error; err != nil {
			return err
		}
		if err := tx.Model(&CategrafAgent{}).Where("id = ?", agent.ID).Updates(map[string]interface{}{
			"status": CategrafAgentRetired, "retired_at": now, "retired_by": operator, "update_at": now,
		}).Error; err != nil {
			return err
		}
		return tx.Model(&CategrafAgentCredential{}).Where("agent_id = ? AND revoked_at = 0", agentID).Update("revoked_at", now).Error
	})
}

func CategrafAgentApprove(c *ctx.Context, agentID, operator string) error {
	now := time.Now().Unix()
	result := DB(c).Model(&CategrafAgent{}).Where("agent_id = ? AND status = ?", agentID, CategrafAgentPending).Updates(map[string]interface{}{
		"status": CategrafAgentActive, "approved_at": now, "approved_by": operator, "enrolled_at": now, "update_at": now,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("pending agent not found")
	}
	return nil
}

func CategrafAgentDeleteEnrollmentTicket(c *ctx.Context, id int64) error {
	return DB(c).Model(&CategrafEnrollmentTicket{}).Where("id = ? AND revoked_at = 0", id).Update("revoked_at", time.Now().Unix()).Error
}

func CategrafAgentTouch(c *ctx.Context, agentID string, field string) error {
	allowed := map[string]bool{"last_heartbeat_at": true, "last_remote_write_at": true, "last_grpc_at": true}
	if !allowed[field] {
		return errors.New("invalid agent activity field")
	}
	return DB(c).Model(&CategrafAgent{}).Where("agent_id = ? AND status = ?", agentID, CategrafAgentActive).Update(field, time.Now().Unix()).Error
}
