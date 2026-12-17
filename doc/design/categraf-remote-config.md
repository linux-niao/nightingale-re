# Categraf v0.5.26 远程配置管理

## 1. 工作方式

这是 Categraf HTTP Provider 的主动拉取模型，不是 Nightingale 通过 TCP/SSH 向客户端反向推送。Nightingale 管理员在控制台保存配置，Categraf 按 `reload_interval` 周期 GET `/v1/n9e/categraf/configs`，服务端按 `agent_hostname` 匹配配置并返回版本及配置集。版本变化时 Categraf 对输入插件做增量更新；配置删除、停用或调整作用范围也会体现在下一次拉取中。

接口实现对齐 Categraf v0.5.26 `inputs/http_provider.go`：

- 请求参数：`agent_hostname`、`version`、`timestamp`，以及可能存在的全局 labels。
- 响应：`{"version":"...", "configs":{"mysql":{"<checksum>":{"config":"...", "format":"toml"}}}}`。
- `configs` 的第一层是插件名，第二层 key 是该配置的 checksum，value 是 `config` 和 `format`。
- `version` 是当前主机有效配置集合的 SHA-256 摘要；未变化时响应 `configs: null`。

## 2. Categraf 客户端配置

编辑 Categraf v0.5.26 的 `conf/config.toml`。保留原有 `[global]` 的其他设置，修改 provider 并追加 `[http_provider]`：

```toml
[global]
# 如需继续读取本地 input.* 配置并叠加远端配置，使用 ["local", "http"]。
# 如完全由中心管理 input 配置，使用 ["http"]。
providers = ["local", "http"]

[http_provider]
remote_url = "https://NIGHTINGALE_HOST/v1/n9e/categraf/configs"
timeout = 5
reload_interval = 120
# 每台主机使用自己在 Nightingale 控制台生成的 Token：
headers = ["X-N9E-Agent-Token", "REPLACE_WITH_THIS_HOST_TOKEN"]
```

将 URL 改为客户端实际可访问的 Nightingale HTTPS 地址（如无 TLS 反向代理，也可填写内网 HTTP 地址，但生产环境建议使用 HTTPS）。每台主机必须使用该主机 ident 对应的独立 Token：在“基础设施 → 设备列表 → Categraf 配置下发 → 生成主机 Token”中输入设备 ident，生成后把返回值写入该主机的 `headers`。Token 只在生成响应中明文返回，服务端只保存其 SHA-256 摘要。再次生成会立即撤销该主机旧 Token。

如果 Nightingale 的 `[HTTP.APIForAgent.BasicAuth]` 也配置了用户名密码，Categraf HTTP Provider 还需要在 `[http_provider]` 设置 `auth_username`、`auth_password`；Categraf 原有 `[heartbeat]` 同样要配置该 Agent API BasicAuth 凭据，否则心跳认证会失败。每台机器的 `X-N9E-Agent-Token` 不同，不能把一台机器的 Token 复制给其他机器。建议先在测试主机验证，再逐步扩大范围。

如果 `providers = ["local", "http"]`，本地配置和远程配置都会运行。应避免同一个插件/同一目标重复采集。若希望所有 input 完全由中心配置管理，则改成 `providers = ["http"]`。不要删除主配置中的 `[writers]` 和 `[heartbeat]`，远程配置接口不替代指标写入或主机心跳。

## 3. Nightingale 服务端配置

`etc/config.toml`：

```toml
[HTTP.APIForAgent]
Enable = true

# 可选，但生产环境建议开启。使用时，Categraf 的 heartbeat 和 HTTP Provider 都要配置同一组凭据。
[HTTP.APIForAgent.BasicAuth]
categraf = "CHANGE_ME_TO_A_LONG_RANDOM_PASSWORD"
```

注意：旧版 Heartbeat `/v1/n9e/heartbeat` 仍受 `[HTTP.APIForAgent]` 与 BasicAuth 配置控制；客户端配置快照 `/v1/n9e/categraf/configs` 通过每台主机独立 Token 校验，不继承该 BasicAuth 中间件。不要把真实密码提交到代码仓库。

## 4. 控制台配置规则

- `plugin`：Categraf input 插件名，例如 `mysql`、`redis`、`cpu`；服务端统一转成小写。
- `format`：`toml`、`yaml`、`json`，保存前进行语法校验。
- `content`：插件配置正文，最多 60 KiB。
- `scope_type=all`：下发给所有已注册主机。
- `scope_type=host`：只下发给 `target_idents` 列表中的主机 ident。
- `scope_type=group`：下发给至少属于一个 `group_ids` 指定业务组的主机。
- `disabled=true`：不下发。重新启用后，下一次轮询会再次下发。

每条数据库记录对应插件的一份配置内容。相同插件可以存在多条配置；Categraf HTTP Provider 协议允许一个插件名下面有多个 checksum/config 对象。

## 5. API

管理接口（Nightingale 用户登录态，且要求管理员角色）：

| 方法 | 路径 | 作用 |
|---|---|---|
| GET | `/api/n9e/categraf/configs` | 配置列表，可传 `query`、`plugin` |
| POST | `/api/n9e/categraf/configs` | 新建配置 |
| PUT | `/api/n9e/categraf/configs` | 更新配置，JSON 必须含 `id` |
| DELETE | `/api/n9e/categraf/configs` | 删除配置，JSON 为 `{"ids":[1,2]}` |
| POST | `/api/n9e/categraf/agent-token` | 给已注册主机生成/轮换独立 Token，JSON 为 `{"ident":"node-a"}` |

客户端接口（独立注册，不继承旧版 `[HTTP.APIForAgent]` BasicAuth 中间件）：

```http
GET /v1/n9e/categraf/configs?agent_hostname=node-a&version=<last-version>&timestamp=<unix-time>
```

客户端必须在 `X-N9E-Agent-Token` Header 中提供与 `agent_hostname` 完全匹配的主机 Token，并且该 ident 必须能在 Nightingale `targets` 表中查到。即使启用了共享 Agent API BasicAuth，也不能代替主机 Token。未知主机或缺少/错误 Token 不会拿到配置。主机需要先完成 Categraf heartbeat 注册，然后管理员为该 ident 生成 Token，客户端才能拉到远程配置。

## 6. 数据库迁移

新增表 `categraf_remote_config`，由 `models/migrate.MigrateTables()` 的 AutoMigrate 自动创建。字段包括配置名、插件、格式、正文、作用范围、主机列表、业务组列表、启停状态和审计字段。

## 7. 代码文件

后端新增：

- `models/categraf_remote_config.go`：数据模型、内容校验、查询匹配、CRUD。
- `center/router/router_categraf_remote_config.go`：管理 CRUD、版本计算、Categraf HTTP Provider 响应。
- `models/categraf_remote_config_test.go`：模型输入校验测试。
- `center/router/router_categraf_remote_config_test.go`：HTTP Provider 协议、版本变化、主机 Token 校验及 Token 轮换测试。

后端修改：

- `models/migrate/migrate.go`：添加 AutoMigrate 模型。
- `center/router/router.go`：新增管理端和 Categraf 拉取路由。

前端改动单独放在配套 `frontend-patch/` 目录。

## 8. 上线检查

1. 备份 Nightingale 数据库和 `etc/config.toml`。
2. 合并后端改动并重新编译、部署 Nightingale；启动时自动创建新表。
3. 旧版 `/v1/n9e/heartbeat` 需要 `[HTTP.APIForAgent] Enable=true`；配置快照 `/v1/n9e/categraf/configs` 独立注册并使用主机 Token，不依赖该开关或共享 BasicAuth。若继续使用旧版 Heartbeat BasicAuth，仍需在 Categraf heartbeat 中配置对应凭据。
4. 将 `frontend-patch/src` 复制到 `n9e/fe` 同路径，应用 `targets-List.patch`，构建并发布前端。
5. 在设备列表创建一条只针对测试主机的 `cpu` 或 `mysql` 配置；先确认 TOML/YAML/JSON 与插件自身字段正确。
6. 在测试主机查看 Categraf 日志，确认 HTTP Provider 拉取成功并热加载；然后在控制台停用或删除该配置，验证下一轮拉取后插件配置被移除。若修改了 Token Header，需要重启 Categraf 或按部署方式 reload 主配置。
7. 再将配置范围扩大到业务组或所有主机。

注意：客户端轮询周期默认为示例中的 120 秒，保存后不是立即生效。需要缩短生效时间时可适当调低 `reload_interval`，同时考虑中心 API 请求量。
