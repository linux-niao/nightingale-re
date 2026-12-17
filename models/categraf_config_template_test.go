package models

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltinCategrafConfigTemplatesLoadAndValidate(t *testing.T) {
	templates, err := BuiltinCategrafConfigTemplates()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(templates), 20)

	seen := make(map[string]struct{}, len(templates))
	for _, template := range templates {
		require.Less(t, template.ID, int64(0))
		require.True(t, template.BuiltIn)
		require.NotEmpty(t, template.Name)
		require.NotEmpty(t, template.Plugin)
		require.NotEmpty(t, template.Content)
		require.Equal(t, "toml", template.Format)
		if _, exists := seen[template.Plugin]; exists {
			t.Fatalf("duplicate built-in template plugin %q", template.Plugin)
		}
		seen[template.Plugin] = struct{}{}
		require.NoError(t, validateCategrafConfigContent(template.Format, template.Content), template.Plugin)
	}
}

func TestCategrafConfigTemplateVerify(t *testing.T) {
	shared := CategrafConfigTemplate{
		Name: "Linux CPU", Plugin: "CPU", Category: "操作系统", Format: "TOML",
		Content: "collect_per_cpu = false", ScopeType: CategrafTemplateScopeShared,
	}
	require.NoError(t, shared.Verify())
	require.Equal(t, "cpu", shared.Plugin)
	require.Equal(t, "toml", shared.Format)
	require.Empty(t, shared.TargetIdent)

	host := CategrafConfigTemplate{
		Name: "Host MySQL", Plugin: "mysql", Category: "数据库", Format: "toml",
		Content: "[[instances]]\naddress = '127.0.0.1:3306'", ScopeType: CategrafTemplateScopeHost,
		TargetIdent: "db-node-01",
	}
	require.NoError(t, host.Verify())
	require.Equal(t, "db-node-01", host.TargetIdent)
}

func TestCategrafConfigTemplateVerifyRejectsMissingHostBinding(t *testing.T) {
	template := CategrafConfigTemplate{
		Name: "Host Redis", Plugin: "redis", Format: "toml",
		Content: "[[instances]]", ScopeType: CategrafTemplateScopeHost,
	}
	require.Error(t, template.Verify())
}
