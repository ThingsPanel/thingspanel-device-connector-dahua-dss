# 资料与许可证据

## 官方能力与资料条件

- [大华 Integration With DSS](https://www.dahuatech.com/products/software/on-premise-software/ecosystem/integration-with-dss)：官方说明组织/设备资源、设备/通道在线状态订阅、视频直播及告警订阅能力；How To Get API 要求注册生态伙伴、签 NDA、下载 API Guide、安装 DSS Professional、取得 API license key 后开发验证。
- [官方生态伙伴知识库](https://depp.dahuasecurity.com/knowledgeBase)：公开搜索索引可见 `Dahua HTTP API For DSS_EN_V8.9`（Pro/Express/Onebox）与独立 Ultimate V8.9 条目。目录存在不代表已获得文档、接口许可或所有版本兼容；本次没有下载受限正文。
- [官方 DSS Professional V8.7 发布说明](https://www.dahuasecurity.com/au/about-dahua/news-events/news/product-launches/dahua-launches-dss-professional-v8.7%3A-make-your-security-easier-with-enhanced-features)：API 在线调试能力，不是接口规范或现场授权。

| 需要的 wire 事实 | 当前可用证据 | 实施结论 |
|---|---|---|
| 精确产品/build | 只有公开产品系列、V8.7/V8.9信息；无现场 build | 不声明已支持版本 |
| 认证、续期与退出 | 没有授权的官方逐接口定义 | 无登录/Token实现 |
| 组织、通道分页及字段 | 官网只证明有能力 | 内部模型和校验；不猜字段 |
| 在线状态值与时间 | 官网只证明有订阅能力 | 内部 bool/unknown 与 UTC 模型，不映射数字枚举 |
| 预览接口、请求和有效期 | 官网只证明 live view 能力 | 内部按需校验，不拼 RTSP 地址、不猜有效期 |
| 告警订阅、重连/取消、ID/阶段 | 官网只证明订阅能力 | 内部接口/去重，不自建 webhook wire |

未使用 Scribd、非授权转载手册或单机 CGI/SDK 替代 DSS 官方接口证据。没有为获取资料注册、签约、申请许可或联系外部人员。

## 同类开源与许可证

- [borlafu/dahua-dss-client](https://github.com/borlafu/dahua-dss-client/tree/e0102945ca54bf6320900f5b3001d1fe3debf840)，固定提交 `e0102945ca54bf6320900f5b3001d1fe3debf840`，GitHub license API 和 LICENSE 正文显示 MIT；客户端自述针对 DSS HTTP API V8.7，有发现与预览能力。本项目未复制其源码，不以非官方客户端证明厂商 wire 契约、告警能力或实机兼容性。
- 根据同类开源证据，独立编写部分计划用 MIT，保持宽松。证据/第三方再分发范围未闭合前，远端必须保持 private；不能把 MIT 声明扩展到大华文档或二进制。
- ThingsPanel Connector Kit service-go：复制完整模板后保留 `_reference/`，当前原始 HEAD `4a38958f7aa3aef62ec247ff366ac3b190a16f05`，源工作区已有修改，未覆盖。模板示例不是 DSS 协议。本次未更改 Kit。
- Go SDK 固定 `github.com/thingspanel/device-connector-sdk-go v1.1.0`。官方 [LICENSE_SCOPE.md](https://github.com/ThingsPanel/device-connector-sdk-go/blob/b9d144ebf337200717dd606f10512f69ebc5607b/LICENSE_SCOPE.md) 明确将 v1.1.0 源提交 `fa39f24ea7bdcbe781029ec515713e7804250134` 纳入 Apache-2.0，确切版本补授权已核实。分发时保留 SDK LICENSE、NOTICE、LICENSE_SCOPE；此许可不覆盖大华文档。
- 本项目不分发任何大华 SDK、DSS 软件、协议原文或第三方代码。Go 依赖按 go.mod/go.sum 核对，公开镜像需另行闭合依赖许可清单。

## 核重

本机 Kit docs/connectors/connector-video、已有授权索引未发现 DSS 实现/账户资料；GitHub ThingsPanel 组织 500 条仓库查询无 dahua/dss；正式站公开 `/api/market/plugins` 返回66条且无 Dahua/DSS，`/api/market/plugins/dahua-dss` 和 `/dahua` 均404。公开查询不覆盖私有未审投稿，正式投稿前仍要查账号回执；本次不投稿。
