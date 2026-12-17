# Custom Changelog

本文件只记录本项目相对 Nightingale 上游的定制变更。上游原版变更记录请查看 [CHANGELOG-UPSTREAM.md](CHANGELOG-UPSTREAM.md)。

## gRPC 双向流与远程配置主动下发

### 新增能力

- 增加 N9E gRPC/HTTP2 双向控制流服务。
- 保留原 IBEX TCP + MessagePack + `net/rpc` 实现，并通过 `UseGRPC` 开关选择通信模式。
- gRPC `Connect` 双向流承载 Agent Hello、Heartbeat、任务状态、配置快照和配置 ACK。
- `GetTaskMeta` 通过 unary gRPC 方法提供，并桥接原 IBEX 任务处理逻辑。
- 新增服务端主动配置推送：配置变更事件触发在线 Agent 快照推送。
- 增加周期性 reconciliation，覆盖配置 CRUD 以外的目标范围变化。
- 支持完整快照、空快照、禁用状态/撤销状态同步及重连全量同步。
- 支持配置版本和 SHA-256 Checksum。
- 保留原有 Remote Write HTTP 路由和 URL。

### 新增/扩展服务端配置项

配置文件：`etc/config.toml`

| 配置节 | 配置项 | 默认/示例 | 说明 |
|---|---|---|---|
| `[Ibex]` | `UseGRPC` | `false` | 启用 gRPC 双向流；默认仍使用旧 IBEX。 |
| `[Ibex]` | `GRPCListen` | 空 | 可选的 gRPC 监听地址；为空时复用 `RPCListen`。 |
| `[Ibex]` | `GRPCBridgeListen` | `127.0.0.1:20091`（设计默认值） | 原 IBEX RPC Bridge 的本机监听地址；必须为 loopback。 |
| `[Ibex]` | `GRPCUseTLS` | 示例 `true` | 是否启用 gRPC TLS。 |
| `[Ibex]` | `GRPCCert` | 空 | gRPC 服务端证书路径。 |
| `[Ibex]` | `GRPCKey` | 空 | gRPC 服务端私钥路径。 |
| `[Ibex]` | `AgentRegistryInternalToken` | 空 | Edge/PushGW/Alert 等非 Center 组件调用 Center 内部 Agent API 时使用的共享服务密钥；不是 Agent Credential。 |
| `[CenterApi]` | `InternalToken` | 空 | 非 Center 组件访问 Center 内部 Agent API 时使用；须与 Center 的 `Ibex.AgentRegistryInternalToken` 一致。 |

以下是既有配置或复用配置，不应误标为本次新增：`[Ibex].Enable`、`[Ibex].RPCListen`、`[CenterApi].Addrs`、`[CenterApi].Timeout`。

### 兼容性及安全说明

- `UseGRPC=false` 时沿用原 IBEX 通信路径。
- `UseGRPC=true` 时，Agent 连接 gRPC 监听地址；旧 IBEX 服务转为本机 Bridge。
- `GRPCBridgeListen` 不应暴露到公网或业务网络。
- 生产环境建议启用 TLS，并正确配置证书 SAN、客户端 CA 信任链。
- `AgentRegistryInternalToken` 是服务间密钥，不得与客户端 Agent Credential 混用。

## Agent Registry 与 Credential

- 增加 Agent、Enrollment Ticket、Credential 等注册管理数据模型及 API。
- 增加 Pending、Active、Offline/Suspect、Retired 等生命周期状态。
- 支持注册审批、批次注册、凭据撤销和 Agent 退役。
- 服务端保存 Credential Digest，不保存 Credential 明文。
- 增加 Machine Fingerprint、Identity Source 持久化及指纹索引。
- 支持符合条件的重装恢复；指纹冲突时拒绝自动复用身份。
- 增加 Credential 状态和非敏感元数据查询；不向 FE 暴露 Digest 或明文。

## Remote Config 与模板管理

- 增加 Categraf Remote Config 管理接口。
- 支持配置查询、创建、修改、启用、禁用和删除。
- 支持按 Agent/业务组计算配置目标范围。
- 增加内置 Categraf 模板及模板管理能力。
- 扩展内置模板集合并通过 Go Embed 打包。

## 版本记录说明

本仓库历史开发记录曾使用 R8～R15 作为内部迭代编号。该编号不是 Nightingale 官方版本号；合并到 Git 历史时，应以实际提交和 Tag 为准。以上按功能归类，不将未核实的内部迭代号伪装成官方 Release。
