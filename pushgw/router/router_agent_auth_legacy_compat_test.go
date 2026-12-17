package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/httpx"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLegacyRemoteWriteRouteAcceptsEnrollmentAwareAuthDispatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rt := &Router{
		HTTP: httpx.Config{APIForAgent: httpx.BasicAuths{Enable: true}},
		Pushgw: pconf.Pushgw{
			RequireAgentCredential:    true,
			AllowLegacyAgentBasicAuth: false,
		},
		Ctx: &ctx.Context{},
	}
	engine := gin.New()
	rt.Config(engine)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/prometheus/v1/write", nil)
	// An Agent token causes the old route to enter agentRemoteWrite, where
	// all three identity fields are required before Registry authorization.
	request.Header.Set("X-N9E-Agent-Token", "test-credential")
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusUnauthorized, recorder.Code)
	require.Equal(t, "agent credentials are required", recorder.Body.String())
}

func TestLegacyRemoteWriteRouteStillRejectsAnonymousIngestion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rt := &Router{
		HTTP: httpx.Config{APIForAgent: httpx.BasicAuths{Enable: true}},
		Pushgw: pconf.Pushgw{
			RequireAgentCredential:    true,
			AllowLegacyAgentBasicAuth: false,
		},
		Ctx: &ctx.Context{},
	}
	engine := gin.New()
	rt.Config(engine)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/prometheus/v1/write", nil)
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusUnauthorized, recorder.Code)
	require.Equal(t, "agent credential is required", recorder.Body.String())
}
