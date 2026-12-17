package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

const (
	CategrafConfigScopeAll   = "all"
	CategrafConfigScopeHost  = "host"
	CategrafConfigScopeGroup = "group"

	CategrafConfigMaxContentBytes = 60 * 1024
)

var categrafPluginNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// CategrafRemoteConfig is one centrally-managed input plugin configuration.
// One row represents one file/config object returned by Categraf's HTTP
// Provider. Multiple rows for the same plugin are intentionally supported:
// Categraf merges the config objects belonging to one input plugin.
type CategrafRemoteConfig struct {
	ID           int64    `json:"id" gorm:"primaryKey;autoIncrement"`
	TemplateID   int64    `json:"template_id" gorm:"not null;default:0;index:idx_categraf_remote_config_template"`
	Name         string   `json:"name" gorm:"type:varchar(191);not null;index:idx_categraf_remote_config_name"`
	Plugin       string   `json:"plugin" gorm:"type:varchar(64);not null;index:idx_categraf_remote_config_plugin"`
	Format       string   `json:"format" gorm:"type:varchar(16);not null;default:toml"`
	Content      string   `json:"content" gorm:"type:text;not null"`
	ScopeType    string   `json:"scope_type" gorm:"type:varchar(16);not null;default:host;index:idx_categraf_remote_config_scope"`
	TargetIdents []string `json:"target_idents" gorm:"type:text;serializer:json"`
	GroupIds     []int64  `json:"group_ids" gorm:"type:text;serializer:json"`
	Disabled     bool     `json:"disabled" gorm:"not null;default:false;index:idx_categraf_remote_config_disabled"`
	CreateAt     int64    `json:"create_at" gorm:"not null;default:0"`
	CreateBy     string   `json:"create_by" gorm:"type:varchar(191);not null;default:''"`
	UpdateAt     int64    `json:"update_at" gorm:"not null;default:0;index:idx_categraf_remote_config_update_at"`
	UpdateBy     string   `json:"update_by" gorm:"type:varchar(191);not null;default:''"`
}

func (CategrafRemoteConfig) TableName() string {
	return "categraf_remote_config"
}

// Verify normalizes user input and checks it before persistence. Input config
// content is parsed according to its declared format so syntax errors are
// rejected in the console instead of being delivered to every matching agent.
func (f *CategrafRemoteConfig) Verify() error {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return errors.New("name is required")
	}
	if len(f.Name) > 191 {
		return errors.New("name must be at most 191 bytes")
	}

	f.Plugin = strings.ToLower(strings.TrimSpace(f.Plugin))
	if !categrafPluginNamePattern.MatchString(f.Plugin) {
		return errors.New("plugin must match ^[a-z][a-z0-9_]{0,63}$")
	}

	f.Format = strings.ToLower(strings.TrimSpace(f.Format))
	if f.Format == "yml" {
		f.Format = "yaml"
	}
	switch f.Format {
	case "toml", "yaml", "json":
	default:
		return fmt.Errorf("unsupported config format %q: only toml, yaml and json are supported", f.Format)
	}

	f.Content = strings.TrimSpace(f.Content)
	if f.Content == "" {
		return errors.New("content is required")
	}
	if len(f.Content) > CategrafConfigMaxContentBytes {
		return fmt.Errorf("content exceeds %d bytes", CategrafConfigMaxContentBytes)
	}
	if err := validateCategrafConfigContent(f.Format, f.Content); err != nil {
		return fmt.Errorf("invalid %s config: %w", f.Format, err)
	}

	f.ScopeType = strings.ToLower(strings.TrimSpace(f.ScopeType))
	if f.ScopeType == "" {
		f.ScopeType = CategrafConfigScopeHost
	}
	f.TargetIdents = normalizeCategrafIdents(f.TargetIdents)
	f.GroupIds = normalizeCategrafGroupIDs(f.GroupIds)

	switch f.ScopeType {
	case CategrafConfigScopeAll:
		f.TargetIdents = []string{}
		f.GroupIds = []int64{}
	case CategrafConfigScopeHost:
		if len(f.TargetIdents) == 0 {
			return errors.New("target_idents is required when scope_type is host")
		}
		f.GroupIds = []int64{}
	case CategrafConfigScopeGroup:
		if len(f.GroupIds) == 0 {
			return errors.New("group_ids is required when scope_type is group")
		}
		f.TargetIdents = []string{}
	default:
		return fmt.Errorf("unsupported scope_type %q: only all, host and group are supported", f.ScopeType)
	}

	if f.TargetIdents == nil {
		f.TargetIdents = []string{}
	}
	if f.GroupIds == nil {
		f.GroupIds = []int64{}
	}
	return nil
}

func validateCategrafConfigContent(format, content string) error {
	switch format {
	case "toml":
		var value map[string]interface{}
		_, err := toml.Decode(content, &value)
		return err
	case "yaml":
		var value interface{}
		return yaml.Unmarshal([]byte(content), &value)
	case "json":
		var value interface{}
		return json.Unmarshal([]byte(content), &value)
	default:
		return fmt.Errorf("unsupported format %q", format)
	}
}

func normalizeCategrafIdents(idents []string) []string {
	seen := make(map[string]struct{}, len(idents))
	result := make([]string, 0, len(idents))
	for _, ident := range idents {
		ident = strings.TrimSpace(ident)
		if ident == "" {
			continue
		}
		if len(ident) > 191 {
			continue
		}
		if _, exists := seen[ident]; exists {
			continue
		}
		seen[ident] = struct{}{}
		result = append(result, ident)
	}
	return result
}

func normalizeCategrafGroupIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

func CategrafRemoteConfigAdd(ctx *ctx.Context, f *CategrafRemoteConfig) error {
	if err := f.Verify(); err != nil {
		return err
	}
	now := time.Now().Unix()
	f.CreateAt = now
	f.UpdateAt = now
	return Insert(ctx, f)
}

func CategrafRemoteConfigUpdate(ctx *ctx.Context, f *CategrafRemoteConfig) error {
	if err := f.Verify(); err != nil {
		return err
	}
	f.UpdateAt = time.Now().Unix()
	return DB(ctx).Model(&CategrafRemoteConfig{}).Where("id = ?", f.ID).
		Select("name", "plugin", "format", "content", "scope_type", "target_idents", "group_ids", "disabled", "update_at", "update_by").
		Updates(f).Error
}

func CategrafRemoteConfigDel(ctx *ctx.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return DB(ctx).Where("id IN ?", ids).Delete(&CategrafRemoteConfig{}).Error
}

func CategrafRemoteConfigGet(ctx *ctx.Context, id int64) (*CategrafRemoteConfig, error) {
	var f CategrafRemoteConfig
	err := DB(ctx).Where("id = ?", id).First(&f).Error
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func CategrafRemoteConfigGets(ctx *ctx.Context, keyword, plugin string) ([]CategrafRemoteConfig, error) {
	query := DB(ctx).Model(&CategrafRemoteConfig{})
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR plugin LIKE ?", like, like)
	}
	if plugin = strings.TrimSpace(plugin); plugin != "" {
		query = query.Where("plugin = ?", strings.ToLower(plugin))
	}
	var result []CategrafRemoteConfig
	err := query.Order("update_at DESC, id DESC").Find(&result).Error
	return result, err
}

// CategrafRemoteConfigGetsForHost returns enabled config records matched by
// exact Categraf ident or by one of the target's business groups. It is kept
// deliberately simple and database-portable; the remote-config table is
// expected to be small compared with the target/metric tables.
func CategrafRemoteConfigGetsForHost(ctx *ctx.Context, ident string, groupIDs []int64) ([]CategrafRemoteConfig, error) {
	return categrafRemoteConfigGetsForHost(ctx, ident, groupIDs, false)
}

// CategrafRemoteConfigGetsForHostWithDisabled is used by the gRPC control
// plane. It includes disabled rows so a newly connected agent can learn that
// a plugin is intentionally disabled, even when it has never received that
// plugin's enabled configuration before.
func CategrafRemoteConfigGetsForHostWithDisabled(ctx *ctx.Context, ident string, groupIDs []int64) ([]CategrafRemoteConfig, error) {
	return categrafRemoteConfigGetsForHost(ctx, ident, groupIDs, true)
}

func categrafRemoteConfigGetsForHost(ctx *ctx.Context, ident string, groupIDs []int64, includeDisabled bool) ([]CategrafRemoteConfig, error) {
	query := DB(ctx).Order("plugin ASC, id ASC")
	if !includeDisabled {
		query = query.Where("disabled = ?", false)
	}
	var all []CategrafRemoteConfig
	if err := query.Find(&all).Error; err != nil {
		return nil, err
	}

	groupSet := make(map[int64]struct{}, len(groupIDs))
	for _, id := range groupIDs {
		groupSet[id] = struct{}{}
	}

	matched := make([]CategrafRemoteConfig, 0, len(all))
	for _, item := range all {
		switch item.ScopeType {
		case CategrafConfigScopeAll:
			matched = append(matched, item)
		case CategrafConfigScopeHost:
			for _, targetIdent := range item.TargetIdents {
				if targetIdent == ident {
					matched = append(matched, item)
					break
				}
			}
		case CategrafConfigScopeGroup:
			found := false
			for _, groupID := range item.GroupIds {
				if _, exists := groupSet[groupID]; exists {
					found = true
					break
				}
			}
			if found {
				matched = append(matched, item)
			}
		}
	}
	return matched, nil
}

// CategrafRemoteConfigAddBatch validates and inserts a set of template-derived
// configs atomically. A multi-template selection must never leave only a
// partially-created plugin set when one config is invalid or a DB write fails.
func CategrafRemoteConfigAddBatch(c *ctx.Context, items []CategrafRemoteConfig) error {
	if len(items) == 0 {
		return errors.New("configs is required")
	}
	if len(items) > 50 {
		return errors.New("at most 50 configs can be created in one batch")
	}
	for i := range items {
		if err := items[i].Verify(); err != nil {
			return fmt.Errorf("config %d (%s): %w", i+1, items[i].Plugin, err)
		}
		if items[i].TemplateID != 0 {
			template, err := CategrafConfigTemplateGet(c, items[i].TemplateID)
			if err != nil {
				return fmt.Errorf("config %d references missing template %d: %w", i+1, items[i].TemplateID, err)
			}
			if items[i].Plugin != template.Plugin || items[i].Format != template.Format {
				return fmt.Errorf("config %d plugin/format must match template %q (%s/%s)", i+1, template.Name, template.Plugin, template.Format)
			}
			if template.ScopeType == CategrafTemplateScopeHost &&
				(items[i].ScopeType != CategrafConfigScopeHost || len(items[i].TargetIdents) != 1 || items[i].TargetIdents[0] != template.TargetIdent) {
				return fmt.Errorf("config %d must target the host bound to template %q (%s)", i+1, template.Name, template.TargetIdent)
			}
		}
	}
	now := time.Now().Unix()
	return DB(c).Transaction(func(tx *gorm.DB) error {
		for i := range items {
			items[i].CreateAt = now
			items[i].UpdateAt = now
			if err := tx.Create(&items[i]).Error; err != nil {
				return fmt.Errorf("insert config %d (%s): %w", i+1, items[i].Plugin, err)
			}
		}
		return nil
	})
}
