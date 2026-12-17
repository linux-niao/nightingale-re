package router

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ccfos/nightingale/v6/center/metas"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/ccfos/nightingale/v6/pushgw/idents"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
)

// heartbeat Forward heartbeat request to the center.
func (rt *Router) heartbeat(c *gin.Context) {
	gid := ginx.QueryStr(c, "gid", "")
	overwriteGids := ginx.QueryBool(c, "overwrite_gids", false)
	req, err := HandleHeartbeat(c, rt.Aconf.Heartbeat.EngineName, rt.MetaSet, rt.IdentSet)
	if err != nil {
		logger.Warningf("req:%v heartbeat failed to handle heartbeat err:%v", req, err)
		ginx.Dangerous(err)
	}
	api := "/v1/n9e/center/heartbeat"
	if rt.HeartbeatApi != "" {
		api = rt.HeartbeatApi
	}

	ret, err := poster.PostByUrlsWithResp[map[string]interface{}](rt.Ctx, fmt.Sprintf("%s?gid=%s&overwrite_gids=%t", api, gid, overwriteGids), req)
	if err != nil {
		logger.Warningf("req:%v heartbeat failed to post to center, centerApi:%v err:%v", req, rt.Ctx.CenterApi, err)
	}

	ginx.NewRender(c).Data(ret, err)
}

func HandleHeartbeat(c *gin.Context, engineName string, metaSet *metas.Set, identSet *idents.Set) (models.HostMeta, error) {
	req, err := DecodeHeartbeat(c, engineName)
	if err != nil {
		return req, err
	}
	// The legacy path must not forward enrollment secrets into Center metadata.
	req.AgentID = ""
	req.AgentCredential = ""
	req.EnrollmentToken = ""
	StoreHeartbeat(req, metaSet, identSet)
	return req, nil
}

// agentHeartbeat is the enrollment-aware path. Center validates the batch
// enrollment ticket or the agent credential before this PushGW marks the host
// as recently seen or forwards its metadata to the local cache.
func (rt *Router) agentHeartbeat(c *gin.Context) {
	req, err := DecodeHeartbeat(c, rt.Aconf.Heartbeat.EngineName)
	if err != nil {
		ginx.NewRender(c, 400).Message(err)
		return
	}
	ret, err := poster.PostByUrlsWithResp[map[string]interface{}](rt.Ctx, "/v1/n9e/center/agent/heartbeat", req)
	if err != nil {
		if !renderAgentHeartbeatUpstreamError(c, err) {
			ginx.NewRender(c, http.StatusBadGateway).Message(err)
		}
		return
	}
	status, _ := ret["status"].(string)
	if status == "active" {
		StoreHeartbeat(req, rt.MetaSet, rt.IdentSet)
	}
	c.Header("Cache-Control", "no-store")
	ginx.NewRender(c).Data(ret, nil)
}

// renderAgentHeartbeatUpstreamError preserves Center's business/authentication
// status for Agent clients. In particular, the retired-identity 403 challenge
// must reach Categraf unchanged so it can retry with a freshly issued ticket.
func renderAgentHeartbeatUpstreamError(c *gin.Context, err error) bool {
	var statusErr *poster.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode < 400 || statusErr.StatusCode >= 500 {
		return false
	}
	c.Header("Cache-Control", "no-store")
	if statusErr.Body == "" {
		c.JSON(statusErr.StatusCode, gin.H{"err": http.StatusText(statusErr.StatusCode)})
		return true
	}
	c.Data(statusErr.StatusCode, "application/json; charset=utf-8", []byte(statusErr.Body))
	return true
}

// DecodeHeartbeat only parses the request. New enrollment endpoints must not
// add an untrusted hostname to MetaSet/IdentSet before Center authorizes it.
func DecodeHeartbeat(c *gin.Context, engineName string) (models.HostMeta, error) {
	var bs []byte
	var err error
	var r *gzip.Reader
	var req models.HostMeta
	if c.GetHeader("Content-Encoding") == "gzip" {
		r, err = gzip.NewReader(c.Request.Body)
		if err != nil {
			return req, err
		}
		defer r.Close()
		bs, err = io.ReadAll(io.LimitReader(r, (1<<20)+1))
		if err != nil {
			return req, err
		}
	} else {
		defer c.Request.Body.Close()
		bs, err = io.ReadAll(io.LimitReader(c.Request.Body, (1<<20)+1))
		if err != nil {
			return req, err
		}
	}
	if len(bs) > 1<<20 {
		return req, fmt.Errorf("heartbeat payload exceeds 1 MiB limit")
	}
	if err = json.Unmarshal(bs, &req); err != nil {
		return req, err
	}
	if req.Hostname == "" {
		return req, fmt.Errorf("hostname is required")
	}
	req.Offset = time.Now().UnixMilli() - req.UnixTime
	req.RemoteAddr = c.ClientIP()
	req.EngineName = engineName
	return req, nil
}

func StoreHeartbeat(req models.HostMeta, metaSet *metas.Set, identSet *idents.Set) {
	// Never retain long-lived or bootstrap credentials in Redis metadata.
	req.AgentCredential = ""
	req.EnrollmentToken = ""
	metaSet.Set(req.Hostname, req)
	identSet.MSet(map[string]struct{}{req.Hostname: {}})
}
