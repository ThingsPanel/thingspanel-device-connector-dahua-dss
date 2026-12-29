# DSS OSS V8.7 实验接口配置

## Profile 标识

`oss-v8.7-experimental` 代表本项目按照公开社区客户端字段编写的实验接口配置。它不是 Dahua 发布的协议版本，不是官方认证，也不承诺 DSS V8.7 或其他版本均可互操作。当前仓库没有真实 DSS 请求回执。

主要来源是 [borlafu/dahua-dss-client](https://github.com/borlafu/dahua-dss-client/tree/e0102945ca54bf6320900f5b3001d1fe3debf840)，固定 commit `e0102945ca54bf6320900f5b3001d1fe3debf840`，仓库声明针对 HTTP API V8.7 并采用 MIT。第二个独立来源 [mwandotheboss/Dahua-DSS-Integration](https://github.com/mwandotheboss/Dahua-DSS-Integration/tree/be43e50654dcd9e86c84704c93d9ceda66539155) 使用相同认证路径与 token header，但主要展示访问控制记录等其他模块。两个来源的差异作为 profile 限制保留，不自动回退到不同签名或请求变体。

## 已实现请求形状

| 作用 | Profile 请求 | 当前解析 | 证据边界 |
| --- | --- | --- | --- |
| 初次 challenge | `POST /brms/api/v1.0/accounts/authorize`，JSON `{ "userName": "…" }` | 预期 HTTP 401，JSON `realm` 与 `randomKey` | borlafu 客户端与 mock 采用此形状。Mwando 还传 `clientType` 并检查 `publickey`，所以不是跨版本固定事实 |
| 完成认证 | 同一路径 POST，JSON `userName`, `randomKey`, `signature` | HTTP 200 且顶层 `token` 非空 | 签名采用公开客户端的 MD5 链。没有使用其它来源提到但实现未用到的 `publickey` 字段 |
| 后续认证 | JSON 请求使用 `Content-Type: application/json;charset=UTF-8`，携带 `X-Subject-Token` | HTTP 200 且 JSON `code=1000` 为 profile 成功 | 不记录 token 或完整 DSS 返回体。非 200、非 1000 或解析失败均以脱敏错误返回 |
| 读取设备树 | `POST /brms/api/v1.0/tree/devices`，JSON `categories:["1"]`, `containVirtualDevice:"1"`, `resourceTypes:[]` | 解析 `data.devices`，设备字段含 `code`, `name`, `orgCode`, `units[].channels[]`。通道观察字段含 `channelCode`, `channelName`, `status` | 这些字段只来自 borlafu 的单源实现和显示层。组织层级完整 schema 未由该来源证明 |
| RTSP 按需预览 | `POST /brms/api/v1.0/MTS/Video/StartVideo`，JSON `{ "data": { "streamType":"1", "channelId":"…", "dataType":"1" } }` | `code=1000` 时解析 `data.url` 和 `data.token`，并把 token 合并进返回 URL | 公开测试使用 mock URL，不是 DSS 实机回执。代码只在用户预览请求时调用 |
| HLS 按需预览 | `GET /brms/api/v1.1/video/live/channel/{channelId}/hls?protocol=http&streamType=1` | 解析 `data.streamUrl` | 只有 borlafu 单源证据。无 V8.9 兼容结果 |
| 注销 | `POST /brms/api/v1.0/accounts/unauthorize`，空 JSON body，携带 `X-Subject-Token` | 要求 HTTP 200，清除客户端内存 token | 由公开客户端实现，每个接入点使用独立CookieJar；实际 DSS cookie约束仍待实测 |

路径、字段和 mock 依据有逐项整理版，见 [/Volumes/KIOXIA/scratch/tp-video-01a2bf0f/batch2/dahua-oss-api-profile.md](/Volumes/KIOXIA/scratch/tp-video-01a2bf0f/batch2/dahua-oss-api-profile.md)。该文件用于研发证据查看，不是 API 规范。

## Token 和错误处理

HTTP 401 在正常业务请求上会清除本地 token、重新走一次 challenge，再最多重放原业务请求一次。连续 401 与 HTTP 403 作为授权错误结束，不进入循环。网络与 JSON 错误不会暴露原始请求或响应内容。

公开来源没有一致说明认证响应中的 `duration` 是会话到期时刻还是 keepalive 调度间隔。Mwando 示例把 keepalive 响应的 `duration` 用作 keepalive 间隔。当前 profile 不用它计算失效时间，只在业务 HTTP401 后进行一次受限重登录；不推断 token TTL。

预览 token 的有效期没有在两个视频客户端中解析出来。没有服务端过期字段就报告 `expiry_known=false`。连接器每次收到授权预览请求都重新申请 URL，不缓存返回值。不得从认证 token 的 duration 推断预览 URL 的 TTL。

## 状态和事件

在线状态来自定时重读设备树。代码仅在公开客户端字段为 `"1"` 或 `"0"` 时生成状态，观测时间是连接器本次读取时间。该 profile 没有通过代码证明 DSS 的在线/离线推送协议。

真实 DSS 事件模式默认 `disabled`。公开 OSS 来源中没有视频事件 subscription client。Mwando 仓库中的访问记录 API 是访问控制历史记录分页查询，不是实时视频 alarm subscription。官方公开介绍虽列出 real-time alarm subscription 能力，但没有公开本文所需的传输和字段协议。

`lab-poll` 使用本仓库独立运行的 Python fixture 路径 `GET /__lab/events?after=…`。只有设置 `DSS_ENABLE_LAB=1` 且HTTPS health返回独立mock的fixture marker才允许打开。此环境变量只做显式开关，当前连接器没有自动验证配置地址是否属于本地模拟器。必须由部署者把 `base_url` 指向独立 Python fixture，不能在真实 DSS 接入点启用 `lab-poll`。事件字段 `seq`, `type`, `phase`, `channelId`, `eventId`, `occurredAt` 与 `source=lab-only` 属于模拟器合成数据。它不能用来宣称兼容真实 DSS 事件接口。该模式必须将接入点指向本地 fixture，不要指向真实 DSS。

## 传输安全与媒体边界

客户端只允许 HTTPS origin，不跟随重定向，使用系统 CA 和 TLS 1.2 或更新版本。自签测试环境可通过 `DSS_CA_FILE` 提供对应 CA PEM，不支持关闭证书验证。单请求超时 15 秒，响应体有 8 MiB 上限。

Python fixture 只生成 DSS 形状的 JSON 响应。测试播放地址可由单独的 `MOCK_DSS_VIDEO_ORIGIN` 生成合成 HLS manifest。连接器不获取 HLS 内容、不转发媒体、不转码也不存储媒体。合成地址只用于离线连通性与 URL 传递测试。

## 当前不能从 OSS 证据推出的结论

- 不保证 V8.7 真机兼容，也不保证 DSS Professional、Express、Onebox 或 Ultimate 之间兼容。
- 不证明 `clientType`, publickey、cookie、token refresh 和 session lifetime 的完整约束。
- 不证明组织分页、所有设备类型、状态枚举与状态订阅语义。
- 不证明预览 URL 的可播放性、授权范围、TTL 或是否一次性。
- 不证明 video alarm、MQ、WebSocket、SSE、callback 或事件去重字段。
- 不将社区代码许可证扩展到 Dahua 文档、DSS 程序或其它受限资源。
