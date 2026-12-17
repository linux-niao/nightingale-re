# Nightingale 9.4.0 + Categraf v0.5.26 远程配置补丁

本包在用户上传的 Nightingale 9.4.0 源码基础上增加 Categraf HTTP Provider 远程配置管理。前端改动单独放在 `frontend-patch/`，因为上传的后端源码包不含 n9e/fe 的 TypeScript 源码。

## 快速索引

- 后端完整修改版：本 zip 中 Nightingale 原有源码目录。
- 服务端配置说明：`doc/design/categraf-remote-config.md`
- 前端源码补丁：`frontend-patch/README.md`
- 前端 service、Drawer 和 `List.tsx` patch：`frontend-patch/src/` 与 `frontend-patch/targets-List.patch`

## 关键行为

1. 管理员在 Nightingale 配置插件正文，设置插件名、格式和目标范围。
2. 管理员为每台 Categraf 主机生成独立 Token；Token 只明文返回一次，数据库只存 SHA-256 摘要。重新生成会撤销该主机旧 Token。
3. Categraf v0.5.26 的 HTTP Provider 定时 GET `/v1/n9e/categraf/configs`，以 `agent_hostname` 和 `X-N9E-Agent-Token` 标识主机。
4. 服务端根据主机 ident、所属业务组和配置范围计算配置集版本，返回 Categraf 原生 JSON 协议。
5. 配置更新、停用、删除都会改变目标主机的配置集版本；客户端在下个轮询周期识别变更并热加载/移除旧配置。

## 重要限制

- 远程配置采用 Categraf 主动轮询，不是服务端建立到客户端的反向连接。
- 主机必须先向 Nightingale 成功 heartbeat 注册，然后生成该主机 Token，再把 Token 写入对应客户端的 `[http_provider].headers`。
- 管理 API 和 Token 生成 API 仅管理员可用。
- Go 测试未能在打包环境执行：源码 `go.mod` 要求 Go 1.25.0，当前环境只有 Go 1.23.2，工具链自动下载因 DNS 网络不可用失败。已对新增 Go 文件执行 `gofmt` 语法解析；请在 Go 1.25.0 环境执行 `go test ./models ./center/router` 和完整构建。
