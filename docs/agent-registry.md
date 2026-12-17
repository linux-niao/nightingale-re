# Agent Registry

## 注册与认证概念

- **Enrollment Ticket / Enrollment Token**：用于首次注册或管理员授权的批次注册凭据。
- **Agent Credential**：注册成功后由服务端为 Agent 签发的独立长期认证凭据。
- **Machine Fingerprint**：机器身份识别信息，不是认证凭据，不能代替 Enrollment Token 或 Agent Credential。
- **Identity Source**：记录机器指纹来源类型。

## 凭据存储

- 服务端数据库保存 Credential Digest，不保存 Credential 明文。
- 客户端将 Agent 身份和 Credential 保存在 `conf/.n9e-agent/identity.json`。
- Credential 明文只在签发/恢复流程中返回客户端；前端不得显示明文或 Digest。

## 身份恢复边界

- 相同机器指纹可用于符合服务端状态条件的 Agent 身份恢复。
- 已存在 Agent ID 与请求机器指纹不一致时应拒绝身份冲突。
- 复制整个虚拟机镜像且保留相同 SMBIOS/VM UUID 时，客户机内部无法可靠区分克隆实例；应在虚拟化平台重新生成 UUID。
- 机器指纹是识别因子，不应被当作秘密或独立认证因子。
