# ThingsPanel OCPP 监测插件 2.0.0

充电桩通过真实 OCPP WebSocket 接入本目录自带 bridge；每个 ThingsPanel 插件实例只接入一台已获授权的桩及其专属私有 bridge。管理员配置地址和只读令牌，租户仅填写随机引用与授权确认，发现与绑定后采集监测数据。一个二进制支持 SDK 插件、OCPP bridge、离线回放三种运行方式。

**2.0.0 是需管理员明确迁移的主要版本。** 旧版由接入点填写 bridge 地址和令牌，新版改为管理员指定的单一租户、桩与独立 bridge，并用随机引用授权。请先阅读 [安装与迁移指南](docs/INSTALL-MIGRATE-2.0.0.md)。

## 已实现范围

| 协议 | WebSocket 子协议 | BootNotification / Heartbeat | StatusNotification | MeterValues |
|---|---|---|---|---|
| OCPP 1.6J | `ocpp1.6` | 按 1.6 Schema 校验并回执 | connectorId、status、errorCode | 字符串数值、connectorId、可选 transactionId |
| OCPP 2.0.1 | `ocpp2.0.1` | 按独立 2.0.1 Schema 校验并回执 | evseId + connectorId、connectorStatus | 数字数值、evseId、unitOfMeasure.multiplier |
| OCPP 2.1 | `ocpp2.1` | 按独立 2.1 Schema 校验并回执 | evseId + connectorId、connectorStatus | 数字数值、evseId、unitOfMeasure.multiplier |

这是四类消息的监测子集。三版本均处理标准 `[2,id,action,payload]` CALL，返回 `[3,id,result]` 或 `[4,id,error,description,details]`。没有宣称完整 OCPP 或 OCA 认证。2.1 新增 SEND(6)、CALLRESULTERROR(5)、NotifyEventStream、双向充电、DER、支付等不在范围内；本版只接受 CALL，其他帧关闭连接。未实现的 action 返回 NotImplemented。

2.0.1 使用固定的 FINAL Schema，2.1 使用 Edition 1 Schema；并未验证后续全部勘误或 Edition 2。Schema 在编译时嵌入，不联网加载。

本程序作为监测型 CSMS 接收充电桩主动上报，不能直接读取另一个 CSMS。它占用桩的 CSMS 连接；与既有 CSMS 共存需要另行实现该系统的官方数据 API 或转发。不会主动轮询桩、发 TriggerMessage、授权充电或处理交易。尤其 2.x TransactionEvent 内携带的表值不被采集；需要桩主动发送 MeterValues。

## 构建和离线运行

需要 Go 1.22 或以上。首次获取依赖需要网络，依赖缓存齐备后样本回放只访问本机。

```sh
go mod download
go build -o ocpp .

# 示例凭据只用于本机回放；真实接入应换成独立的高强度令牌、每桩密码。
export OCPP_SNAPSHOT_TOKEN="$(openssl rand -hex 24)"
./ocpp bridge -listen 127.0.0.1:9220 -stations testdata/stations.example.json
```

另一个终端执行：

```sh
export OCPP_STATION_PASSWORD=offline-station-password
./ocpp replay -url ws://127.0.0.1:9220/ocpp/CP16 \
  -protocol ocpp1.6 -file testdata/ocpp16.jsonl
./ocpp replay -url ws://127.0.0.1:9220/ocpp/CP201 \
  -protocol ocpp2.0.1 -file testdata/ocpp201.jsonl
./ocpp replay -url ws://127.0.0.1:9220/ocpp/CP21 \
  -protocol ocpp2.1 -file testdata/ocpp21.jsonl

curl -fsS -H "Authorization: Bearer ${OCPP_SNAPSHOT_TOKEN}" \
  http://127.0.0.1:9220/api/v1/ocpp/snapshot
```

每次回放输出四条匹配的 CALLRESULT。三桩均产生 1250 Wh 电量、7200 W 功率以及 L1/L2 独立电压。回放程序退出后 `connected` 变为 false，桩仍可发现，最后读数保留。需要观察在线状态可给 replay 加 `-hold 30s`。样本是本项目编写的协议测试数据，并非真实桩抓包。

## 真实充电桩接入

准备 `stations.private.json`，键名必须等于桩连接 URL 的身份和 HTTP Basic 用户名：

```json
{
  "YOUR-STATION-001": {
    "password": "replace-with-a-unique-station-secret",
    "protocols": ["ocpp1.6", "ocpp2.0.1", "ocpp2.1"]
  }
}
```

启动命令：

```sh
export OCPP_SNAPSHOT_TOKEN="$(openssl rand -hex 24)"
./ocpp bridge -listen 0.0.0.0:9220 -stations stations.private.json \
  -heartbeat 60 -tls-cert /config/server.crt -tls-key /config/server.key
```

桩配置：URL `wss://bridge.example.com:9220/ocpp/YOUR-STATION-001`，Basic 用户名 `YOUR-STATION-001`，密码来自上述文件，子协议按实际版本选择。也可在受控内网使用 TLS 终止代理；代理需要保留 WebSocket 升级头、Authorization 和原始路径。bridge 支持 TLS 1.2 以上和 Basic 认证，未实现 mTLS、证书签发及完整 OCPP Security Profile 状态机。

本版身份限定为 1–48 位 ASCII 字母、数字及 `_.@|+-`，`|` 在 URL 中写 `%7C`。这是标准身份字符范围的子集。连接认证在 Upgrade 前检查；未知桩 404，密码错误 401，同身份并发连接 409。未协商到允许的子协议时，按 Part 4 完成无子协议的升级后立即关闭。密码/快照令牌至少 16 字符，密码允许任意非空字符组合，凭据通过环境变量和文件读取，不在日志输出。凭据变更需重启 bridge。

## ThingsPanel 配置和安装

1. 操作员为一个已授权的桩部署独立的私有 bridge；该 bridge 的凭据文件只配置这一台桩。快照令牌是全 bridge 权限而非逐桩授权，禁止与其他租户共用。插件仅接受完整快照恰好一台且标识和协议都匹配；额外或错误桩使整次采集失败，不只过滤其数据。快照无法证明尚未启动的额外配置，故专属 bridge 的凭据文件是部署前提。
2. 通过官方安装器的受控运行时配置以下必填参数，不使用默认密码，不输入真实凭据至脚本或日志。私有地址必须是字面 IP 和明确端口（RFC1918 或 ULA），不接受 DNS、代理、重定向、公开 IP、路径、查询、用户名密码或回环地址。HTTPS 使用正常证书验证。托管 SDK 身份由平台注入。

| 参数 | 含义 |
|---|---|
| OCPP_OWNER_TENANT_ID | 唯一授权 ThingsPanel 租户 |
| OCPP_OWNER_REFERENCE_SECRET | 管理员生成 32 字节随机引用（64 位小写 hex，作为 secret）；与 bridge 令牌不同 |
| OCPP_OWNER_SOURCE_ID | 专属 bridge 的稳定来源 ID |
| OCPP_OWNER_STATION_ID | 唯一获准桩身份（secret） |
| OCPP_OWNER_PROTOCOL | 精确协议 ocpp1.6、ocpp2.0.1 或 ocpp2.1 |
| OCPP_OWNER_BRIDGE_ORIGIN | 私有字面 IP/port origin（secret） |
| OCPP_OWNER_BRIDGE_TOKEN | 独立 bridge 的快照 bearer（secret） |

3. 租户接入点 voucher 只包含 owner_reference 和 own_device_authorized（true）。不允许填写 bridge URL、快照令牌、其他桩或额外字段。SDK 列表与桥接快照读取均重新核验授权；回调不访问 bridge、不修改授权，仅用于通知后台刷新缓存。发现仅返回通用名称和稳定 opaque remote_id/device_number，不泄露桩身份、地址或令牌。绑定后仅对真实当前租户、access、opaque identity 和设备凭据均一致的活动设备采集；失效或异常清除缓存，不继续使用旧授权。解绑后旧接入点不再被主动发现；需要重新绑定时使用新的已授权接入点。
4. 旧版 bridge_url/api_token/source_id voucher 不兼容 2.0.0。迁移前停止旧插件、核验原桥接服务是否只有一个明确授权站点、轮换独立快照令牌、配置专属 owner runtime secret，并通过正常 owner API 新建/绑定接入点。旧 voucher 中的令牌可能曾进入存储/日志，不要复用。稳定外部编号由来源 ID 与桩身份派生；新协议配置 remote_id 使用同一 opaque 编号，而非旧明文桩身份。不能直接修改数据库制造绑定。

插件使用 9001 端口；bridge 独立部署，默认 9220。现有 bridge/replay CLI 和离线通用协议模拟器不变，不会自动变更桩的 CSMS 或重配置设备。示例目录镜像及全零 image_id 是打包占位，不可直接安装。使用真实签名目录与对应架构归档。OCPP 1.6J 已在 stock ThingsPanel 1.4.10 完成合成设备授权、绑定、遥测和撤权验收；OCPP 2.0.1/2.1 的四类消息通过本地 WebSocket 与专属 Schema 回归验证，尚不等同相同范围的平台生命周期验收。无厂商真机和 OCA 认证声明。

## 遥测字段和时间语义

每台桩包括：`ocpp_version`、`connected`、`last_seen`、`age_seconds`、`vendor`、`model`、`serial_number`、`firmware_version`。`last_seen` 是 bridge 接受该桩有效 CALL 的服务端时间，电表和状态字段保留桩提供的原始时间。`age_seconds` 只表示会话最近消息年龄，不能代替各测点时间。

状态示例：1.6 为 `connector/1/status`、`connector/1/error_code`；2.x 为 `evse/1/connector/2/status`。每项有 `status_timestamp`。

电表示例：

```text
connector/1/meter/Energy.Active.Import.Register/all/Outlet/Sample.Periodic/Wh/value = 1250
connector/1/meter/Energy.Active.Import.Register/all/Outlet/Sample.Periodic/Wh/unit = Wh
connector/1/meter/Energy.Active.Import.Register/all/Outlet/Sample.Periodic/Wh/timestamp = 2026-12-26T01:01:00Z
```

2.x 前缀变为 `evse/1/meter/`。后续各段依次为 measurand、phase、location、context、unit；保留这些维度以免相位或采样上下文互相覆盖，单段特殊字符做 URL 转义。缺省为 Energy.Active.Import.Register / all / Outlet / Sample.Periodic / Wh。kWh→Wh、kW→W、kvarh→varh、kvar→var、kVA→VA、kVAh→VAh；2.x 先乘 10 的 multiplier 次方，再进行单位换算。其他单位保留，不猜测。遥测使用 float64，不能用于法定计费。模型属性标识应填写这些完整字段名；OCPP 1.6J 的所选属性已完成 stock 1.4.10 当前值/历史值读回验证；其他点位按实际协议和平台模型配置核对。

同一个维度只保留时间最新的一条，批次内乱序和跨 CALL 延迟均不会回滚值。无效数值、溢出、非法 ID、非法日期、版本错误字段、缺失必需字段会被拒绝，整条 CALL 不写入缓存。1.6 的 SignedData 不作明文数字解析，返回 PropertyConstraintViolation；2.x 带 signedMeterValue 的数字仍可监测，但不验证签名，不能作计费证明。

断线保留最后数据供桥接快照诊断，并标 `connected=false`；runtime 仅上报离线状态 0，不再重复发布缓存测量。在线状态与测量分别上报；每个绑定设备的测量维度按原始采样时间戳仅发送更新的记录，心跳或重连不会把同一旧测量写入新历史。去重水位保存在进程内，解绑或进程重启后不保留；首次选取的读数可能是缓存中的历史样本，其原时间戳仍保留。WebSocket 未察觉的静默断连最长约为 max(3×heartbeat,60) 秒。重新 Boot 时清空上一会话测点，避免旧版本和旧读数混用。进程重启清空内存缓存，桩重新 Boot 后恢复发现；无历史数据库、重放队列或磁盘持久化。

## 验证和限制

```sh
GOMAXPROCS=1 go test -p 1 ./...
GOMAXPROCS=1 go test -race -p 1 ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /dev/null .
```

自动测试走真实本地 WebSocket 服务，再调用 Discover/Collect，覆盖三版本全部四类报文、版本专属 Schema、缩放、多相、默认值、乱序、稳定 ID、断线、重复 CALL、身份认证、无协商协议、错误帧、未启动 Boot、未知 action、数值/日期/字段错误、桥接快照异常与取消。

单帧最多 1 MiB；最多 1024 个配置桩、每桩 4096 个遥测字段；快照客户端最多接收 8 MiB；单连接最近 128 个请求 ID 缓存用于重复请求回执，跨连接不持久化去重。只读接口 10 秒超时、拒绝重定向，快照生成时间与插件时钟差不得超过 30 秒；两进程应同步系统时间。

OCPP 1.6J 实际 stock ThingsPanel 1.4.10 隔离合成验收通过：所有者授权/发现/绑定、当前历史在线、断线和重连不重复写入旧样本、新采样时间更新、拒绝其他租户访问、解绑/撤权和正常停用。详见 [验收与迁移指南](docs/INSTALL-MIGRATE-2.0.0.md)。实际桩互通、现场 TLS/代理、其他协议版 stock 生命周期、长期压力以及现场兼容性需另行核实。依赖及许可见 [DEPENDENCIES.md](DEPENDENCIES.md)。

## 开发环境模拟器

本目录提供 `cmd/labsim/` Go 通用模拟器，包含同一生产 OCPP bridge 与三种协议的合成桩。通用多桩示例仅用于离线协议回归，不满足专属单桩 owner gate，不应作为实际安装配置。平台验收使用单桩专属 bridge 与管理员设置的私有字面 IP，具体证据见安装迁移指南。

## Source and validation scope

This is an independent source repository. It includes implementation code and development test fixtures; it does not include platform acceptance records, device/tenant data, deployed services, release binaries or signed installation artifacts. Isolated stock ThingsPanel 1.4.10 synthetic OCPP 1.6J acceptance is recorded in the migration guide. Physical hardware, other OCPP version stock lifecycle, production deployment and signed-package acceptance are distinct. See [source provenance](PROVENANCE.md).

## License

The ThingsPanel-owned code and build files explicitly listed in [LICENSE_SCOPE.json](LICENSE_SCOPE.json) use [Apache-2.0](LICENSE). Third-party libraries, schemas, models, generated bindings and their copyright/NOTICE files retain their original licenses; see [LICENSE_SCOPE.md](LICENSE_SCOPE.md) and third_party/. No third-party ownership is inferred from repository hosting.

The official SDK repository's affirmative [Apache-2.0 grant](https://github.com/ThingsPanel/device-connector-sdk-go/blob/b9d144ebf337200717dd606f10512f69ebc5607b/LICENSE_SCOPE.md) expressly covers v1.1.0 source fa39f24ea7bdcbe781029ec515713e7804250134; exact grant LICENSE and LICENSE_SCOPE copies accompany distribution. The pinned v1.1.0 module archive did not contain a LICENSE file. This repository does not rewrite that tag/archive or claim the historic archive contained a file it did not contain. See the [official SDK repository](https://github.com/ThingsPanel/device-connector-sdk-go). Paid support or hosted services do not change the source license.

The runtime package includes the root license and scope, complete dependency materials, the original unmodified OCA schemas and their independent CC BY-ND 4.0 legal code and distributor MIT notice, and the builder Go release's license/patent material under `/licenses`. No third-party material is relicensed.
