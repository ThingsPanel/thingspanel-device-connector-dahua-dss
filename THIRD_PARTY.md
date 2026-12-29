# 第三方来源

- ThingsPanel Connector Kit service-go 完整原始参考在 `_reference/`，不编译/不入镜像；来源与版本见 docs/evidence.md。
- Go SDK v1.1.0：go.mod/go.sum 固定，官方 LICENSE_SCOPE 已明确补授权至 v1.1.0 源 commit fa39f24ea7bdcbe781029ec515713e7804250134，Apache-2.0；公开分发必须保留其 LICENSE/NOTICE/LICENSE_SCOPE，见 docs/evidence.md。
- Eclipse Paho MQTT v1.5.0 用于设备凭据 MQTT 遥测/状态，依赖 Gorilla WebSocket v1.5.3、golang.org/x/net v0.27.0、golang.org/x/sync v0.7.0；相关 LICENSE/NOTICE 原文随 docs/licenses 分发并进入镜像。
- 同类 MIT 客户端仅为许可调研对象，未复制代码。
- 不包含大华受限文档、SDK、视频流或账号资料。
