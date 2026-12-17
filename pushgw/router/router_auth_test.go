package router

import (
	"testing"

	"github.com/gin-gonic/gin"

	n9ectx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
)

// Regression test for startup panic: ginx.BasicAuth panics when given an
// empty account list. This can happen when APIForService has credentials but
// APIForAgent does not, or when both optional BasicAuth sections are empty.
func TestConfigDoesNotPanicWithOptionalBasicAuthUnset(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		agentAuth   gin.Accounts
		serviceAuth gin.Accounts
	}{
		{name: "neither configured"},
		{name: "service credentials only", serviceAuth: gin.Accounts{"svc": "secret"}},
		{name: "agent credentials only", agentAuth: gin.Accounts{"agent": "secret"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			rt := &Router{Ctx: &n9ectx.Context{}}
			rt.HTTP.APIForAgent.Enable = true
			rt.HTTP.APIForAgent.BasicAuth = tt.agentAuth
			rt.HTTP.APIForService.BasicAuth = tt.serviceAuth

			// Config registers handlers only; the runtime dependencies are not
			// touched until a request invokes one of those handlers.
			rt.Config(r)
		})
	}
}

func TestBasicAuthIfConfigured(t *testing.T) {
	if got := basicAuthIfConfigured(nil); got != nil {
		t.Fatal("expected nil middleware for an empty account list")
	}
	accounts := ginx.Accounts{{User: "agent", Password: "secret"}}
	if got := basicAuthIfConfigured(accounts); got == nil {
		t.Fatal("expected middleware when credentials are configured")
	}
}

// In the embedded Center process, center/router.Config registers the legacy
// heartbeat endpoint before pushgw/router.Config is called. PushGW must not
// register the same method/path a second time.
func TestConfigDoesNotDuplicateLegacyHeartbeatInEmbeddedCenter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, requireCredential := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy-mode", true: "credential-mode"}[requireCredential], func(t *testing.T) {
			r := gin.New()
			r.POST("/v1/n9e/heartbeat", func(c *gin.Context) { c.Status(204) })       // Center-owned legacy route.
			r.POST("/v1/n9e/agent/heartbeat", func(c *gin.Context) { c.Status(204) }) // Center-owned enrollment route.

			rt := &Router{Ctx: &n9ectx.Context{IsCenter: true}}
			rt.HTTP.APIForAgent.Enable = true
			rt.Pushgw.RequireAgentCredential = requireCredential
			rt.Config(r)

			count := 0
			for _, route := range r.Routes() {
				if route.Method == "POST" && route.Path == "/v1/n9e/heartbeat" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("expected exactly one Center-owned legacy heartbeat route, got %d", count)
			}
			count = 0
			for _, route := range r.Routes() {
				if route.Method == "POST" && route.Path == "/v1/n9e/agent/heartbeat" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("expected exactly one Center-owned enrollment heartbeat route, got %d", count)
			}
		})
	}
}

func TestConfigKeepsLegacyHeartbeatOnStandalonePushGW(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	rt := &Router{Ctx: &n9ectx.Context{IsCenter: false}}
	rt.HTTP.APIForAgent.Enable = true
	rt.Config(r)

	count := 0
	for _, route := range r.Routes() {
		if route.Method == "POST" && route.Path == "/v1/n9e/heartbeat" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected standalone PushGW to register one legacy heartbeat route, got %d", count)
	}
}
