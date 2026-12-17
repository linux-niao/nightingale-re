package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRenderAgentHeartbeatUpstreamErrorPreservesRetiredStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const body = `{"err":"agent is retired; a fresh enrollment token is required"}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)

	handled := renderAgentHeartbeatUpstreamError(ctx, &poster.HTTPStatusError{
		StatusCode: http.StatusForbidden,
		Body:       body,
	})

	require.True(t, handled)
	require.Equal(t, http.StatusForbidden, recorder.Code)
	require.Equal(t, body, recorder.Body.String())
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
}

func TestRenderAgentHeartbeatUpstreamErrorDoesNotForwardServerErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)

	handled := renderAgentHeartbeatUpstreamError(ctx, &poster.HTTPStatusError{
		StatusCode: http.StatusBadGateway,
		Body:       `{"err":"upstream unavailable"}`,
	})

	require.False(t, handled)
	require.Equal(t, http.StatusOK, recorder.Code, "the caller is responsible for mapping this to 502")
}
