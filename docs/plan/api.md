# 前后端接口契约（Wails 绑定 + 事件）

> 状态：P0 联调契约，已按确认方案开始实施。**后端实现以本文件为接口规范**；如需变更，先在本文件改，再改代码。P0 实现范围及服务全名见 `P0.md`。
> 前端不直连 Clash API，不接触密钥；所有数据经 Go 侧。

## 1. 约定

- 绑定：Wails v3 服务结构体的导出方法，`ctx context.Context` 为首参，返回 `(T, error)`。
- 错误：`error` 的字符串直接展示给用户，必须是中文且不含内部路径/密钥。
- 命名：方法 `PascalCase`，领域前缀由结构体承担（如 `Nodes.List()`）。
- 时间：`int64` Unix 毫秒。速率：字节/秒（`int64`）。总量：字节（`int64`，JS 侧按 number 处理，超过 2^53 不现实）。
- 列表分页：连接与日志用「快照 + 差量」，不分页；节点/订阅/规则全量返回（量级 < 10k）。

## 2. 类型

```ts
type CoreStatus = 'stopped' | 'starting' | 'running' | 'error'
type Mode = 'rule' | 'global' | 'direct'
type Action = 'direct' | 'block' | 'proxy'
type LatencyStatus = 'idle' | 'testing' | 'ok' | 'timeout'

interface CoreState {
  status: CoreStatus
  mode: Mode
  uptimeMs: number
  memoryBytes: number
  version: string          // Ferry 版本
  coreVersion: string      // sing-box 版本
  serviceMode: boolean     // 是否由系统服务承载内核
  error?: string
}

interface Traffic {                  // 1 Hz
  up: number; down: number           // 当前速率 B/s
  activeConns: number
  totalUp: number; totalDown: number
  memoryBytes: number
  /** 最近 60 秒速率，定长 60，索引 0 为最旧 */
  upHistory: number[]; downHistory: number[]
}

interface Node {
  id: string; tag: string; name: string; groupId: string
  type: string                       // ss | vmess | vless | trojan | hysteria2 | tuic ...
  server: string; port: number       // server 仅用于展示
  region?: string                    // 从节点名解析出的地区，可空
  latencyMs: number                  // -1 表示未测
  latencyStatus: LatencyStatus
  selected: boolean                  // 所属分组当前选中项
  favorite: boolean
}

interface Group {
  id: string; name: string; type: 'select' | 'urltest'
  members: string[]                  // nodeId 或子分组 id
  selected?: string                  // select 专用
  testUrl: string; intervalMin: number
}

interface Subscription {
  id: string; name: string
  urlMasked: string                  // 形如 https://example.com/api/****
  nodeCount: number; groupCount: number
  usedBytes: number; totalBytes: number   // totalBytes 为 0 表示未知
  expiresAt: number                       // 0 表示未知
  lastUpdatedAt: number
  intervalHours: number; autoUpdate: boolean
  userAgent: string
  status: 'ok' | 'updating' | 'error'
  error?: string
  skipped?: { line: number; reason: string }[] // 仅导入结果；line=0 表示与已有节点重复
  warnings?: string[]                // 例如 HTTP 订阅未加密警告
}

interface Rule {
  id: string; name: string; enabled: boolean
  apps: string[]                     // 'chrome.exe' | 'C:\..\chrome.exe' | '*\Games\*.exe' | '@group:games'
  hosts: string[]                    // 'example.com' | '*.x.com' | '10.0.0.1-10.0.0.99' | 'geosite:cn'
  ports: string[]                    // '443' | '8000-9000'
  network: 'any' | 'tcp' | 'udp'
  action: Action
  targetId?: string                  // action=proxy 时的分组或节点 id
  resolveBefore: boolean             // 默认 true
  pinned?: boolean                   // 首条/末条固定规则不可删改
}

interface Connection {
  id: string
  process: string                    // 展示名，如 chrome.exe；未知时为 ''
  processPath: string
  host: string; port: number
  ruleName: string; ruleId?: string
  action: Action
  outboundTag: string                // 'DIRECT' | 'REJECT' | 节点 tag
  chain: string[]                    // 多级代理链，空即为单跳
  up: number; down: number
  startAt: number
}

interface LogEntry { seq: number; time: number; level: 'trace'|'debug'|'info'|'warn'|'error'|'fatal'; message: string }

interface ServiceStatus { installed: boolean; running: boolean; startType: 'auto'|'manual'|'disabled'; version: string }
interface TunStatus { enabled: boolean; running: boolean; stack: 'mixed'|'system'|'gvisor'; strictRoute: boolean; excludes: string[]; error?: string }
interface SysProxyStatus { enabled: boolean; address: string; bypass: string[] }
interface InboundStatus { mixedPort: number; allowLan: boolean }
```

## 3. 方法

### 3.1 Core（内核生命周期）
| 方法 | 说明 |
|---|---|
| `Status() CoreState` | 当前状态快照 |
| `Start() error` / `Stop() error` / `Restart() error` | 幂等 |
| `SetMode(m Mode) error` | 走 Clash API，不重启内核 |
| `SelectNode(groupId, nodeId string) error` | 同上 |
| `LatencyTest(nodeIds []string) (map[string]int, error)` | 触发测速；结果也通过 `nodes:latency` 事件推送 |
| `Snapshot() (Traffic, error)` | 首屏用，避免等第一次推送 |

### 3.2 Nodes / Subscriptions
| 方法 | 说明 |
|---|---|
| `Nodes.List() (NodeList, error)` | `NodeList{ groups: Group[], nodes: Node[] }`，前端自行组树 |
| `Nodes.SetFavorite(nodeId string, on bool) error` | |
| `Subs.List() ([]Subscription, error)` | |
| `Subs.AddFromURL(name, url string, autoUpdate bool) (Subscription, error)` | url 仅在此处出现，落盘前加密 |
| `Subs.AddFromText(name, text string) (Subscription, error)` | 粘贴的 base64/URI 列表 |
| `Subs.AddFromFile(path string) (Subscription, error)` | |
| `Subs.ImportFromQR(imageBase64 string) ([]Subscription, error)` | 剪贴板/文件图片 |
| `Subs.CaptureScreenQR() ([]Subscription, error)` | 需用户先在界面上确认 |
| `Subs.Update(id string) error` / `UpdateAll() error` | 进度用 `subs:progress` 事件 |
| `Subs.Remove(id string)` / `Rename(id, name string)` / `SetAutoUpdate(id string, on bool, hours int)` | |
| `Subs.Export(id string, format 'clash'|'singbox'|'base64'|'uri') (string, error)` | |
| `Subs.ExportNode(nodeId string, format ...) (string, error)` | |
| `Subs.QRSvg(payload string, size int) (string, error)` | 返回 SVG 字符串 |
| `Subs.ShareDeepLink(payload string) ([]DeepLink, error)` | `DeepLink{ scheme, label, url }`，前端用系统浏览器打开 |
| `Subs.LanShareStart() (LanShare, error)` / `LanShareStop() error` / `LanShareStatus() LanShare` | `LanShare{ url, expiresAt, active }`；令牌仅含在 URL，默认 10 分钟/一次成功读取，分享全部节点及分组的 sing-box JSON，不含订阅访问地址 |

服务全名为 `ferry/internal/app.Subs`，已支持 `List`、`AddFromText`、`AddFromURL`、`AddFromURLWithUA`、`AddFromFile`、`Update`、`UpdateAll`、`Rename`、`SetAutoUpdate`、`SetUserAgent`、`Remove`、`Export`、`ExportNode`、`LanShareStart`、`LanShareStartOn`、`LanShareStop`、`LanShareStatus`、`LanShareInterfaces`、`CaptureScreenQR`、`ShareDeepLink`。

- `AddFromText` / `AddFromURL` 接受逐行 URI、Base64 包装的 URI 列表、Clash YAML、sing-box JSON 与 SIP008 文档；支持 VLESS/VMess/Trojan/Shadowsocks（含 SS2022）/Hysteria2（含端口跳跃与 `1.14` 扩展字段）/TUIC/AnyTLS（含会话池参数）/ShadowTLS（v1/v2/v3）/Snell（v4/v6）/WireGuard（含多 Peer）/SOCKS/HTTP 及 TLS/uTLS/Reality/ECH/WS/gRPC/HTTPUpgrade/HTTP/QUIC/Multiplex；支持带 `#订阅名` 片段的订阅链接（发请求前剥离，自动提取为默认订阅名），以及 `Content-Disposition` 文件名、`profile-web-page-url`、`support-url` 与 `announce` 机场元信息解析。安全边界字段严格拒绝，第三方非协议元字段安全忽略或单条跳过。
- `skipped` 仅在导入返回值中包含；`List` 不重复保存完整导入报告。跳过原因不回显链接或凭据；跨订阅重复节点不新增，也不转移原订阅的所有权；同订阅内重名节点自动加序号去重。
- 运行中支持热重载导入、更新、过滤与删除。首订阅仅替换仍标记为开发配置且未被用户资产引用的节点与分组；工坊新建、显式编辑和所需依赖均保留。旧版无来源标记的资产默认保留。`Core.Configure` 才会整体替换开发配置并清除订阅归属。
- 单份订阅原始输入上限 10 MiB，合并后的内核 `RunSpec` 线缆上限为 4 MiB，最多 1024 个节点。失败时保留之前的订阅与配置。
- 订阅、过滤规则与原始节点快照均经 Windows DPAPI 加密持久化保存并支持定时自动更新；手动导入的 `urlMasked` 为空，`autoUpdate=false`，流量配额与到期时间在节点名称未包含用量提示时为未知（0）。

### 3.3 Rules
| 方法 | 说明 |
|---|---|
| `Rules.List() ([]Rule, error)` | 含固定首末条 |
| `Rules.Save(r Rule) (Rule, error)` | id 为空即新建 |
| `Rules.SaveMany(rules []Rule) error` | 导入用：整批新建为一个事务，只应用一次；任一条无效则全部不写；传入的 id 不沿用 |
| `Rules.Remove(id string) error` | |
| `Rules.Reorder(ids []string) error` | 全量顺序 |
| `Rules.SetEnabled(id string, on bool) error` | |
| `Rules.Test(app, host string, port int, network string) (TestResult, error)` | `TestResult{ matchedRuleId, matchedRuleName, action, outboundTag, chain, stage }` |
| `Rules.CreateFromConnection(connId string) (Rule, error)` | 返回未保存的预填规则 |
| `Rules.Import(kind 'clash'|'singbox'|'ppx', content string) (ImportPreview, error)` | `ImportPreview{ rules []Rule, warnings []string }` |
| `Rules.Apply(ids []string) error` | 按完整 ID 列表重新应用；当前 Save/Remove/Reorder/SetEnabled 已事务保存并立即应用，失败恢复原配置 |
| `RuleSets.List(refresh bool) ([]RuleSet, error)` | `RuleSet{ id, name, url, updatedAt, sizeBytes, status }` |
| `RuleSets.Update(ids []string) error` | |
| `AppGroups.List() ([]AppGroup, error)` / `Save(g AppGroup) (AppGroup,error)` / `Remove(id string) error` | `AppGroup{ id, name, apps []string }`，空 ID 新建并返回生成 ID；引用 `@group:id`；保存事务应用，引用中的组不可删除 |

### 3.4 Connections / Logs
| 方法 | 说明 |
|---|---|
| `Connections.Pause(on bool) error` | 暂停推送 |
| `Connections.Close(id string) error` / `CloseAll() error` | |
| `Connections.Snapshot() ([]Connection, error)` | 兼容 v1 的只读快照。调用不创建流，也不改变差量基线。 |
| `Window.SetViewDemand(d ViewDemand) error` | 能力 `telemetry.stream.v2`。参数为 `{lease, revision, page, connsActive, logsActive}`。同一文档只接受递增的需求版本，相同版本及内容可幂等重试。 |
| `Connections.OpenStream(lease string, revision uint64) (StreamBaseline, error)` | 接收端先订阅事件、提交页面需求，再打开连接流。返回 `{lease, revision, epoch, seq: 0, items: [{slot, ...Connection}]}`。空基线的 `items: []` 同样替换整表。 |
| `Connections.AckStream(cursor StreamCursor) error` | 游标为 `{lease, revision, epoch, seq}`。安装基线后确认序号 0，随后逐帧确认。同一时间最多保留一帧待确认数据。 |
| `Logs.SetLevel(l string) error` | |
| `Logs.Pause(on bool) error` | |
| `Logs.Snapshot(limit int) ([]LogEntry, error)` | 返回最近 1–5,000 条，含 GUI 日志。首个内核分页确定来源、最早序号与本次上界，每页最多 200 条。暂停时仍可查询。 |
| `Logs.Export(path string) error` | 经界面确认后按相同上界生成 JSONL，完整写入后发布到尚不存在的文件。读取中换源、范围被覆盖或写入失败时返回错误。收到覆盖提示后可重新读取当前保留的记录。 |

文档租约由桌面主窗口在导航时签发。切页、暂停或恢复会重新提交需求。接收端丢弃旧租约、旧版本和旧流的事件，遇到序号缺口重新打开流。后端重发同一未确认帧时，接收端再次确认该序号。关闭连接的 RPC 继续使用原始连接 ID。

日志内核端点 `POST /v1/logs/page` 接受 `{source?, after, through?, limit}`，返回 `{source, oldest, high, entries}`。后续页带回首次读取的来源和上界。进程替换或服务切换时，路由器用同一偏移转换行序号和上下界。从服务切回原进程仍会检查覆盖缺口。日志页恢复可见或结束暂停时补读快照，按 GUI 显示序号合并本地记录和内核记录。

### 3.5 Settings / System
| 方法 | 说明 |
|---|---|
| `Settings.Get() (Settings, error)` / `Settings.Set(s Settings) error` | 见下 |
| `Settings.SetTheme(theme string) error` / `Settings.SetLanguage(lang string) error` | 独立持久化偏好，前端串行确认并保留设置页草稿。保存失败会提示并恢复已确认偏好。 |
| `System.SetSysProxy(on bool) error` | WinINet；退出时恢复原值 |
| `System.SetTun(on bool) error` | 失败返回可读原因 |
| `System.ServiceStatus() (ServiceStatus, error)` / `System.InstallService() error` / `System.UninstallService() error` / `System.RepairService() error` | 需提权时由主进程触发一次 UAC |
| `System.TestInbound() (int, error)` | 探测混合端口是否可用 |
| `System.OpenConfigDir() error` / `System.OpenLogDir() error` | |
| `System.ExportDiagnostics(path string) error` | 自动脱敏订阅 URL、密钥、内网 IP |
| `System.ExportBackup(path string) error` / `RestoreBackup(path string) error` | Windows 当前账户 DPAPI 加密备份；导出不覆盖既有文件，恢复事务应用；跨账户不支持 |
| `System.CheckUpdate(channel 'stable'|'beta') (UpdateInfo, error)` / `System.ApplyUpdate() error` | |
| `Window.SetLightweight(on bool) error` | 轻量模式：隐藏时销毁 WebView |
| `Update.GetState() (UpdateState, error)` | `UpdateState{ phase, version, progress, error }` |

```ts
interface Settings {
  autoStart: boolean
  autoStartCore?: boolean
  startMinimized: boolean
  lightweight: boolean
  language: 'zh-CN' | 'en-US'
  theme: 'system' | 'dark' | 'light'
  mixedPort: number
  allowLan: boolean
  sysProxyOnStart: boolean
  tun: { stack: 'mixed'|'system'|'gvisor'; strictRoute: boolean; excludes: string[]; mtu: number; fakeIp: boolean }
  dns: { remote: string; direct: string; strategy: string }
  ruleSetAutoUpdate: boolean
  subscriptionUA: string
  subscriptionUpdateHours: number
  logLevel: 'debug'|'info'|'warn'|'error'
  updateChannel: 'stable'|'beta'|'alpha'
  clashApiMode: 'random'    // 固定为随机端口 + 随机密钥
}
```

## 4. 事件（Go → 前端）

| 事件名 | 负载 | 频率 |
|---|---|---|
| `core:state` | `CoreState` | 状态变化时 |
| `traffic` | `Traffic` | 概览有流量时聚焦 1 Hz、可见失焦 0.5 Hz，重新聚焦立即刷新。空闲时降频，其余页使用精简摘要。最小化与托盘状态停止周期推送。 |
| `connections:snapshot` | `{ items?, delta?, added, updated, removed }` | v1 兼容事件 |
| `connections:frame` | `{lease, revision, epoch, seq, sampleMs, upsert?, counters?, removed?, settled?}` | v2 活跃连接页。元数据变更按槽位更新，计数为绝对值三元组 `[slot, up, down]`，删除项为槽位。槽位在本流内不复用。 |
| `telemetry:resume` | 当前文档的租约字符串 | 原生窗口恢复可见时提示重发需求 |
| `logs:entry` | `LogEntry[]` | 批量，最多 20 条/次 |
| `nodes:latency` | `{ [nodeId]: { latencyMs: number; status: LatencyStatus } }` | 测速过程中 |
| `subs:progress` | `{ id: string; phase: 'fetch'|'parse'|'apply'|'done'|'error'; error?: string }` | 更新订阅时 |
| `rules:applied` | `{ version: number }` | 规则生效后（前端据此刷新） |
| `update:state` | `UpdateState` | 更新流程中 |

前端通过 Wails v3 events API 订阅。速率按后端采样间隔 `sampleMs` 计算。确认连接静止后发送一次 `settled: true`，确认该帧后停发空闲连接事件。

## 5. 生命周期与边界

1. 前端启动：调 `Status()` + `Snapshot()` 渲染首屏，再订阅事件。
2. 窗口关闭后进入托盘。轻量模式销毁 WebView；任务栏最小化保留窗口，恢复时校验真实前台状态。窗口生命周期与内核自愈分别运行。
3. 退出应用：停内核 → 恢复系统代理 → 停托盘。
4. 内核崩溃：后端自动重启（最多 3 次/5 分钟），每次通过 `core:state` 的 `error` 告知原因。
5. 前端严禁：直接 HTTP 调 Clash API、读订阅 URL 明文、访问 `C:\ProgramData\Ferry` 路径——这些都由 Go 侧封装。

## 6. 2026-11-13 规则接口实现范围

- Wails 服务名 `ferry/internal/app.Rules`，已注册 List/Save/Remove/Reorder/SetEnabled/Apply/Test/Import/CreateFromConnection。`System.Capabilities()` 增加 `rules`；前端接线尚未验收。
- 固定规则 ID：`builtin-lan`、`builtin-default`，只能位于首末且不可编辑、禁用、删除；旧空规则配置自动补齐。
- `Rule.TargetID="proxy"` 优先命中实际同名分组；没有同名分组时指向首个分组/合成默认组。内建默认规则始终指首个分组。
- `Rules.Test` 使用独立内核中的 sing-box 匹配器，测试规则模式，不发送网络请求。`stage="matched"` 为确定命中；`stage="dns-required"` 表示候选规则还需真实 DNS 地址，action/outboundTag 为空，不能渲染为确定命中。
- 默认局域网规则匹配已有 IP，不主动为全部域名做 DNS；用户 IP 规则可用 resolveBefore 请求解析。`*.example.com` 只匹配子域名，Clash DOMAIN-SUFFIX 导入同时保留根域名和子域名。
- Import 仅返回预览，不写入；不兼容字段整条跳过并附 warnings。Clash JSON/YAML/文本、sing-box 简单规则、Proxifier PPX RuleList 的受限子集可用；2026-11-14增加固定目录的Clash GEOIP/GEOSITE，复杂 logical/代理链等暂不支持。Ferry 应用分组可用，组内不允许再引用组；每规则展开最多1024应用、全配置最多16384。
- Save/Remove/Reorder/SetEnabled 完成后发送 `rules:applied`。重建失败或持久化失败会恢复旧配置与旧选中节点；无法确认内核状态时拒绝提交。

## 7. 2026-11-14 规则集接口

- `RuleSets.List(ctx, refresh bool)` 返回 `[{id,name,url,updatedAt,sizeBytes,status}]`，始终重新检查本地缓存，refresh不触发网络下载。
- `RuleSets.Update(ctx, ids []string)` 显式按固定目录下载；id仅限 `geosite-cn/geosite-non-cn/geoip-cn/geoip-private`，一批1–4项，无重复。失败保留旧缓存；每项原子更新，不承诺整批同时提交。
- 状态：missing/ready/updating/error/invalid；error且sizeBytes>0可能仍有可用旧缓存。
- 缓存更新不修改已运行内核，用户重启/重新应用规则后加载。规则测试使用当前校验后的本地缓存，可能反映比运行实例更新的快照。
- `System.Capabilities` 新增 `rulesets`（历史记录：`system.service`、`system.tun`、`update.online` 等已在 §8–§9 陆续上线）。

## 8. 2026-11-27 收尾接口补充

- `Subs.CaptureScreenQR(ctx)`：截取当前虚拟桌面并解码二维码（订阅 URL 返回来源确认提示，不自动拉取）；能力名 `qr.screen`。
- `Subs.ShareDeepLink(ctx, payload)` 与 `System.ParseDeepLink(ctx, raw)`：生成与解析 `ferry://`、`clash://`、`sing-box://` 深链；单实例转发触发 `deeplink:received` 事件（`DeepLinkPreview`），前端必须先向用户展示来源域名并确认；能力名 `deeplink`。
- `System.ServiceStatus(ctx)` / `System.TunStatus(ctx)` / `System.InstallService(ctx)` / `System.UninstallService(ctx)` / `System.RepairService(ctx)` / `System.SetTun(ctx, on)`：采用 Clash Verge Rev 风格的一次性 UAC（`ShellExecuteExW("runas")`）安装 `FerryCore` 服务，并以 ProgramData 管理员保护目录 + 二进制 SHA-256 + 256 位随机密钥 + 用户 SID/PID 双向管道校验替代强制 SPKI；桌面端公布 `system.service`、`system.tun`。
- `System.TestInbound(ctx)`、`System.OpenConfigDir(ctx)`、`System.OpenLogDir(ctx)` 与 `Window.SetLightweight(ctx, on)`：本地入站探测、目录打开与轻量模式；能力名 `system.tools`、`settings.automation`。
- `Update.GetState(ctx)`、`System.CheckUpdate(ctx, channel)`、`System.ApplyUpdate(ctx)`、`System.InstallUpdate(ctx)` 与 `update:state` 事件：封装 ed25519 验签与原子暂存安装；未配置生产公钥/地址时返回未配置提示，仅配置生产源时公布 `update.online`。
- `Settings.SetLanguage(ctx, lang)`：独立即时持久化界面语言并同步更新托盘菜单，无需停核。

## 9. 2026-12-01 高阶自定义玩法与稳定底座接口补充

- `Core.LatencyTestWithMode(ctx, ids, mode)`：支持 `http`（经内核 204 测速）与 `tcp`（直连并发 TCP 握手 RTT，停核可用）。
- `ipc.State.restartCount` 在首次启动时明确返回 0，后续每次成功挂载替代实例时递增。`coreInstanceId` 标识当前正在运行的实例，每次成功挂载生成新值。安装时授权的 GUI 可用 `--ferry-service-diagnostic-v1` 通过已认证的服务管道读取 `servicePid`、`coreInstanceId` 和 `restartCount`，供 `verify-machine.ps1 -CheckTunIdle` 比较两次读数。
- 已认证的服务生命周期接口用 `coreInstanceId` 指定实例。`POST /v1/start-instance` 返回已确认身份；`POST /v1/stop` 拒绝空或不匹配的身份，只有已确认目标停止才释放所有权。通信中断返回未确认，可重试。用户态子进程继续支持原先的启停协议。`ipc.State.tunEnabled`、`mixedPort` 用于记录当前实际运行状态，`CurrentSelections` 读取已生效的手动分组选择。
- 服务维护在 UAC 授权、保护目录暂存完成后才停用原运行态。事务启动使用 `/v1/reserve-start`、`/v1/start-if-idle/{claim}` 和 `/v1/cancel-start`：独占凭据将启动及其撤销绑定到同一请求，回执丢失后重试不会停止后来出现的实例。候选 GUI 通过同一实例锁和已验证服务接管后才确认交接。失败时恢复已确认的原模式及选择；仅在原代理由 Ferry 持有并且原配置仍匹配时恢复代理。助手超时或身份不明确时报告结果未知，保持安全状态直到重新核实。
- `Nodes.Get(ctx, id)` / `Nodes.SaveNode(ctx, NodeInput)` / `Nodes.CloneNode(ctx, id, newTag, detour)` / `Nodes.RemoveNode(ctx, id)` / `Nodes.SetAlias(ctx, id, alias)`：单节点工坊，出站 JSON 强制经 `policy.SanitizeOutbound` 净化；自定义别名在订阅更新时按原 `Tag` 自动继承。
- `Nodes.PruneTimedOut(ctx)`：批量清理最近测速超时的未引用节点，返回 `{ removed, skipped }`。
- `Nodes.InspectExit(ctx, nodeID)`（IPC `POST /v1/nodes/exit`）：直接经目标节点的 `sing-box` 出站 `DialContext` 探测真实落地出口 IP、国家地区、ASN 与运营商，不打断当前上网连接。
- `Group` 扩展：`type` 支持 `select | urltest | fallback`（真·有序故障转移，底层编译为 `selector` + `ferry-core` 有序健康探针控制器，支持 `stickyFallback` 切换“主节点恢复自动回切”与“强粘性保持直至当前节点断连”），新增 `tolerance`、`interruptExist`、`stickyFallback`、`matchRegex`、`excludeRegex`、`sourceSubIds` 动态正则策略组字段。
- `Subs.SetFilter(ctx, id, SubFilter)` 从原始订阅生成有效配置。版本 2 单独保存隐藏的组成员顺序、目标及选择。隐藏必需前置的节点不可运行；失去代理目标的规则与强制入站阻断；手选阻断或替换目标的操作在清除过滤后继续生效。旧 v1 会话与备份可读取，缺失于旧文件的引用无法重建。首次覆盖 v1 主状态前会在同目录保留 DPAPI 副本 `state.pre-v2.dat`；已有不同版本的副本时使用内容摘要后缀。无法存档时保留原文件。
- `Rule.Action` 新增 `direct_fragment`：编译为 `sing-box` 原生直连 + `tls_fragment: true` + `tls_record_fragment: true`，并自动前置同条件 `UDP 443 -> reject`（屏蔽 QUIC 秒回退 TCP）与 `__dns_remote` 干净解析规则。
- `Subscription` 扩展（`v0.6.0`）：新增 `webPageUrl`、`supportUrl`（经公网 HTTP/HTTPS 安全校验）与 `announce`（支持 `base64:` 解码），支持从 `Content-Disposition` 提取默认订阅名。
- `DNS.Hosts`（`HostEntry{ domain, ips }[]`）：编译为前置 `type: "hosts"` (`__dns_hosts`) 静态映射表；`SettingsValue.GitHubMirror` 配置可选的公网 HTTPS GitHub 加速镜像前缀（经 `POST /v1/rulesets/mirror` 同步至内核规则集管理器并受 SSRF 校验）。
- `Rules.ExportPack(ctx, name, desc)` / `Rules.PreviewPack(ctx, content)` / `Rules.ImportPack(ctx, content, mode)`：无凭据 `.ferry-pack.json`（`ferry-pack-v1`）配置包导出、校验预览与前置/后置/替换导入。
- `Rules.PreviewPackExport()` 返回 `{revision, ruleSets:[{id,routeRules,dnsRules}], probeGroups:[id]}`。只有含查询串或片段的规则集和动态策略组测速地址出现在此清单，预览与错误不返回原 URL。计数包括未启用的规则。
- `Rules.ExportPackWithOptions(name, description, {revision, ruleSetURLs})` 接受预览返回的版本，以及每个风险规则集 ID 的决定。空字符串表示排除该规则集及所有引用它的整条路由或 DNS 规则，非空值须为无查询串和片段的公网 HTTPS `.srs` 替代地址。风险组测速地址回到默认值。版本不匹配须重新预览。输出仍为 `ferry-pack-v1`，导出不改当前配置。普通配置继续支持原 `ExportPack`，遇到私有链接时要求预览；既有带查询串的私人包仍可在本机导入。

## 9. 2026-11-28 v0.3.0 与 v0.4.0 接口扩展

### 9.1 v0.3.0（自定义规则集、分流 DNS、连接命中溯源与懒人预设）
- `RuleSets.Presets(ctx)` / `RuleSets.Save(ctx, rs)` / `RuleSets.Remove(ctx, id)`：管理自定义远程 HTTPS `.srs` 规则集（`ruleset:<id>`），支持按条目独立配置自动刷新间隔与社区预设。
- `Settings.dns.servers` / `Settings.dns.rules`：支持自定义/内网 DNS 服务器与域名/规则集分流 DNS 规则。
- `Rules.DefaultLazyPreset(ctx)` / `Rules.ApplyLazyPreset(ctx, opts)` 与 `AppGroups.AddApp(ctx, groupId, app)`：一键应用懒人分流预设、从实时连接快速追加应用到分组。
- `Connection.network` / `Connection.ruleId` / `Connection.ruleDetail` / `Connection.inbound`：提供实时连接规则命中溯源与入站来源标识；概览页「本次会话下载」仅统计经代理出站的流量。

### 9.2 v0.4.0（链式代理、多入站端口、TUN 自愈、网络场景与跨机加密备份）
- **出站链式代理（`nodes.detour`）**：
  - `Node` 新增可选字段 `detour?: string`、`detourName?: string`。
  - `Nodes.SetDetour(ctx, nodeId, detourId string) error`：设置或清除节点前置中转代理（节点 ID 或策略组 ID），严格禁止指向 `direct`/`block`/自身，后端执行有向图环检测（含节点→策略组→节点间接环）与最大 4 跳校验，并在运行中原子热重建内核。
  - Clash YAML（`dialer-proxy`）与 sing-box JSON（`detour`，含 WireGuard endpoint）导入导出均支持双向映射；目标缺失或成环时记录清晰跳过原因而不静默丢弃。
- **多入站端口绑定（`inbounds.extra`）**：
  - `Settings` 新增 `extraInbounds: PortBinding[]`（上限 16 条，字段 `id, name, port, allowLan, target, enabled`，端口 `1024–65535`，禁止与主 `mixedPort` 或其他已启用绑定重复）。
  - 编译为独立 `mixed` inbound（tag `in-bind-<id>`），并在 `hijack-dns` 之后、常规分流规则之前插入 `inbound -> outbound` 规则；`CompiledRuleMeta` 与连接溯源同步展示来源入站与规则名。
- **TUN 复杂网络自愈与排除预设（`tun.selfheal`）**：
  - `System.DetectVirtualAdapters(ctx) ([]VirtualAdapter, error)`：纯 Go 零 CGO 只读枚举 Windows 活跃虚拟网卡（WSL / Hyper-V / Docker / Tailscale / ZeroTier 等）实际 CIDR，供设置页勾选加入 `tun.excludes`。
  - `System.TunExcludePresets(ctx) ([]ExcludePreset, error)`：返回局域网与保留网段、Docker Desktop 等分类预设。
  - 后台基于 `WM_POWERBROADCAST`（休眠唤醒）与 `NotifyIpInterfaceChange`/`NotifyRouteChange2`（网卡/路由变更）执行 2.5s 防抖 + 15s 冷却 + 连续 3 次失败 5 分钟退避的受控 TUN 恢复，并在遥测日志记录触发原因与恢复耗时。
- **按网络环境自动切换场景（`scenes.auto`）**：
  - `Settings` 新增 `autoSceneEnabled: boolean` 与 `scenes: NetworkScene[]`（按顺序匹配 Wi-Fi SSID / 活跃默认路由子网 CIDR / 默认网关，支持默认兜底场景，可覆盖 `proxyMode`、`primaryOutbound`、`toggleRuleSetIds`、`enableIntranetDns`）。
  - Wails 服务 `ferry/internal/app.Scenes` 提供 `Status()`、`SetPaused(paused)`、`EvaluateNow()`、`CurrentNetwork()`。状态中的 `network` 记录最近观察到的网络，`activeSceneId` 记录成功应用的场景。模式、首选节点、系统代理和持久化都成功后才推送新的活动场景。失败时恢复先前的运行状态，同一网络的下一次评估可以重试。暂被过滤的首选出站保留在场景声明中，节点恢复可用后再应用。
  - 用户手动修改模式/节点/系统代理/TUN 后自动锁定当前网络指纹为手动覆盖，直至网络指纹实质变更。
- **跨机可移植加密备份（`backup.portable`）**：
  - `System.InspectBackup(ctx, path) (BackupInfo, error)`：自动识别 `dpapi`（旧本机格式）与 `portable`（`ferry-portable-v1`）。
  - `System.ExportPortableBackup(ctx, path, passphrase string) error`：使用 Argon2id（`t=3, m=64 MiB, p=4, keyLen=32`）+ AES-256-GCM（随机 16B salt + 12B nonce + 元信息 AAD），口令 >= 8 位，不落盘不打印并清零密钥切片。
  - `System.RestorePortableBackup(ctx, path, passphrase string) error` 自动兼容 DPAPI 与口令加密格式。完整会话明文上限为 8 MiB，内核配置上限为 4 MiB。口令封装上限按明文加 16 字节认证标签后的 Base64 长度再加 64 KiB 计算，DPAPI 封装上限为 8 MiB 加 64 KiB。
  - 两个恢复接口均先校验备份。已有持久化状态时，先将原始内容原子保存为 DPAPI 加密的 `state.pre-restore.dat`，成功后才重新配置内核。全新存储路径和临时会话可直接恢复。
- **导入节点流量用量自动检测与离线切节点**：
  - `Subscription` 新增可选字段 `remainingBytes?: number`；除解析 HTTP `subscription-userinfo` 响应头（兼容大小写与浮点/科学计数法）外，对粘贴/文件/二维码/URL 导入的文本注释（`# subscription-userinfo:`、`STATUS=...`）及节点名称（如 `已用流量：... / 总量：...`、`剩余流量：...`、`套餐到期：...`）自动提取已用流量、总流量、剩余流量与到期时间，并在列表读取时为既有导入记录自动补全。
  - `Core.SelectNode(ctx, groupId, nodeId)` 支持在内核未启动时预先切换并持久化选中节点（`state.dat` `selected` 字段向后兼容），内核启动后自动应用至对应策略组。

## 10. 2026-12-02 `v0.7.0` 隐私防护、AI/开发者专属分流与企业网络共存接口扩展

- **隐私防漏与高级路由选项（`SettingsValue` / `RunSpec`）**：
  - `SettingsValue` 新增 `blockQuic?: boolean`（非局域网流量拦截 `UDP 443` 强制回落 HTTP/2 TCP）、`blockWebRtc?: boolean`（拦截 `UDP 3478/5349/19302` STUN/TURN 泄漏）与 `defaultInterface?: string`（显式绑定物理出口网卡，与 `auto_detect_interface` 互斥，化解企业 VPN 路由环路）。
  - `TunSettings` 新增 `dnsMode?: string`（`"" | "hijack" | "native" | "disabled"`，对应 `sing-box` 原生 `tun.dns_mode`）。
  - `DnsSettings` 新增 `fakeIpFilter?: string[]`（上限 256 条，在 FakeIP 兜底规则前定向由 `__dns_direct` 返回真实 IP）。
  - 进程路由规则与 `AppGroup` 支持目录通配符自动归一（如 `D:\SteamLibrary\` 自动归一化为 `D:\SteamLibrary\*` 并编译为不区分大小写的 `process_path_regex`）。
- **AI & 开发者专属包（`LazyPresetOptions`）**：
  - `CommunityRuleSets()` 扩充 `gemini`（`google-gemini.srs`）、`perplexity`（`perplexity.srs`）、`xai`（`xai.srs`）；`ag-ai-dev` 扩展覆盖 `Cursor.exe`、`Windsurf.exe`、`Antigravity.exe`、`claude.exe`、`codex.exe`、`Code.exe`、`git.exe`、`gh.exe`。
  - `LazyPresetOptions` 新增 `createAiGroup?: boolean`（一键创建排除 HK/CN 的动态正则粘性故障转移组 `g-ai-fixed` 并将 AI 规则定向至此组）与 `enableFakeIpFilter?: boolean`（自动写入推荐 `DefaultFakeIPFilter()` 列表）。
- **系统隐私与 Windows 实用工具（`System` 服务）**：
  - `System.InspectLeaks(ctx) (LeakReport, error)`：并发检测直连与代理 IPv4/IPv6 出口，并审计加密 DNS、TUN 严格路由、QUIC 与 WebRTC 防护状态，返回分级诊断结论（`safe | warn | leak`）。
  - `System.ListUWPApps(ctx) ([]uwp.App, error)` 与 `System.SetUWPLoopback(ctx, sids []string) error`：纯 Go 零 CGO 调用 Windows 原生 `firewallapi.dll`（`NetworkIsolationEnumAppContainers` / `GetAppContainerConfig` / `SetAppContainerConfig`）管理 Microsoft Store / Copilot / Xbox 等 UWP 应用本机回环豁免。
  - `System.PhysicalInterfaces(ctx) ([]LanInterface, error)`：枚举活跃物理网卡供企业 VPN 场景显式绑定 `defaultInterface`。
  - `System.DefaultFakeIPFilter(ctx) ([]string, error)`：返回内置推荐的免 FakeIP 域名列表（微信/QQ/游戏联机、NTP 校时、Windows 连通性检测与内网后缀）。

## 11. 2026-12-02 `v0.8.0` 内核升级、自动 DHCP 内网分流与沙箱化 `xray-core` 桥接辅核

- **内核与 TLS 升级**：升级内嵌 `sing-box` 至稳定版 **`v1.14.7`**；`policy` 开放 `tls.engine`（`"go" | "windows"`）支持 Windows 原生系统 TLS 引擎。
- **可选沙箱化 `xray-core` 桥接辅核（`XHTTP / SplitHTTP` & `VLESS-Encryption`）**：
  - `SettingsValue` / `RunSpec` 新增 `xrayBridge: { enabled, binaryPath, sha256 }`；`Node` 新增 `needsBridge?: "xray"`。
  - `convert` 全面支持 VLESS/VMess/Trojan `XHTTP / SplitHTTP`（URI `type=xhttp|splithttp`、Clash `network: xhttp|splithttp` + `xhttp-opts`）与 `VLESS-Encryption` 导入导出；未启用桥接时混合订阅中的 Xray 节点安全编译为 `block` 不阻塞主核启动。
  - `internal/xraypin` 与 `internal/core/xraybridge` 实施强制常时 SHA-256 锁定、禁止 UNC/相对路径/符号链接、配置与每次随机生成的 24 字节 SOCKS5 账号密码仅通过 `stdin` 管道传入（不写盘）、仅监听 `127.0.0.1`、并通过 Windows Job Object（`KILL_ON_JOB_CLOSE` + `ACTIVE_PROCESS=1` 禁止派生子进程 + UI 隔离）沙箱托管；`sing-box` 保留全部 TUN/FakeIP/规则分流控制权。
  - `System.InspectXrayBinary(ctx, path) (BinaryInfo, error)`：零执行纯字节流校验本地 `xray.exe` 路径与 SHA-256 供用户核对锁定。
- **自动 DHCP 内网分流 DNS**：
  - `DnsSettings` 新增 `autoDhcpDns?: boolean`；内核启动/热重载时自动调用纯 Go `netmon.DiscoverDHCPIntranet()` 枚举活跃非 Ferry 网卡的私有 DHCP DNS 服务器与搜索后缀，在 FakeIP 规则前注入 `__dns_dhcp_<n>` 定向解析。
  - `System.DHCPIntranetInfo(ctx) ([]DHCPIntranetInfo, error)`：按需探测并展示当前网络发现的 DHCP 内网 DNS 与域名后缀。

## 12. 2026-12-06 `v1.0.0` 正式版：~20 MB 内存治理、服务与沙箱安全加固及核心体验闭环

- **启动自动运行内核与终端代理复制（`SettingsValue` / 托盘 / 前端）**：
  - `SettingsValue` 新增 `autoStartCore?: boolean`（启动 `Ferry.exe` 时若已存在可用节点且内核未运行，后台自动启动内核并按需恢复系统代理，错误仅记录状态不阻塞托盘驻留）。
  - 系统托盘升级为动态实时同步控制器：标题栏实时展示内核运行态与混入端口，支持单选切换 `规则 / 全局 / 直连` 模式、免开窗直接勾选切换 `系统代理` 与 `TUN 模式`、重启内核及一键复制 PowerShell 终端代理环境变量；设置页「入站与网络」同步提供 `PowerShell / CMD / Bash` 一键复制按钮。
- **~20 MB 内存治理与默认真轻量模式**：
  - 新增零内核依赖 `internal/memctl`（`ferry-core` `GOGC=35` + `GOMEMLIMIT=16 MiB`、`Ferry` GUI `GOGC=40` + `GOMEMLIMIT=14 MiB`、合并触发 `debug.FreeOSMemory` + Win32 `SetProcessWorkingSetSizeEx(-1, -1)` 工作集裁剪与 30s 后台静默修剪）。
  - 默认启用 `lightweight: true`。关闭到托盘时销毁窗口并释放连接流状态。规则集缓存按已读字节的 SHA-256 复用结构与预算校验结果。
- **系统服务、TUN 环路与 `xray-core` 提权沙箱加固**：
  - `compile/routing.go` & `outbound.go`：启用 `XrayBridge` 时在 `clash_mode: global` 之前自动注入 `process_path_regex -> __direct` 豁免规则（同步对齐 `CompiledRuleMeta`），消除 TUN 全局接管下的 100% CPU 自回环死锁，并跳过本地 `127.0.0.1` 桥接出站的冗余 `detour`。
  - `xraybridge/sandbox_windows.go`：当 `FerryCore` 以 `LocalSystem` 服务态运行时，采用 `CreateRestrictedToken(DISABLE_MAX_PRIVILEGE | LUA_TOKEN)` + **Low Integrity (`S-1-16-4096`)** 低完整性受限令牌派生 `xray.exe`，并在 Windows Job Object 上叠加 `64 MiB` 进程内存硬上限与 `GOMEMLIMIT=16MiB`。
  - `ipc` & `winsvc` & `app`：`StartWindowsService` 等待 `StopPending` 并幂等兼容 SCM 2s 自动恢复的 `ERROR_SERVICE_ALREADY_RUNNING`；`Router.Close` 忽略瞬时探测冷却确保必停 `FerryTun`；`System.UninstallService` 先优雅停核并关闭 `Tun.Enabled` 后再置维护态且在原运行态下自动无缝回切用户态内核；`System.InspectLeaks` 准确识别 `FerryTun` 透明接管出口，消除误报 `leak`。

## 13. 2026-12-10 `v1.1.0-alpha.1` `alpha` 分支：独立 `alpha` 更新通道与 `Releases + Pre-release` 并存发布

- **三通道应用内更新（`stable` / `beta` / `alpha`）**：
  - `internal/release/version.go` 新增 `ChannelForVersion` 与 `DefaultUpdateChannel`：`-alpha` 预发布构建默认选中 `alpha` 通道，`-beta`/`-rc` 默认 `beta`，正式构建默认 `stable`。
  - `internal/release/update.go` 与 `internal/app/updater.go` 新增 `manifest-alpha` 滚动清单地址（`/releases/download/manifest-alpha/manifest-alpha.json`）；`alpha` 通道并发探测 `alpha`、`beta`（尚无发布返回 404 时跳过，5xx/验签异常仍 fail-closed）与 `stable`，自动选取最高 SemVer 合法版本。
  - 前端 `AboutRows.svelte` 增加「内测版 (Alpha)」选项；`Settings.Set` 与 `System.CheckUpdate` 放行 `alpha` 通道。
- **GitHub `Releases + Pre-release` 共存流水线**：
  - `main` 分支保留稳定正式版（`Latest Release`），`alpha` 分支承载预览版与 `v*-alpha.*` 标签；`.github/workflows/release.yml` 对正式版设置 `prerelease: false` + `make_latest: true`，对 `alpha`/`beta` 预发布版设置 `prerelease: true` + `make_latest: false` 并同步维护 `manifest-alpha` / `manifest-beta` 滚动预发布清单。

## 14. 2026-12-15 原生 Hysteria2 与 oh-my-hysteria 桥接

- 内核版本为 `sing-box v1.14.9`。`SettingsValue` 和 `RunSpec` 分别保存 `omhyBridge?: { enabled: boolean, binaryPath: string, sha256: string }` 与同结构的 `xrayBridge`。两者独立，默认关闭。`Settings.Set` 仍接收完整设置，旧客户端省略 `omhyBridge` 时后端保留原值。显式清空请传 `{ "enabled": false, "binaryPath": "", "sha256": "" }`。OMHY 弹窗只更新当前草稿的 `omhyBridge`，页面保存时统一提交。
- `System.InspectXrayBinary(path)` 复用于两种辅核。接口不执行文件，校验本机绝对路径并返回 `{ exists, path, size, sha256 }`。启用前须锁定 64 位十六进制 SHA-256。`path` 是规范化路径，`size` 单位为字节。启动时会再次校验文件摘要。
- `Nodes.List` 的节点摘要可含 `needsBridge?: 'xray' | 'omhy'`。`type: 'oh-my-hysteria'` 对应 `omhy`，原生 `hysteria2` 无此标记。列表不返回密码或完整出站配置。`Nodes.Get` / `Nodes.SaveNode` 通过 `outboundJson` 读写受控 JSON，保存时由后端白名单校验。
- 两种向导都以 `server_port` 或 `server_ports: ["20000:30000", "443:443"]` 表示目标端口。OMHY 不支持前置代理。`congestion`、`bbr_profile`、`slow_start`、`require_pqc`、`pqc_group` 位于出站顶层，`extra_ports` 和 `target_entropy` 位于 `obfs`，`pin_sha256`、`require_mldsa` 和 `mldsa_ca` 位于 `tls`。`tls.pin_sha256` 锁定远端证书，`omhyBridge.sha256` 锁定本机程序。
