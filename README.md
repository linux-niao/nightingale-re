# Nightingale（N9E）增强版

基于 [Nightingale](https://github.com/n9e/nightingale) 9.4.0 进行二次开发(大部分用GPT)，扩展 Categraf Agent 注册管理、机器身份识别、Credential 管理、gRPC 双向流和远程采集配置主动下发能力。

> 本仓库是独立维护的定制分支。上游功能与本项目新增功能分别记录，详见 [上游变更记录](CHANGELOG-UPSTREAM.md) 和 [自定义变更记录](CHANGELOG.md)。

## 核心能力

### Agent Registry 与身份管理

- Enrollment Ticket 批次注册与注册审批。
- Agent 独立 Credential、状态管理和退役/撤销。
- Machine Fingerprint 与 Identity Source 管理。
- Agent 重装后的身份恢复与指纹冲突检测。
- Credential 元数据展示；不向前端返回 Credential 明文或 Digest。

### gRPC 双向流

- 在保留原 IBEX TCP + MessagePack + `net/rpc` 路径的基础上，增加可选 gRPC/HTTP2 双向控制流。
- N9E 与 Categraf 两端通过开关协调切换；默认保持旧 IBEX 模式。
- 双向流承载 Agent Hello/Heartbeat、任务状态、配置推送和配置 ACK。
- 原有 `Server.Report`、`Server.GetTaskMeta` 业务通过本机 Loopback Bridge 兼容。

### 远程配置主动下发

- 管理员创建、修改、禁用或删除配置后，服务端发布配置变更事件。
- 在线 Agent 通过 gRPC Stream 接收服务端主动推送的配置快照。
- 支持配置版本、SHA-256 Checksum、ACK、断线重连全量同步。
- 支持禁用/删除状态同步，避免客户端重启后重新加载已撤销配置。
- 保留客户端上次成功落盘的配置，以应对服务端短时不可用。

![配置下发](./docs/imgs/conf-categraf.png)

### 模板管理

- 内置 Categraf 采集模板扩展。
- 支持自定义模板、主机绑定模板和多模板管理。

![采集模板](./docs/imgs/conf-template.png)

## 架构概览

```text
Nightingale Center
  ├── Agent Registry / Credential
  ├── Remote Config Management
  ├── Template Management
  └── gRPC Bidirectional Stream
             ⇅
        Categraf Agents
             │
             └── HTTP Prometheus Remote Write
                    → N9E PushGW / TSDB
```

控制面 gRPC 用于 Agent 管理、任务控制和配置主动下发；指标数据仍通过原有 HTTP Remote Write 链路上报。

## 版本基线

| 组件 | 基线版本 |
|---|---|
| Nightingale | 9.4.0 |
| Categraf | 0.5.26 |
| FE | 9.4.0 |

## 配置入口

- 服务端配置：`etc/config.toml`，重点查看 `[Ibex]`、`[CenterApi]`。
- gRPC 配置说明：[docs/configuration.md](docs/configuration.md)
- 双向流及配置下发：[docs/grpc-and-config-push.md](docs/grpc-and-config-push.md)
- Agent Registry：[docs/agent-registry.md](docs/agent-registry.md)

## 兼容性

- `[Ibex].UseGRPC` 默认 `false`，默认保留原 IBEX 通信方式。
- gRPC 模式需与 Categraf 客户端同步启用。
- 原有 Prometheus Remote Write URL 保持不变；gRPC 不替代指标写入链路。
- `GRPCBridgeListen` 仅用于本机旧 IBEX RPC Bridge，应绑定 loopback，不应对外开放。

## Changelog

- [上游原版变更记录](CHANGELOG-UPSTREAM.md)
- [本项目自定义变更记录](CHANGELOG.md)

## Upstream

https://github.com/n9e/nightingale
