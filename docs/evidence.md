# 资料与许可证据

## 官方资料能确认的范围

- [大华 Integration With DSS](https://www.dahuatech.com/products/software/on-premise-software/ecosystem/integration-with-dss) 宣传设备/组织管理、通道在线状态订阅、视频直播/回放和实时告警能力。它说明 API Guide 需注册生态伙伴并签 NDA 后下载，调试工具需另申请 API license key。
- [官方生态伙伴知识库](https://depp.dahuasecurity.com/knowledgeBase) 的公开搜索索引列有 DSS V8.9 的 API 文档条目，涵盖 Pro/Express/Onebox 与 Ultimate。目录存在不能证明本项目已取得文档、授权或实测。
- [大华 DSS Professional V8.7 发布说明](https://www.dahuasecurity.com/au/about-dahua/news-events/news/product-launches/dahua-launches-dss-professional-v8.7%3A-make-your-security-easier-with-enhanced-features) 提到 API 调试能力。这不是完整 API 协议说明。

历史本机核查未发现获授权的 API Guide、NDA/API key 资料或 DSS 测试账号。此结果仅说明本项目没有厂商授权材料。当前明确采用公开 OSS-derived `oss-v8.7-experimental` 进行独立客户端和离线模拟，不再把缺少 NDA 资料当成开发实验客户端的停止条件。真实 DSS 许可、build 兼容和上线权利仍需独立核实。

## OSS API profile 证据

| 参考来源 | Commit 和许可 | 可支持的实验字段 | 未支持的结论 |
| --- | --- | --- | --- |
| [borlafu/dahua-dss-client](https://github.com/borlafu/dahua-dss-client/tree/e0102945ca54bf6320900f5b3001d1fe3debf840) | `e0102945ca54bf6320900f5b3001d1fe3debf840`，MIT，README 声明 DSS HTTP API V8.7 | 两阶段 authorize、`X-Subject-Token`、device tree、RTSP/HLS 地址和 mock 单测 | 没有告警订阅实现、实机回执、TTL 证据或 V8.9 结果 |
| [mwandotheboss/Dahua-DSS-Integration](https://github.com/mwandotheboss/Dahua-DSS-Integration/tree/be43e50654dcd9e86c84704c93d9ceda66539155) | `be43e50654dcd9e86c84704c93d9ceda66539155`，MIT | 相同 authorize 路径与 token header，访问控制记录分页请求和 keepalive/updateToken 示例 | 版本未固定。访问记录是历史分页查询，不是视频 alarm realtime subscription。续期调度函数在该 commit 未见调用 |
| [camivbraz/dahua-dss-integration](https://github.com/camivbraz/dahua-dss-integration/tree/e0bc0c046e86051087e0eaab202e1fedc070d981) | `e0bc0c046e86051087e0eaab202e1fedc070d981`，未发现 LICENSE | 单页列出 ACS 人员组和人员 CRUD 路径，并声称 token 自动续期 | 只作事实阅读，未复制。没有视频 client、续期请求路径或响应证据 |
| [hardysonarthy/mock-dahua-dss](https://github.com/hardysonarthy/mock-dahua-dss/tree/7e3cfaa7bc4d33ae3023e4fcb133dfc2d75b20e4) | `7e3cfaa7bc4d33ae3023e4fcb133dfc2d75b20e4`，MIT | 无实现字段 | 该 commit 只有 `.gitignore` 与 LICENSE，不能作为模拟协议实现依据 |

两份可执行社区代码独立重现 `/brms/api/v1.0/accounts/authorize` 入口与 token 请求头，Mwando 版本首次请求还带 `clientType` 并读取 `publickey`，borlafu 版本没有这两个字段。连接器采用 borlafu 的字段作为独立命名 profile，不声称跨版本统一。

树形发现和 RTSP/HLS 请求当前只有 borlafu 单源依据，响应测试是 mock。社区客户端没有证明真实 preview TTL，因此有效期为 unknown 并按需现取、不缓存。上述四个仓库均没有可审计的真实 DSS 视频告警订阅实现。真实 event 模式在插件内默认禁用。`lab-poll` 是本项目 Python fixture 的隔离长轮询，不是厂商接口。

完整请求路径、header、body、响应字段、错误边界和未知字段见 [OSS profile](oss-profile.md)。研究底稿在开发 scratch 区，不作为分发 API 文档。

## 代码许可证与第三方 notice

- 本仓库独立编写代码为 MIT，版权声明为 ThingsPanel contributors。MIT 不授予 Dahua API 文档、DSS 程序、Dahua SDK 或商标使用权。
- `github.com/thingspanel/device-connector-sdk-go v1.1.0` 对应官方不可变源码提交 [`fa39f24ea7bdcbe781029ec515713e7804250134`](https://github.com/ThingsPanel/device-connector-sdk-go/tree/fa39f24ea7bdcbe781029ec515713e7804250134)。官方在提交 [`b9d144ebf337200717dd606f10512f69ebc5607b`](https://github.com/ThingsPanel/device-connector-sdk-go/commit/b9d144ebf337200717dd606f10512f69ebc5607b) 添加 LICENSE_SCOPE，明确将 v1.1.0 的 ThingsPanel 自有材料纳入 Apache-2.0。旧 module archive 本身不含 LICENSE 文件，分发旧版本需随附 SDK LICENSE 与 LICENSE_SCOPE。保留任何适用的版权、专利、商标、署名和第三方 license/notice。副本在 `docs/licenses/sdk-LICENSE` 和 `docs/licenses/sdk-LICENSE_SCOPE.md`。
- 依赖许可证和适用声明随仓库记录在 `docs/licenses/`。当前 go.mod 包括 Eclipse Paho MQTT、Gorilla WebSocket、golang.org/x/net、golang.org/x/sync，以及 SDK。发布源码包和镜像都应保留相关 LICENSE/NOTICE。
- borlafu 与 Mwando 代码只用于协议事实交叉检查，没有复制代码。camivbraz 无 LICENSE 的页面只作事实研究。hardysonarthy 仓库没有可复用模拟实现。
- 不打包受限厂商文档、DSS 软件、Dahua SDK、账号资料或真实视频。

## 历史公共目录查询

最初公开 catalog 快照没有发现 Dahua/DSS 插件记录。该快照不覆盖私有投稿、后续变更或审批状态，不能据此推断当前查重结果，也不代表连接器不能提交。正式资源中心投稿前仍应按当时目录重新查重并核对回执。
