# ThingsPanel 大华 DSS 连接器

本连接器提供 `oss-v8.7-experimental` 实验接口配置。它根据公开社区客户端和 mock 资料独立实现 DSS HTTPS 会话、视频通道发现、状态轮询与按需预览地址返回。接口参考没有大华官方认证，也没有对具体 DSS build 的兼容保证。

0.1.0 版本范围限于这个开源参考实验 profile 和离线模拟验证。真实 DSS 版本兼容、授权范围和正式签名属于后续验收范围。

## 功能范围

| 功能 | 使用条件与行为 | 明确边界 |
| --- | --- | --- |
| 设备与视频通道发现 | 保存 HTTPS 地址、准确产品名和 build、`api_profile=oss-v8.7-experimental`、账号和口令后，连接器尝试两阶段认证并读取视频设备树 | 请求路径和字段依据公开 V8.7 客户端。其他产品线/build 可能不同，表单接受版本文字不等于该版本已验证 |
| 设备绑定与解绑 | 使用 ThingsPanel 托管身份回读保存的接入点和绑定设备。发现编号含可信接入点身份、DSS origin 和通道 ID | 发现时不信任 voucher 自填的接入点 ID。找不到唯一匹配的已保存接入点时拒绝发现 |
| 在线状态 | 默认每 10 秒重读设备树。可用 `DSS_POLL_INTERVAL` 设置不低于 1 秒的轮询间隔 | 根据公开客户端显示的状态字符串 `1` / `0` 映射在线/离线。没有状态值时不造值。这是轮询，不是 DSS 状态推送 |
| 按需预览 | 授权的运行时预览请求触发一次 DSS 地址生成调用，可选择 RTSP 或 HLS | 预览 URL 不在连接器缓存。公开客户端没有给出 preview token TTL，连接器把有效期报告为 unknown。下游应当每次现取，不应缓存。连接器不拉取、转发、转码或存储媒体 |
| 事件 | `event_mode` 默认 `disabled`，不会连接或声明真实 DSS 告警订阅 | `lab-poll` 只用于独立 Python mock，且要求 `DSS_ENABLE_LAB=1`。事件路径和字段是 `lab-only` 合成样本，绝非 Dahua 事件接口 |
| 模拟视频 | Python mock 可指向单独运行的合成 HLS origin | HLS 清单和样本由独立 mock origin 提供。插件不处理视频媒体 |

## 连接和安全条件

- DSS 请求只使用 HTTPS，最低 TLS 1.2。客户端使用系统 CA。私有测试 CA 可通过 `DSS_CA_FILE` 指向 PEM 文件，不要关闭证书校验。
- 每个 DSS 请求有超时和响应大小上限。HTTP 401 会触发最多一次重新登录和原请求重试。权限拒绝不会无限重试。
- 关闭连接器时会尝试调用 DSS unauthorize；权威绑定快照更新后会清理已解绑/配置轮换的 MQTT 连接和 DSS 会话。
- `lab-poll` 还会通过 HTTPS 检查独立 mock 的 fixture marker；不要把真实 DSS 地址与 lab 事件模式组合使用。
- 请使用独立实验租户和专用低权限账号。不要在日志、示例或 Git 中放入口令、平台 token、DSS 返回原文或完整播放 URL。

## 离线验证

```sh
go test -race -count=1 ./...
python3 lab/mock-selftest.py
```

Python fixture 只验证本项目实验 profile 的输入输出形状。它不能证明真实 DSS 兼容、实际 HLS 播放、ThingsPanel 生产安装或厂商许可。

## 接口研究和许可

请求/响应形状、单源与双源证据、未验证字段见 [OSS profile](docs/oss-profile.md) 和 [资料与许可证据](docs/evidence.md)。

本项目独立编写部分采用 MIT 许可。ThingsPanel Device Connector SDK v1.1.0 由官方 Apache-2.0 补授权，分发时附带本仓库保存的 SDK LICENSE 与 LICENSE_SCOPE，并保留适用的第三方版权、署名和许可证声明。完整依赖清单见 [THIRD_PARTY.md](THIRD_PARTY.md)。不包含大华软件、SDK、账号或受限文档。

## 部署与持久状态

首版支持手动 Docker 部署：使用发行镜像 `ghcr.io/thingspanel/thingspanel-device-connector-dahua-dss:0.1.0`，以 UID/GID 10001 运行，将专属可写持久卷挂到 `/var/lib/dahua-dss`，根文件系统只读，去除多余 capabilities。初始化该卷为10001所有、0700权限；口令和平台token仅用受控env-file/secret注入。不要使用共享卷。

平台注入 `CONNECTOR_SERVICE_IDENTIFIER=dahua-dss`、实例ID、`THINGSPANEL_BACKEND_URL`、`TP_PLUGIN_RUNTIME_TOKEN`或SDK支持的只读token文件，以及 `TP_MQTT_BROKER`。`DSS_STATE_DIR`可指定持久卷路径。租户在接入点填写独立账号、准确产品/build和实验profile；先保存接入点，再发现和绑定通道。

当前正式 Agent 不提供插件持久数据卷挂载，自动安装尚未验收；不能把没有持久卷的只读容器视为兼容安装。正式 Agent 安装兼容需后续补验，手动 Docker 模式也需要平台注册服务与受控内部网络。

预览仅通过内部 `POST /api/v1/dss/preview`，JSON `{"device_id":"平台设备ID"}`，使用托管运行身份Bearer。返回URL仅交给获授权的播放器，不写入遥测/日志。该内部入口不是新增的ThingsPanel通用播放UI；上游协议/编码须由播放器支持。

在线状态上报到绑定设备MQTT，事件模拟输出为 `dss_alarm_key/kind/phase/at` 遥测字段；没有声明接通ThingsPanel原生事件中心。去重窗口默认24小时、最多10000个未过期身份，满额或落盘失败会拒绝确认；消费者仍需按 `dss_alarm_key` 处理至少一次投递。
