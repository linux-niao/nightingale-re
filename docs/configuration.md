# Nightingale 服务端配置说明

配置文件：`etc/config.toml`。

## Center：`[Ibex]`

```toml
[Ibex]
Enable = true
UseGRPC = false
RPCListen = "0.0.0.0:20090"
# GRPCListen = "0.0.0.0:20090"
# GRPCBridgeListen = "127.0.0.1:20091"
# GRPCUseTLS = true
# GRPCCert = "/etc/n9e/grpc-server.crt"
# GRPCKey = "/etc/n9e/grpc-server.key"
# AgentRegistryInternalToken = "replace-with-a-long-random-secret"
```

| 配置项 | 作用 | 注意事项 |
|---|---|---|
| `Enable` | 启用 IBEX 任务/控制服务 | 既有配置；必须为 `true` 才能启用此通信服务。 |
| `UseGRPC` | 选择 gRPC 双向流模式 | 默认 `false`；两端需协调切换。 |
| `RPCListen` | 原 IBEX RPC 监听地址；gRPC 模式下作为默认 gRPC 监听地址 | 既有配置，保持现有端口可达。 |
| `GRPCListen` | 可选覆盖 gRPC 监听地址 | 为空时复用 `RPCListen`。 |
| `GRPCBridgeListen` | 原 IBEX RPC Bridge 监听地址 | 仅绑定 loopback；不要开放防火墙。 |
| `GRPCUseTLS` | gRPC 服务端启用 TLS | 生产环境建议开启。 |
| `GRPCCert` | 服务端证书文件 | 与私钥配套。 |
| `GRPCKey` | 服务端私钥文件 | 限制文件权限。 |
| `AgentRegistryInternalToken` | Center 内部 Agent API 服务间认证密钥 | 与非 Center 节点 `[CenterApi].InternalToken` 一致；不是 Agent Token。 |

## Edge / PushGW / Alert：`[CenterApi]`

```toml
[CenterApi]
Addrs = ["https://n9e-center.internal:17000"]
InternalToken = "与 Center 的 Ibex.AgentRegistryInternalToken 一致"
Timeout = 5000
```

`Addrs` 和 `Timeout` 是原有服务端连接配置；`InternalToken` 用于内部服务认证。不要把客户端 Enrollment Token 或 Agent Credential 填入此处。

## PushGW 认证兼容配置

部署配置中还可能使用：

```toml
[Pushgw]
RequireAgentCredential = true
AllowLegacyAgentBasicAuth = false
```

这两个字段用于 Agent Credential 强制认证及旧 BasicAuth 兼容策略。请以当前部署版本的配置结构为准。
