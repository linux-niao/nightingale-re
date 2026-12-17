# gRPC 双向流与配置主动下发

## 通信模型

- gRPC transport：标准 gRPC over HTTP/2。
- 应用层消息：当前设计采用双方约定的 `n9e-json` JSON codec；N9E 与 Categraf 的 wire struct、JSON tag 和 codec 名必须匹配。
- `Connect`：双向流，承载 hello、heartbeat、任务状态、配置推送和配置 ACK。
- `GetTaskMeta`：unary gRPC 方法，继续桥接原 IBEX 同名任务元数据逻辑。

## 配置主动下发流程

1. 管理员在 N9E 新增、修改、禁用或删除远程采集配置。
2. N9E 保存配置并发布配置变更事件。
3. 在线 gRPC Session 收到事件，服务端按 Agent ident、业务组和配置作用范围生成完整配置快照。
4. N9E 主动向 Agent 发送快照。
5. Categraf 校验格式及 SHA-256 Checksum，写入本地文件和 Manifest。
6. Categraf 更新运行中的插件并返回配置 ACK。
7. Agent 断线重连后，服务端重新发送完整快照；空快照用于清除客户端已不再受管理的旧远端配置。

设计中还包含周期性 reconciliation，用于覆盖业务组成员变化等非配置 CRUD 事件。

## 本地配置文件布局

```text
conf/input.<plugin>/n9e-remote-<checksum>.toml
conf/.n9e-remote/manifest.json
```

远端同步器只管理 `n9e-remote-` 前缀文件；不应删除普通本地配置文件。被 N9E 接管的插件应避免同时由 LocalProvider 重复加载。

## 旧 IBEX 兼容

- `UseGRPC=false`：保留原 IBEX TCP + MessagePack + `net/rpc` 路径。
- `UseGRPC=true`：外部 Agent 连接 gRPC；原 IBEX RPC 服务在 loopback Bridge 上供 gRPC 服务桥接。
- 先启动 N9E gRPC Listener，再逐批切换 Categraf；回退时先将 Categraf 设为旧模式，再关闭 N9E gRPC 模式。

## 当前实现边界

ACK 是客户端配置应用结果反馈，不应在没有额外持久化审计实现时宣传为完整的逐主机历史审计。前端是否展示逐主机 ACK 状态，应以对应 FE/API 实际实现为准。
