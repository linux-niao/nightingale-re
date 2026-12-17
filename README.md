# Nightingale - Enhanced Edition

基于 [Nightingale](https://github.com/n9e/nightingale) 进行二次开发，扩展 Categraf Agent 生命周期管理、身份认证、gRPC 双向流通信以及远程配置主动下发能力。

## 主要特性

### Agent Registry

- Agent 注册与生命周期管理。
- Enrollment Ticket 批量注册。
- Agent Credential 身份认证。
- Agent 状态管理及审批。
- Machine Fingerprint 机器身份识别。
- Agent 重装后的身份恢复机制。
- Credential 元数据查询和管理。

### gRPC Bidirectional Streaming

- 新增 N9E 与 Categraf Agent 之间的 gRPC 双向流通信。
- 支持 Agent 长连接。
- 支持服务端主动向 Agent 推送任务和配置。
- 支持配置 ACK 确认。
- 支持断线重连和配置状态同步。
- 保留原有 IBEX 通信逻辑，通过兼容机制逐步引入 gRPC。

### Remote Configuration Push

- 远程采集配置管理。
- 服务端主动推送配置。
- 配置版本及 Checksum 校验。
- 配置推送状态管理。
- Agent 配置 ACK。
- 配置失败后的重新同步。

### Categraf Template Management

- 内置采集模板。
- 自定义模板管理。
- 主机绑定模板。
- 多模板配置管理。

## Architecture

```text
                  Nightingale Center
                         |
             +-----------+-----------+
             |                       |
        Agent Registry          Remote Config
             |                       |
             +-----------+-----------+
                         |
                  gRPC Bidirectional
                         |
                  Categraf Agents
                         |
               Configuration Delivery
                         |
                 Local Config Files

Categraf Agents
       |
       +------ HTTP Remote Write
                    |
               Nightingale
```

## Compatibility

- 基于 Nightingale 9.4.0 开发。
- 保留原有 IBEX 通信模式。
- gRPC 模式通过独立开关启用。
- 保留原有 Prometheus Remote Write HTTP 路由。
- 不要求修改现有 Categraf Remote Write URL。

## Documentation

- [gRPC 双向流架构](docs/grpc-bidirectional-stream.md)
- [Agent Registry](docs/agent-registry.md)
- [远程配置主动下发](docs/remote-config-push.md)
- [Credential 管理](docs/credential-management.md)
- [服务端配置说明](docs/configuration.md)

## Changelog

参阅 [CHANGELOG.md](CHANGELOG.md)。

## Upstream

Original project: https://github.com/n9e/nightingale


