package router

import (
	"errors"
	"net/http"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/gin-gonic/gin"
)

type agentAuthorizeRequest struct {
	AgentID    string `json:"agent_id"`
	Ident      string `json:"ident"`
	Credential string `json:"credential"`
	Scope      string `json:"scope"`
}

func (rt *Router) agentRemoteWrite(c *gin.Context) {
	req := agentAuthorizeRequest{
		AgentID:    strings.TrimSpace(c.GetHeader("X-N9E-Agent-ID")),
		Ident:      strings.TrimSpace(c.GetHeader("X-N9E-Agent-Ident")),
		Credential: strings.TrimSpace(c.GetHeader("X-N9E-Agent-Token")),
		Scope:      "remote_write",
	}
	if req.AgentID == "" || req.Ident == "" || req.Credential == "" {
		c.String(http.StatusUnauthorized, "agent credentials are required")
		return
	}
	if rt.Ctx.IsCenter {
		if _, err := models.CategrafAgentAuthenticate(rt.Ctx, req.AgentID, req.Ident, req.Credential, req.Scope); err != nil {
			if models.IsSQLiteBusyError(err) {
				c.Header("Retry-After", "1")
				c.String(http.StatusServiceUnavailable, "agent registry database is busy; retry remote write")
			} else if models.IsCategrafAgentAuthError(err) {
				c.String(http.StatusUnauthorized, "invalid or revoked agent credential")
			} else {
				c.String(http.StatusInternalServerError, "agent credential validation failed")
			}
			return
		}
	} else {
		response, err := poster.PostByUrlsWithResp[map[string]interface{}](rt.Ctx, "/v1/n9e/center/agent/authorize", req)
		authorized := err == nil && response["status"] == models.CategrafAgentActive
		if !authorized {
			if err != nil {
				var upstreamStatus *poster.HTTPStatusError
				if errors.As(err, &upstreamStatus) && (upstreamStatus.StatusCode == http.StatusUnauthorized || upstreamStatus.StatusCode == http.StatusForbidden) {
					if upstreamStatus.StatusCode == http.StatusUnauthorized {
						c.String(http.StatusUnauthorized, "invalid or revoked agent credential")
					} else {
						c.String(http.StatusForbidden, "agent is not permitted to write")
					}
				} else {
					c.Header("Retry-After", "1")
					c.String(http.StatusServiceUnavailable, "agent credential validation unavailable")
				}
			} else {
				c.String(http.StatusUnauthorized, "invalid or revoked agent credential")
			}
			return
		}
	}
	// Limit untrusted Remote Write payloads before protobuf/snappy decoding.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<20)
	c.Set("n9e_agent_ident", req.Ident)
	rt.remoteWrite(c)
}

// agentLegacyOrBasicAuth preserves /prometheus/v1/write while supporting both
// enrollment-aware Agent credentials and the explicitly enabled legacy shared
// BasicAuth migration path. Anonymous ingestion remains rejected whenever
// RequireAgentCredential is enabled. The dedicated Agent URL remains available
// for clients that choose to use it.
func (rt *Router) agentLegacyOrBasicAuth(c *gin.Context) {
	if strings.TrimSpace(c.GetHeader("X-N9E-Agent-Token")) != "" {
		rt.agentRemoteWrite(c)
		return
	}
	if rt.Pushgw.AllowLegacyAgentBasicAuth && len(rt.HTTP.APIForAgent.BasicAuth) > 0 {
		gin.BasicAuth(rt.HTTP.APIForAgent.BasicAuth)(c)
		if c.IsAborted() {
			return
		}
		rt.remoteWrite(c)
		return
	}
	c.String(http.StatusUnauthorized, "agent credential is required")
}

func (rt *Router) rejectLegacyAgentIngestion(c *gin.Context) {
	c.String(http.StatusUnauthorized, "legacy anonymous agent ingestion is disabled; use the enrollment-aware endpoint")
}
