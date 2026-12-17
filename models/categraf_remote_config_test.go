package models

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCategrafRemoteConfigVerify_NormalizesAndValidates(t *testing.T) {
	form := CategrafRemoteConfig{
		Name:         "  MySQL production  ",
		Plugin:       " MySQL ",
		Format:       "TOML",
		Content:      "[[instances]]\naddress = \"127.0.0.1:3306\"\n",
		ScopeType:    CategrafConfigScopeHost,
		TargetIdents: []string{" node-a ", "node-a", "", "node-b"},
	}
	require.NoError(t, form.Verify())
	require.Equal(t, "MySQL production", form.Name)
	require.Equal(t, "mysql", form.Plugin)
	require.Equal(t, "toml", form.Format)
	require.Equal(t, []string{"node-a", "node-b"}, form.TargetIdents)
	require.NotNil(t, form.GroupIds)
}

func TestCategrafRemoteConfigVerify_RejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		form CategrafRemoteConfig
	}{
		{
			name: "invalid plugin name",
			form: CategrafRemoteConfig{Name: "x", Plugin: "../mysql", Format: "toml", Content: "x = 1", ScopeType: "all"},
		},
		{
			name: "invalid toml",
			form: CategrafRemoteConfig{Name: "x", Plugin: "mysql", Format: "toml", Content: "[broken", ScopeType: "all"},
		},
		{
			name: "host selector required",
			form: CategrafRemoteConfig{Name: "x", Plugin: "mysql", Format: "toml", Content: "x = 1", ScopeType: "host"},
		},
		{
			name: "group selector required",
			form: CategrafRemoteConfig{Name: "x", Plugin: "mysql", Format: "toml", Content: "x = 1", ScopeType: "group"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Error(t, tc.form.Verify())
		})
	}
}
