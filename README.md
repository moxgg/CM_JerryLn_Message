# CM_JerryLn_Message

一个独立的「中国移动新消息」通道 **Go 客户端 + HTTP 服务**。纯 Go 实现，仅依赖一个 WebSocket 库；不绑定任何上层框架，可单独编译为单个二进制直接运行。

> 本仓库是协议客户端本身的独立实现，不含任何第三方产品的代码或引用。

## 协议要点（已实测确认）

通道通过 **安全的 WebSocket（WSS）+ JSON 文本帧** 通信，关键事实如下：

| 项目 | 确认值 |
| --- | --- |
| 传输 | `wss://`（TLS），载荷为 JSON 文本帧 |
| 鉴权 | 握手请求头 `X-API-Key: <key>`；连接后首帧 `{"type":"auth","apiKey":"<key>","version":"2.0"}` |
| 鉴权结果 | `auth_ok` / `auth_failed`（超时 10s） |
| 心跳 | 每 15s 发送 `{"type":"ping"}`，服务端回 `{"type":"pong"}`（超时 10s） |
| 发送 | `{"type":"send","apiKey":"<key>","content":"<文本>","messageId":"msg_<ts>_<随机>"}` |
| `to` 字段 | **省略 / 空串 = 发给 Key 本人**（可投递）；任意非空值会被服务端拒绝 |
| 送达回执 | **无**。发送成功仅代表帧已写入 socket，不代表对方已收到 |
| 重连 | 指数退避 3s→60s，带 ±20% 抖动 |
| 文件上传 | `POST {uploadUrl}/upload`（`multipart/form-data`：`file` + `apiKey`），成功码 `10200`，`data` 为媒体地址 |

已知的服务端拒绝提示（非错误码，以 `text_message` / `error` 帧回推）：

- `SEND_TO_OTHERS_UNSUPPORTED` — 该通道只允许发给 API Key 本人，省略 `to` 字段即可发给本人。
- `EMPTY_CONTENT` — `content` 不能为空字符串。

## 目录结构

```
CM_JerryLn_Message/
├── main.go               # CLI 入口（cm）
├── go.mod
├── .env.example          # 配置样例
├── .env                  # 本地密钥（gitignore，不提交）
├── internal/
│   ├── model/            # 协议类型
│   ├── logger/           # 日志 + 脱敏（Key/手机号绝不明文）
│   ├── config/           # 环境变量 / .env 加载
│   ├── message/          # 帧构造 / 入站归一化 / 拒绝匹配
│   ├── event/            # 轻量事件分发
│   ├── transport/        # WebSocket 传输（心跳 + 重连）
│   ├── client/           # 客户端核心（连接/鉴权/发送/上传）
│   └── server/           # HTTP API
└── examples/basic/       # SDK 最小用法示例
```

## 构建

```bash
go build -o cm .        # 生成 cm 二进制
go test ./...           # 离线单元测试
```

## 配置

支持环境变量或 `.env` 文件（环境变量优先）：

| 变量 | 说明 | 默认 |
| --- | --- | --- |
| `CM_API_KEY` | 通道 API Key，须以 `ak_` 或 `app_` 开头 | 无 |
| `CM_SERVER_URL` | WSS 网关地址 | 内置默认值 |
| `CM_UPLOAD_URL` | 上传基址 | 内置默认值 |
| `CM_VERSION` | 协议版本 | `2.0` |
| `CM_PORT` | HTTP 服务端口 | `8787` |

## CLI 用法

```bash
cm status                 # 检查 Key 与连接状态
cm send "内容"            # 发送文本（省略 --to 即发给本人）
cm send "内容" --to self  # 会被服务端拒绝（演示语义）
cm listen --seconds 60    # 保持连接并打印入站消息
cm upload <文件路径>      # 上传文件，返回 mediaUrl
cm test                   # 自检套件（中文/Emoji/特殊字符/空/超长/重复/错误Key）
cm serve                  # 启动 HTTP API 服务
```

均可用 `--key ak_xxx` 显式指定 Key，或用 `--debug` 开启调试日志。

## HTTP API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 服务与连接状态（Key 已脱敏） |
| POST | `/api/test` | 用当前 Key 做一次连通性测试 |
| POST | `/api/send` | 发送文本（`{"content":"...","title?":"...","to?":"..."}`） |
| GET | `/api/logs?limit=100` | 最近内存日志（已脱敏） |

请求体中的 `apiKey` 可省略，省略时使用环境变量 / `.env` 中的值。同一 `apiKey` 复用一条长连接。

## SDK 最小示例

```go
c, _ := client.New(client.Options{APIKey: os.Getenv("CM_API_KEY")})
if err := c.Connect(); err != nil { /* ... */ }
defer c.Disconnect()
res, _ := c.SendText("你好，来自 CM_JerryLn_Message", "")
fmt.Println(res.Ok, res.MessageID)
```

## 安全说明

- 所有日志对 API Key、Token、Cookie、手机号自动脱敏（前 3 后 3 / 前 3 后 4）。
- 真实 Key 仅存放在 `.env`（已被 gitignore），**不会**进入代码、注释或提交历史。
- TLS 证书校验默认开启；跨域重连、心跳、断线重连均为内置行为。

## 测试

- `go test ./...` 运行离线单元测试（脱敏、帧构造、拒绝匹配、Key 校验等）。
- 实时连通性测试需显式开启：

```bash
CM_LIVE=1 CM_API_KEY=ak_xxx go test ./internal/client/ -run TestLiveConnectivityAndSend -v
```
