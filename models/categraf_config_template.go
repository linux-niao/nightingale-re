package models

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
)

//go:embed categraf_templates/*.toml
var categrafTemplateFiles embed.FS

const (
	CategrafTemplateScopeShared = "shared"
	CategrafTemplateScopeHost   = "host"
)

// CategrafConfigTemplate is a reusable Categraf input configuration template.
// Built-ins use negative IDs and are embedded in the Center binary; custom
// templates use positive database IDs. Host-scoped templates are bound to one
// registered Agent ident and can never be broadcast to other hosts.
type CategrafConfigTemplate struct {
	ID          int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Name        string `json:"name" gorm:"type:varchar(191);not null;index:idx_categraf_template_name"`
	Plugin      string `json:"plugin" gorm:"type:varchar(64);not null;index:idx_categraf_template_plugin"`
	Category    string `json:"category" gorm:"type:varchar(64);not null;default:'general';index:idx_categraf_template_category"`
	Description string `json:"description" gorm:"type:varchar(512);not null;default:''"`
	Format      string `json:"format" gorm:"type:varchar(16);not null;default:toml"`
	Content     string `json:"content" gorm:"type:text;not null"`
	ScopeType   string `json:"scope_type" gorm:"type:varchar(16);not null;default:shared;index:idx_categraf_template_scope"`
	TargetIdent string `json:"target_ident" gorm:"type:varchar(191);not null;default:'';index:idx_categraf_template_target"`
	BuiltIn     bool   `json:"built_in" gorm:"-"`
	CreateAt    int64  `json:"create_at" gorm:"not null;default:0"`
	CreateBy    string `json:"create_by" gorm:"type:varchar(191);not null;default:''"`
	UpdateAt    int64  `json:"update_at" gorm:"not null;default:0;index:idx_categraf_template_update_at"`
	UpdateBy    string `json:"update_by" gorm:"type:varchar(191);not null;default:''"`
}

func (CategrafConfigTemplate) TableName() string { return "categraf_config_template" }

var categrafTemplateDefinitions = []struct {
	id          int64
	name        string
	plugin      string
	category    string
	description string
}{
	{-1, "Linux 系统基础", "system", "操作系统", "系统负载、运行时间、用户数等基础指标。"},
	{-2, "CPU 使用率", "cpu", "操作系统", "CPU 使用率、各核心利用率。"},
	{-3, "内存使用率", "mem", "操作系统", "物理内存、Swap 和平台相关内存指标。"},
	{-4, "磁盘空间", "disk", "操作系统", "文件系统容量、使用率和挂载点。"},
	{-5, "磁盘 IO", "diskio", "操作系统", "磁盘读写吞吐、IOPS 和延迟。"},
	{-6, "网络接口", "net", "网络", "网络接口流量、包数和错误数。"},
	{-7, "网络连接统计", "netstat", "网络", "TCP/UDP 连接与协议栈统计；高连接数主机建议保持连接明细关闭。"},
	{-8, "进程统计", "processes", "操作系统", "进程数量及状态统计。"},
	{-9, "内核指标", "kernel", "操作系统", "内核相关统计指标。"},
	{-10, "MySQL 监控", "mysql", "数据库", "MySQL 实例状态、连接、复制和 InnoDB 指标；需要填写连接地址和账号。"},
	{-11, "Redis 监控", "redis", "数据库", "Redis INFO、内存、连接和可选 slowlog；需要填写连接地址和凭据。"},
	{-12, "Nginx 监控", "nginx", "Web 服务", "Nginx stub_status；需要配置状态页 URL。"},
	{-13, "Apache 监控", "apache", "Web 服务", "Apache server-status；需要启用 mod_status 并配置抓取地址。"},
	{-14, "PostgreSQL 监控", "postgresql", "数据库", "PostgreSQL 数据库指标；需要配置连接串和监控权限。"},
	{-15, "MongoDB 监控", "mongodb", "数据库", "MongoDB 实例状态；需要配置连接地址及认证信息。"},
	{-16, "Elasticsearch 监控", "elasticsearch", "中间件", "Elasticsearch 集群和节点状态；需要配置 HTTP(S) 地址及认证。"},
	{-17, "Kafka 监控", "kafka", "中间件", "Kafka Broker 指标；需要配置 bootstrap servers。"},
	{-18, "RabbitMQ 监控", "rabbitmq", "中间件", "RabbitMQ 节点与队列指标；需要配置管理 API 地址及凭据。"},
	{-19, "Docker 监控", "docker", "容器", "Docker Engine 和容器统计；需要配置 Docker Socket 或 TCP Endpoint。"},
	{-20, "Kubernetes 监控", "kubernetes", "容器", "Kubelet、Pod、容器和节点指标；需要配置 Kubelet 地址与认证。"},
	{-21, "Ping 可用性", "ping", "网络", "ICMP 可达性和延迟；需要填写探测目标。"},
	{-22, "TCP/UDP 端口探测", "net_response", "网络", "TCP/UDP 服务端口可用性；需要填写目标地址与协议。"},
	{-23, "HTTP/HTTPS 探测", "http_response", "网络", "HTTP 状态码、响应时间和 TLS 相关探测。"},
}

func BuiltinCategrafConfigTemplates() ([]CategrafConfigTemplate, error) {
	result := make([]CategrafConfigTemplate, 0, len(categrafTemplateDefinitions))
	for _, def := range categrafTemplateDefinitions {
		content, err := fs.ReadFile(categrafTemplateFiles, "categraf_templates/"+def.plugin+".toml")
		if err != nil {
			return nil, fmt.Errorf("read builtin Categraf template %s: %w", def.plugin, err)
		}
		result = append(result, CategrafConfigTemplate{
			ID: def.id, Name: def.name, Plugin: def.plugin, Category: def.category,
			Description: def.description, Format: "toml", Content: string(content),
			ScopeType: CategrafTemplateScopeShared, BuiltIn: true,
		})
	}
	return result, nil
}

var categrafTemplateNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func (f *CategrafConfigTemplate) Verify() error {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" || len(f.Name) > 191 {
		return errors.New("template name is required and must be at most 191 bytes")
	}
	f.Plugin = strings.ToLower(strings.TrimSpace(f.Plugin))
	if !categrafTemplateNamePattern.MatchString(f.Plugin) {
		return errors.New("plugin must match ^[a-z][a-z0-9_]{0,63}$")
	}
	f.Category = strings.TrimSpace(f.Category)
	if f.Category == "" {
		f.Category = "自定义"
	}
	if len(f.Category) > 64 {
		return errors.New("category must be at most 64 bytes")
	}
	f.Description = strings.TrimSpace(f.Description)
	if len(f.Description) > 512 {
		return errors.New("description must be at most 512 bytes")
	}
	f.Format = strings.ToLower(strings.TrimSpace(f.Format))
	if f.Format == "" {
		f.Format = "toml"
	}
	if f.Format == "yml" {
		f.Format = "yaml"
	}
	if f.Format != "toml" && f.Format != "yaml" && f.Format != "json" {
		return fmt.Errorf("unsupported template format %q", f.Format)
	}
	f.Content = strings.TrimSpace(f.Content)
	if f.Content == "" || len(f.Content) > CategrafConfigMaxContentBytes {
		return fmt.Errorf("template content is required and must be at most %d bytes", CategrafConfigMaxContentBytes)
	}
	if err := validateCategrafConfigContent(f.Format, f.Content); err != nil {
		return fmt.Errorf("invalid template content: %w", err)
	}
	f.ScopeType = strings.ToLower(strings.TrimSpace(f.ScopeType))
	if f.ScopeType == "" {
		f.ScopeType = CategrafTemplateScopeShared
	}
	switch f.ScopeType {
	case CategrafTemplateScopeShared:
		f.TargetIdent = ""
	case CategrafTemplateScopeHost:
		f.TargetIdent = strings.TrimSpace(f.TargetIdent)
		if f.TargetIdent == "" || len(f.TargetIdent) > 191 {
			return errors.New("target_ident is required for a host-scoped template")
		}
	default:
		return errors.New("scope_type must be shared or host")
	}
	return nil
}

func CategrafConfigTemplateGets(c *ctx.Context, keyword string) ([]CategrafConfigTemplate, error) {
	builtins, err := BuiltinCategrafConfigTemplates()
	if err != nil {
		return nil, err
	}
	keyword = strings.TrimSpace(keyword)
	if keyword != "" {
		filtered := builtins[:0]
		for _, item := range builtins {
			if strings.Contains(strings.ToLower(item.Name+" "+item.Plugin+" "+item.Category+" "+item.Description), strings.ToLower(keyword)) {
				filtered = append(filtered, item)
			}
		}
		builtins = filtered
	}
	var custom []CategrafConfigTemplate
	query := DB(c).Model(&CategrafConfigTemplate{})
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR plugin LIKE ? OR category LIKE ? OR target_ident LIKE ?", like, like, like, like)
	}
	if err := query.Order("category ASC, plugin ASC, id DESC").Find(&custom).Error; err != nil {
		return nil, err
	}
	for i := range custom {
		custom[i].BuiltIn = false
	}
	return append(builtins, custom...), nil
}

func CategrafConfigTemplateAdd(c *ctx.Context, f *CategrafConfigTemplate) error {
	if err := f.Verify(); err != nil {
		return err
	}
	now := time.Now().Unix()
	f.CreateAt, f.UpdateAt = now, now
	f.BuiltIn = false
	return Insert(c, f)
}

func CategrafConfigTemplateGet(c *ctx.Context, id int64) (*CategrafConfigTemplate, error) {
	if id < 0 {
		builtins, err := BuiltinCategrafConfigTemplates()
		if err != nil {
			return nil, err
		}
		for i := range builtins {
			if builtins[i].ID == id {
				return &builtins[i], nil
			}
		}
		return nil, fmt.Errorf("builtin template %d not found", id)
	}
	var row CategrafConfigTemplate
	if err := DB(c).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func CategrafConfigTemplateUpdate(c *ctx.Context, f *CategrafConfigTemplate) error {
	if f.ID <= 0 {
		return errors.New("built-in templates are read-only; copy it before editing")
	}
	if err := f.Verify(); err != nil {
		return err
	}
	f.UpdateAt = time.Now().Unix()
	return DB(c).Model(&CategrafConfigTemplate{}).Where("id = ?", f.ID).
		Select("name", "plugin", "category", "description", "format", "content", "scope_type", "target_ident", "update_at", "update_by").Updates(f).Error
}

func CategrafConfigTemplateDel(c *ctx.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if id <= 0 {
			return errors.New("built-in templates cannot be deleted")
		}
	}
	return DB(c).Where("id IN ?", ids).Delete(&CategrafConfigTemplate{}).Error
}
