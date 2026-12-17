package router

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/center/ibexgrpc"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// CategrafConfigWithFormat mirrors flashcat.cloud/categraf/pkg/cfg.ConfigWithFormat
// in Categraf v0.5.26. Do not change these JSON field names: HTTPProvider
// unmarshals this structure directly.
type CategrafConfigWithFormat struct {
	Config string `json:"config"`
	Format string `json:"format"`
}

type categrafProviderResponse struct {
	Version         string                                         `json:"version"`
	Configs         map[string]map[string]CategrafConfigWithFormat `json:"configs"`
	DisabledPlugins []string                                       `json:"disabled_plugins,omitempty"`
}

type categrafConfigVersionEntry struct {
	Plugin   string `json:"plugin"`
	Checksum string `json:"checksum"`
}

type categrafConfigVersionPayload struct {
	Configs         []categrafConfigVersionEntry `json:"configs"`
	DisabledPlugins []string                     `json:"disabled_plugins"`
}

// buildCategrafProviderResponse produces the exact payload consumed by the
// Categraf v0.5.26 HTTP Provider:
//   - configs[plugin][checksum] = {config, format}
//   - version is a deterministic signature of the effective config set.
//
// The checksum is a content identity, not an authorization token. Including
// the format prevents identical text interpreted as TOML and YAML from
// collapsing into the same remote config object.
func buildCategrafProviderResponse(records []models.CategrafRemoteConfig) categrafProviderResponse {
	configs := make(map[string]map[string]CategrafConfigWithFormat)
	entries := make([]categrafConfigVersionEntry, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	activePlugins := make(map[string]struct{})
	disabledSet := make(map[string]struct{})

	for _, record := range records {
		plugin := strings.ToLower(strings.TrimSpace(record.Plugin))
		if plugin == "" {
			continue
		}
		if record.Disabled {
			disabledSet[plugin] = struct{}{}
			continue
		}
		format := strings.ToLower(strings.TrimSpace(record.Format))
		if strings.TrimSpace(record.Content) == "" {
			continue
		}

		sum := sha256.Sum256([]byte(format + "\x00" + record.Content))
		checksum := hex.EncodeToString(sum[:])
		identity := plugin + "\x00" + checksum
		if _, exists := seen[identity]; exists {
			continue
		}
		seen[identity] = struct{}{}
		activePlugins[plugin] = struct{}{}

		if configs[plugin] == nil {
			configs[plugin] = make(map[string]CategrafConfigWithFormat)
		}
		configs[plugin][checksum] = CategrafConfigWithFormat{
			Config: record.Content,
			Format: format,
		}
		entries = append(entries, categrafConfigVersionEntry{Plugin: plugin, Checksum: checksum})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Plugin == entries[j].Plugin {
			return entries[i].Checksum < entries[j].Checksum
		}
		return entries[i].Plugin < entries[j].Plugin
	})
	disabledPlugins := make([]string, 0, len(disabledSet))
	for plugin := range disabledSet {
		if _, active := activePlugins[plugin]; !active {
			disabledPlugins = append(disabledPlugins, plugin)
		}
	}
	sort.Strings(disabledPlugins)
	versionBytes, _ := json.Marshal(categrafConfigVersionPayload{Configs: entries, DisabledPlugins: disabledPlugins})
	versionSum := sha256.Sum256(versionBytes)

	return categrafProviderResponse{
		Version:         hex.EncodeToString(versionSum[:]),
		Configs:         configs,
		DisabledPlugins: disabledPlugins,
	}
}

func (rt *Router) categrafRemoteConfigGets(c *gin.Context) {
	keyword := c.Query("query")
	plugin := c.Query("plugin")
	list, err := models.CategrafRemoteConfigGets(rt.Ctx, keyword, plugin)
	ginx.NewRender(c).Data(list, err)
}

func (rt *Router) categrafRemoteConfigAdd(c *gin.Context) {
	var form models.CategrafRemoteConfig
	ginx.BindJSON(c, &form)

	me := c.MustGet("user").(*models.User)
	form.CreateBy = me.Username
	form.UpdateBy = me.Username
	if err := models.CategrafRemoteConfigAdd(rt.Ctx, &form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ibexgrpc.NotifyConfigsChanged()
	ginx.NewRender(c).Data(form, nil)
}

func (rt *Router) categrafRemoteConfigPut(c *gin.Context) {
	var form models.CategrafRemoteConfig
	ginx.BindJSON(c, &form)
	if form.ID <= 0 {
		ginx.Bomb(http.StatusBadRequest, "id is required")
	}

	old, err := models.CategrafRemoteConfigGet(rt.Ctx, form.ID)
	if err != nil && err != gorm.ErrRecordNotFound {
		ginx.Dangerous(err)
	}
	if err == gorm.ErrRecordNotFound || old == nil {
		ginx.Bomb(http.StatusNotFound, "categraf config not found")
	}

	me := c.MustGet("user").(*models.User)
	form.CreateAt = old.CreateAt
	form.CreateBy = old.CreateBy
	form.UpdateBy = me.Username
	if err := models.CategrafRemoteConfigUpdate(rt.Ctx, &form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ibexgrpc.NotifyConfigsChanged()
	ginx.NewRender(c).Message(nil)
}

func (rt *Router) categrafRemoteConfigDel(c *gin.Context) {
	var form idsForm
	ginx.BindJSON(c, &form)
	form.Verify()
	err := models.CategrafRemoteConfigDel(rt.Ctx, form.Ids)
	if err == nil {
		ibexgrpc.NotifyConfigsChanged()
	}
	ginx.NewRender(c).Message(err)
}

type categrafRemoteConfigBatchForm struct {
	Configs []models.CategrafRemoteConfig `json:"configs"`
}

func (rt *Router) categrafRemoteConfigAddBatch(c *gin.Context) {
	var form categrafRemoteConfigBatchForm
	ginx.BindJSON(c, &form)
	me := c.MustGet("user").(*models.User)
	for i := range form.Configs {
		form.Configs[i].CreateBy = me.Username
		form.Configs[i].UpdateBy = me.Username
		if form.Configs[i].TemplateID != 0 {
			template, err := models.CategrafConfigTemplateGet(rt.Ctx, form.Configs[i].TemplateID)
			if err != nil {
				ginx.NewRender(c).Message(err)
				return
			}
			if err := rt.validateCategrafTemplateTarget(template); err != nil {
				ginx.NewRender(c).Message(err)
				return
			}
		}
	}
	if err := models.CategrafRemoteConfigAddBatch(rt.Ctx, form.Configs); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ibexgrpc.NotifyConfigsChanged()
	ginx.NewRender(c).Data(form.Configs, nil)
}

func (rt *Router) categrafConfigTemplateGets(c *gin.Context) {
	list, err := models.CategrafConfigTemplateGets(rt.Ctx, c.Query("query"))
	ginx.NewRender(c).Data(list, err)
}

func (rt *Router) validateCategrafTemplateTarget(template *models.CategrafConfigTemplate) error {
	if template.ScopeType != models.CategrafTemplateScopeHost {
		return nil
	}
	var agent models.CategrafAgent
	err := models.DB(rt.Ctx).Where("ident = ? AND status IN ?", template.TargetIdent, []string{"active", "suspect", "offline"}).First(&agent).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return fmt.Errorf("host-specific template target %q is not a registered and approved Agent", template.TargetIdent)
		}
		return err
	}
	return nil
}

func (rt *Router) categrafConfigTemplateAdd(c *gin.Context) {
	var form models.CategrafConfigTemplate
	ginx.BindJSON(c, &form)
	if err := form.Verify(); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	if err := rt.validateCategrafTemplateTarget(&form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	me := c.MustGet("user").(*models.User)
	form.CreateBy, form.UpdateBy = me.Username, me.Username
	if err := models.CategrafConfigTemplateAdd(rt.Ctx, &form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ginx.NewRender(c).Data(form, nil)
}

func (rt *Router) categrafConfigTemplatePut(c *gin.Context) {
	var form models.CategrafConfigTemplate
	ginx.BindJSON(c, &form)
	if form.ID <= 0 {
		ginx.Bomb(http.StatusBadRequest, "built-in templates are read-only; copy them before editing")
	}
	old, err := models.CategrafConfigTemplateGet(rt.Ctx, form.ID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			ginx.Bomb(http.StatusNotFound, "template not found")
		}
		ginx.Dangerous(err)
	}
	if err := form.Verify(); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	if err := rt.validateCategrafTemplateTarget(&form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	me := c.MustGet("user").(*models.User)
	form.CreateAt, form.CreateBy = old.CreateAt, old.CreateBy
	form.UpdateBy = me.Username
	if err := models.CategrafConfigTemplateUpdate(rt.Ctx, &form); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ginx.NewRender(c).Data(form, nil)
}

func (rt *Router) categrafConfigTemplateDel(c *gin.Context) {
	var form idsForm
	ginx.BindJSON(c, &form)
	form.Verify()
	if err := models.CategrafConfigTemplateDel(rt.Ctx, form.Ids); err != nil {
		ginx.NewRender(c).Message(err)
		return
	}
	ginx.NewRender(c).Message(nil)
}

type categrafAgentTokenForm struct {
	Ident string `json:"ident"`
}

func categrafAgentTokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newCategrafAgentToken() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

// categrafAgentTokenIssue creates a per-host credential. Only its SHA-256
// digest is persisted; rotating it revokes the previous token immediately.
func (rt *Router) categrafAgentTokenIssue(c *gin.Context) {
	var form categrafAgentTokenForm
	ginx.BindJSON(c, &form)
	form.Ident = strings.TrimSpace(form.Ident)
	if form.Ident == "" || len(form.Ident) > 191 {
		ginx.Bomb(http.StatusBadRequest, "valid ident is required")
	}

	target, err := models.TargetGetByIdent(rt.Ctx, form.Ident)
	ginx.Dangerous(err)
	if target == nil {
		ginx.Bomb(http.StatusNotFound, "target not found")
	}

	token, err := newCategrafAgentToken()
	ginx.Dangerous(err)
	me := c.MustGet("user").(*models.User)
	row := models.SourceToken{
		SourceType: models.SourceTypeCategrafAgent,
		SourceId:   form.Ident,
		Token:      categrafAgentTokenDigest(token),
		Note:       "Categraf Agent control token (HTTP/gRPC)",
		CreateAt:   time.Now().Unix(),
		CreateBy:   me.Username,
	}

	// Replace the prior credential in one transaction, so the old token
	// cannot remain valid after the UI reports successful rotation.
	err = models.DB(rt.Ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_type = ? AND source_id = ?", models.SourceTypeCategrafAgent, form.Ident).
			Delete(&models.SourceToken{}).Error; err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	ginx.Dangerous(err)

	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	ginx.NewRender(c).Data(gin.H{"ident": form.Ident, "token": token}, nil)
}

func lastQueryValue(c *gin.Context, key string) string {
	values := c.Request.URL.Query()[key]
	if len(values) == 0 {
		return ""
	}
	// Categraf appends agent_hostname/version after its global-label query
	// parameters. Prefer the last value if a global label happens to use one
	// of these reserved names.
	return values[len(values)-1]
}

// categrafRemoteConfigs is the pull endpoint called by Categraf v0.5.26's
// HTTPProvider. The agent sends agent_hostname and its last applied version;
// the server sends the complete effective config set only when that version
// differs. Categraf's own HTTPProvider performs the periodic polling/reload.
func (rt *Router) categrafRemoteConfigs(c *gin.Context) {
	ident := strings.TrimSpace(lastQueryValue(c, "agent_hostname"))
	if ident == "" {
		// Keep compatibility with older/custom HTTP Provider builds that used
		// the host query parameter documented by earlier Categraf releases.
		ident = strings.TrimSpace(lastQueryValue(c, "host"))
	}
	if ident == "" || len(ident) > 191 {
		c.JSON(http.StatusBadRequest, gin.H{"version": "", "configs": gin.H{}})
		return
	}
	if agent := strings.TrimSpace(c.Query("agent")); agent != "" && !strings.EqualFold(agent, "categraf") {
		c.JSON(http.StatusBadRequest, gin.H{"version": "", "configs": gin.H{}})
		return
	}

	// The hostname is supplied by the client, so it is not an identity proof.
	// Require a host-bound token. This endpoint is intentionally outside the
	// legacy shared Agent API BasicAuth group, so legacy credentials cannot be
	// used as a substitute for the per-Agent identity. Otherwise one registered
	// host could request another host's plugin configs (which may contain secrets).
	providedToken := strings.TrimSpace(c.GetHeader("X-N9E-Agent-Token"))
	agentID := strings.TrimSpace(c.GetHeader("X-N9E-Agent-ID"))
	if agentID == "" {
		agentID = strings.TrimSpace(c.Query("agent_id"))
	}
	if providedToken == "" {
		c.JSON(http.StatusUnauthorized, categrafProviderResponse{Version: "", Configs: map[string]map[string]CategrafConfigWithFormat{}})
		return
	}
	if agentID != "" {
		if _, err := models.CategrafAgentAuthenticate(rt.Ctx, agentID, ident, providedToken, "config"); err != nil {
			c.JSON(http.StatusUnauthorized, categrafProviderResponse{Version: "", Configs: map[string]map[string]CategrafConfigWithFormat{}})
			return
		}
	} else {
		// Legacy SourceToken compatibility path. New enrolled clients must
		// always send X-N9E-Agent-ID and use the Agent Credential table.
		tokenRow, err := models.GetSourceTokenBySource(rt.Ctx, models.SourceTypeCategrafAgent, ident, categrafAgentTokenDigest(providedToken))
		if err != nil && err != gorm.ErrRecordNotFound {
			ginx.Dangerous(err)
			return
		}
		if tokenRow == nil || tokenRow.IsExpired() {
			c.JSON(http.StatusUnauthorized, categrafProviderResponse{Version: "", Configs: map[string]map[string]CategrafConfigWithFormat{}})
			return
		}
	}

	// The host must also exist in Nightingale's target inventory before the
	// token is accepted for config retrieval.
	target, err := models.TargetGetByIdent(rt.Ctx, ident)
	if err != nil {
		ginx.Dangerous(err)
		return
	}
	if target == nil {
		// A previously registered host may have been removed from the target
		// inventory while it still has an HTTP Provider token. Return the empty
		// config-set version so the agent can remove its old remote inputs.
		response := buildCategrafProviderResponse(nil)
		if clientVersion := strings.TrimSpace(lastQueryValue(c, "version")); clientVersion != "" && clientVersion == response.Version {
			response.Configs = nil
		}
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
		c.JSON(http.StatusOK, response)
		return
	}

	groupIDs, err := models.TargetGroupIdsGetByIdent(rt.Ctx, ident)
	if err != nil {
		ginx.Dangerous(err)
		return
	}
	records, err := models.CategrafRemoteConfigGetsForHostWithDisabled(rt.Ctx, ident, groupIDs)
	if err != nil {
		ginx.Dangerous(err)
		return
	}

	response := buildCategrafProviderResponse(records)
	if clientVersion := strings.TrimSpace(lastQueryValue(c, "version")); clientVersion != "" && clientVersion == response.Version {
		// HTTPProvider checks Version first and will not call its config diff
		// path when it is unchanged. Omitting Configs saves bandwidth.
		response.Configs = nil
	}

	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.Header("X-Content-Type-Options", "nosniff")
	c.JSON(http.StatusOK, response)
}
