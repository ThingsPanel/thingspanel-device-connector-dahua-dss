# 0.1.0 验证范围

版本为公开社区代码参考的 `oss-v8.7-experimental`。真实大华 DSS 产品/build、厂商授权、视频事件协议和实际摄像头效果均未验收。

## 可复现离线测试

```sh
go test -race -count=1 ./...
go vet ./...
python3 lab/mock-selftest.py
```

Go 测试实际启动独立 Python HTTPS fixture，校验证书、challenge 签名、错误口令、设备树、在线/离线、按需预览、业务错误、会话过期后重新认证、注销、内部订阅/去重。模拟端ID与输入数据单独定义，没有导入客户端预期数据。生命周期测试覆盖快照变更取消、相同快照不重订阅、瞬断退避、授权错误停止、解绑/跨scope隔离和退出。

去重只保存事件身份哈希与截止时间，失败不确认，单实例锁和原子落盘；容量满明确失败。跨进程/容器重启必须挂持久卷。发送成功与落盘之间崩溃可能重复，消费端仍须按dss_alarm_key去重，没有exactly-once承诺。

## 容器与 ThingsPanel

本轮使用本机linux/arm64实验镜像、只读根、non-root、资源限制和独立数据卷，复用健康CE环境的新专属租户。实际结果见交付记录。测试镜像只额外含本次模拟CA公钥，不含私钥/口令/平台token；公开发行镜像不包含该CA。

平台出口为绑定设备MQTT凭据的 `devices/telemetry` 和 `devices/status/<device_id>`。模拟事件落到 `dss_alarm_key/kind/phase/at` 遥测字段，未宣称已经接入平台原生事件中心。发现身份只来自托管平台已保存接入点的唯一匹配，不接受自填scope。

当前正式Agent不支持持久数据卷，因而未验证其自动安装；不会修改共享Agent/目录或弱化只读规则。可用手动Docker+持久卷部署，自动安装兼容后补。

## 媒体与事件边界

DSS预览API客户端仅传递上游返回URL，不请求、转发、转码或保存媒体。测试用独立合成HLS源验证URL链路和解码，不等于DSS真机或RTSP效果。没有已知preview TTL时报告unknown，每次现取。

`lab-poll`只用于带专门marker的独立模拟器，不是DSS视频告警接口；正式profile默认disabled。未知协议不会用单机CGI/乐橙SDK代替。
