# 第三方来源

- ThingsPanel Connector Kit service-go 完整原始参考在 `_reference/`，不编译/不入镜像；来源与版本见 docs/evidence.md。
- Go SDK v1.1.0：go.mod/go.sum 固定，官方 LICENSE_SCOPE 已明确补授权至 v1.1.0 源 commit fa39f24ea7bdcbe781029ec515713e7804250134，Apache-2.0；公开分发必须保留其 LICENSE/NOTICE/LICENSE_SCOPE，见 docs/evidence.md。
- 已用 go mod tidy 移除未使用的 Paho MQTT 和间接依赖；当前候选仅依赖 SDK，不代表已完成 MQTT 集成。
- 同类 MIT 客户端仅为许可调研对象，未复制代码。
- 不包含大华受限文档、SDK、视频流或账号资料。
