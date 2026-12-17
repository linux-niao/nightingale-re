package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBuildCategrafProviderResponse_MatchesHTTPProviderContract(t *testing.T) {
	records := []models.CategrafRemoteConfig{
		{Plugin: "mysql", Format: "toml", Content: "[[instances]]\naddress=\"127.0.0.1:3306\""},
		{Plugin: "redis", Format: "yaml", Content: "instances: []"},
		{Plugin: "mysql", Format: "toml", Content: "[[instances]]\naddress=\"127.0.0.1:3306\""}, // duplicate content is de-duplicated
	}

	response := buildCategrafProviderResponse(records)
	require.NotEmpty(t, response.Version)
	require.Len(t, response.Configs, 2)
	require.Len(t, response.Configs["mysql"], 1)
	require.Len(t, response.Configs["redis"], 1)
	for _, config := range response.Configs["mysql"] {
		require.Contains(t, config.Config, "127.0.0.1:3306")
		require.Equal(t, "toml", config.Format)
	}

	changed := buildCategrafProviderResponse([]models.CategrafRemoteConfig{
		{Plugin: "mysql", Format: "toml", Content: "[[instances]]\naddress=\"127.0.0.1:3307\""},
	})
	require.NotEqual(t, response.Version, changed.Version)
}

func TestCategrafRemoteConfigs_ReturnsConfigsOnlyWhenVersionChanges(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.TargetBusiGroup{}, &models.CategrafRemoteConfig{}, &models.SourceToken{})
	require.NoError(t, rt.Ctx.DB.Create(&models.Target{Ident: "node-a"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.SourceToken{
		SourceType: models.SourceTypeCategrafAgent,
		SourceId:   "node-a",
		Token:      categrafAgentTokenDigest("test-token-node-a"),
	}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafRemoteConfig{
		Name: "mysql-node-a", Plugin: "mysql", Format: "toml",
		Content:   "[[instances]]\naddress=\"127.0.0.1:3306\"",
		ScopeType: models.CategrafConfigScopeHost, TargetIdents: []string{"node-a"},
	}).Error)

	engine := gin.New()
	engine.GET("/v1/n9e/categraf/configs", rt.categrafRemoteConfigs)

	request := httptest.NewRequest(http.MethodGet, "/v1/n9e/categraf/configs?agent_hostname=node-a", nil)
	request.Header.Set("X-N9E-Agent-Token", "test-token-node-a")
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)

	var first categrafProviderResponse
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &first))
	require.NotEmpty(t, first.Version)
	require.Len(t, first.Configs["mysql"], 1)

	request = httptest.NewRequest(http.MethodGet, "/v1/n9e/categraf/configs?agent_hostname=node-a&version="+first.Version, nil)
	request.Header.Set("X-N9E-Agent-Token", "test-token-node-a")
	writer = httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)

	var second map[string]interface{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &second))
	require.Equal(t, first.Version, second["version"])
	require.Nil(t, second["configs"])
}

func TestCategrafRemoteConfigs_DoesNotReturnConfigForUnknownHost(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.CategrafRemoteConfig{}, &models.SourceToken{})
	require.NoError(t, rt.Ctx.DB.Create(&models.SourceToken{
		SourceType: models.SourceTypeCategrafAgent,
		SourceId:   "not-registered",
		Token:      categrafAgentTokenDigest("test-token-unknown"),
	}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafRemoteConfig{
		Name: "all-hosts", Plugin: "cpu", Format: "toml", Content: "interval = 15",
		ScopeType: models.CategrafConfigScopeAll,
	}).Error)

	engine := gin.New()
	engine.GET("/v1/n9e/categraf/configs", rt.categrafRemoteConfigs)
	request := httptest.NewRequest(http.MethodGet, "/v1/n9e/categraf/configs?agent_hostname=not-registered", nil)
	request.Header.Set("X-N9E-Agent-Token", "test-token-unknown")
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)

	var got categrafProviderResponse
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &got))
	require.NotEmpty(t, got.Version)
	require.Empty(t, got.Configs)
}

func TestCategrafRemoteConfigs_RequiresHostBoundToken(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.CategrafRemoteConfig{}, &models.SourceToken{})
	require.NoError(t, rt.Ctx.DB.Create(&models.Target{Ident: "node-a"}).Error)
	engine := gin.New()
	engine.GET("/v1/n9e/categraf/configs", rt.categrafRemoteConfigs)
	request := httptest.NewRequest(http.MethodGet, "/v1/n9e/categraf/configs?agent_hostname=node-a", nil)
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusUnauthorized, writer.Code)
}

func TestCategrafAgentTokenIssueRotatesAndStoresOnlyDigest(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.SourceToken{})
	require.NoError(t, rt.Ctx.DB.Create(&models.Target{Ident: "node-a"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.SourceToken{
		SourceType: models.SourceTypeCategrafAgent,
		SourceId:   "node-a",
		Token:      categrafAgentTokenDigest("old-token"),
	}).Error)

	engine := gin.New()
	engine.POST("/token", func(c *gin.Context) {
		c.Set("user", &models.User{Username: "admin"})
		rt.categrafAgentTokenIssue(c)
	})
	request := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(`{"ident":"node-a"}`))
	request.Header.Set("Content-Type", "application/json")
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusOK, writer.Code, writer.Body.String())

	var response struct {
		Dat struct {
			Ident string `json:"ident"`
			Token string `json:"token"`
		} `json:"dat"`
	}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &response))
	require.Equal(t, "node-a", response.Dat.Ident)
	require.NotEmpty(t, response.Dat.Token)
	require.NotEqual(t, "old-token", response.Dat.Token)

	var rows []models.SourceToken
	require.NoError(t, rt.Ctx.DB.Where("source_type = ? AND source_id = ?", models.SourceTypeCategrafAgent, "node-a").Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, categrafAgentTokenDigest(response.Dat.Token), rows[0].Token)
	require.NotEqual(t, response.Dat.Token, rows[0].Token)
}

func TestCategrafRemoteConfigs_CannotUseAnotherHostsToken(t *testing.T) {
	rt := identityRouter(t, &models.Target{}, &models.CategrafRemoteConfig{}, &models.SourceToken{})
	require.NoError(t, rt.Ctx.DB.Create(&[]models.Target{{Ident: "node-a"}, {Ident: "node-b"}}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.SourceToken{
		SourceType: models.SourceTypeCategrafAgent,
		SourceId:   "node-a",
		Token:      categrafAgentTokenDigest("token-for-node-a"),
	}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.CategrafRemoteConfig{
		Name: "node-b-secret", Plugin: "mysql", Format: "toml",
		Content:   "[[instances]]\naddress = \"db-b.internal:3306\"",
		ScopeType: models.CategrafConfigScopeHost, TargetIdents: []string{"node-b"},
	}).Error)

	engine := gin.New()
	engine.GET("/v1/n9e/categraf/configs", rt.categrafRemoteConfigs)
	request := httptest.NewRequest(http.MethodGet, "/v1/n9e/categraf/configs?agent_hostname=node-b", nil)
	request.Header.Set("X-N9E-Agent-Token", "token-for-node-a")
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	require.Equal(t, http.StatusUnauthorized, writer.Code)
}
