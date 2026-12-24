# Issues Log

## 2026-12-18 — 隔离门禁遗漏 `.ppx` 样本扩展名与 PS 5.1 无 `.git` 目录 `acceptance.ps1` 中止

- **症状（Symptom）**
  1. 在 `internal/routing/testdata/ppx/` 新增 Proxifier `.ppx` 脱敏样本后，直接运行 `go test ./internal/routing` 通过，但运行 `scripts/test.ps1 -Isolated` 在隔离临时工作树中报 `open testdata/ppx/v3-auth.ppx: The system cannot find the path specified`。
  2. 在隔离临时工作树（无 `.git` 目录）中执行 `scripts/tests/acceptance.ps1` 时，子进程未输出 `REPORT_JSON=` 即提前中止。
- **复现步骤（Reproduction）**
  1. 在工作区运行 `powershell -ExecutionPolicy Bypass -File .\scripts\test.ps1 -Isolated -Version 1.2.0-rc.1`。
  2. 观察隔离副本的 `internal/routing` 单测与 `scripts/tests/acceptance.ps1` 输出。
- **根因（Root Cause）**
  1. `scripts/gate-isolation.ps1` 的 `Copy-GateSource` 扩展名白名单未包含 `.ppx`，导致新建的 `.ppx` 夹具未被复制到隔离源码树。
  2. 在 Windows PowerShell 5.1 下设置了 `$ErrorActionPreference = 'Stop'` 后，`scripts/acceptance.ps1` 在无 `.git` 目录的隔离树中执行 `& git -C $projectRoot rev-parse HEAD 2>$null` 仍会将 `git` 的 stderr 提升为终止异常，导致报告写出前脚本中断（同类原生命令 `Invoke-NativeStep` 也受 `$ErrorActionPreference = 'Stop'` 影响）。
- **解决方案（Solution）**
  1. `scripts/gate-isolation.ps1`：在 `Copy-GateSource` 扩展名白名单中补充 `.ppx`。
  2. `scripts/acceptance.ps1`：仅在存在 `.git` 时调用 `git rev-parse HEAD`，并在 `Invoke-NativeStep` 与 `git` 调用内局部切换 `$ErrorActionPreference = 'Continue'` 后 `finally` 还原，同时以 `Push-Location`/`Pop-Location` 锚定 `$projectRoot`。
- **预防措施（Prevention）**
  每次新增新扩展名的 `testdata` 夹具或验收脚本，必须完整跑通 `scripts/test.ps1 -Isolated`（模拟无 `.git` 的干净隔离工作树与 Windows PowerShell 5.1 语义）。

## 2026-12-15 — 辅核未启用时节点静默阻断，Hysteria2 跳端口和路径 MTU 参数处理不一致

- **症状（Symptom）**
  oh-my-hysteria 和 Xray 节点可选中却无法连接，出口体检仅提示连通性失败。OMHY 配置弹窗关闭后可能仍未生效。部分含跳端口的链接导入失败，原生 Hysteria2 链接还可能被误判为需要辅核。
- **复现步骤（Reproduction）**
  1. 关闭桥接，导入混合订阅，选中需要辅核的节点或加载该历史选择，再启动或体检。模拟辅核就绪后首次连接失败、进程退出。
  2. 导入 `hy2://pw@example.com:57043?mport=50000-60000&alpn=h3`，分别追加 `&require-pqc=1` 和 `&disable-path-mtu-discovery=1&disable-chrome-parrot=1`。
- **根因（Root Cause）**
  1. 禁用桥接后，编译器为相关节点保留安全的 `block` 出站，但界面和操作入口未说明限制。OMHY 弹窗只更新设置草稿，辅核延迟连接错误和就绪后退出均缺少诊断。
  2. OMHY 只允许一种端口表示，导入却同时写入固定端口和跳端口。路径 MTU 开关误触发 OMHY 分流，原生校验又缺少该字段。原 64 MiB 进程上限可能限制并发余量，尚无证据确定现场故障由内存或路径 MTU 引起。
- **解决方案（Solution）**
  1. 内置 `oh-my-hysteria v1.4.1`（锁定官方 SHA-256 `00a61698…e7d6bf`）随 `bin/`、安装器及系统服务目录同步分发，未配置自定义路径且未显式禁用（`disabled: true`）时由 GUI 与 `ferry-core.exe` 自动发现、常时校验并默认启用（仍完整保留 256 MiB Job 沙箱、低完整性受限令牌与私有 ACL）；当内置文件缺失或显式禁用时，导入、节点与概览明确提示并拦截缺桥选择/启动/体检。OMHY 弹窗支持「保存并应用」即时提交。
  2. 限长、限频采集辅核错误并仅记录脱敏分类、监视意外退出；修复 `verifySandboxToken` 在 Windows amd64 下栈缓冲区 1 字节对齐导致 `GetTokenInformation(TokenIntegrityLevel)` 偶发 `ERROR_NOACCESS` 的缺陷（改为 `uintptr` 指针字对齐）；Job 单进程上限调至 256 MiB、`GOMEMLIMIT=64MiB`；出口体检记录并分类具体失败原因。
  3. 统一原生 Hysteria2 与 OMHY 跳端口及 `obfs=none`/`plain`、`fastopen`、Clash `mport` 解析；在前端节点向导补齐跳跃端口间隔（`hop_interval` / `hop_interval_max`）、`tls.insecure`、ALPN、Gecko/Blink、`fast_open`、`disable_loss_compensation` 与 `disable_chrome_parrot`/`disable_path_mtu_discovery` 无损往返。
- **预防（Prevention）**
  新增隔离环境实机端到端协议测试套件（`hysteria2_e2e_test.go`、`omhy_e2e_windows_test.go`、`scripts/verify-protocols.ps1`）：在纯回环环境实测真实 `sing-box` Hysteria2 服务端 + 本地多端口 UDP 跳端口转发（验证真实 TCP/UDP 与跨端口活体切换），以及真实 `oh-my-hysteria.exe v1.4.1`（`presto + pinSHA256 + insecure`、`salamander + 跳端口`、用户态与低完整性受限服务沙箱、实测峰值内存 ~52–53 MiB 远低于 256 MiB、真实 `ferry-core.exe` 零配置内置 IPC 自动启用与零进程残留）。全程不触碰现场服务、不弹 UAC、不连外网节点。

## 2026-12-15 — 更换 GUI 后服务仍绑定旧版本，TUN 无法启动、关闭或修复

- **症状（Symptom）**
  概览同时显示「内核连接已断开」和 TUN「已开启」，实际没有运行中的 TUN。启动、关闭 TUN 和修复服务均可能失败。维护期间还存在计划停机后服务自动重启、旧进程继续占用文件的风险。
- **复现步骤（Reproduction）**
  1. 在隔离测试中让模拟 SCM 返回运行中的 FerryCore，服务路径正确，合法凭据仍绑定旧 GUI。当前配置保留可用节点并启用 TUN。
  2. 查询状态和日志，尝试启动，再分别测试关闭 TUN、从已停止状态修复、从本地启动失败留下的 `error` 状态修复。
  3. 模拟候选服务通信失败后助手回滚到另一 PID 的旧绑定，以及计划停机时 IPC 清理超时。
- **根因（Root Cause）**
  1. Router 将运行中但明确绑定其他 GUI 的服务也标为身份未知，阻断本地状态读取和维护。首次指纹读取失败会被永久缓存，唤醒后又没有完整复验凭据。
  2. 启动逻辑依赖界面展示状态，通信错误后仍可能启动第二个内核。TUN 回退到用户态会留下错误状态，维护又拒绝该状态。概览用配置开关推断运行状态，遮住了恢复入口。
  3. 维护恢复可能重放失效选择或沿用候选服务的旧探测结果。计划停机若上报非零清理错误，SCM 的失败恢复策略可能重新拉起服务。历史事件 7031 的具体成因未确认。
- **解决方案（Solution）**
  1. 区分服务不存在、已停止、已匹配、旧 GUI 绑定、其他程序及无法确认六类结果。仅缓存成功指纹，唤醒后复验，维护期间丢弃过期连接。旧绑定允许读取和使用本地普通代理，禁止认领旧服务。
  2. 启动前直接查询内核状态，TUN 校验系统服务并在 Router 阻止用户态启动。概览区分已配置和运行中，提供修复、安装或关闭 TUN 入口。状态未知时提供重新检测，只展示安全错误信息。
  3. 维护仅清理可信的本地错误并复查状态，结果未知时保持隔离并暂停自有代理。恢复时过滤失效选择，助手确认回滚后再根据进程身份解除候选所有权，恢复用户态前重新探测。
  4. 计划停机记录清理错误并向 SCM 返回成功，异常退出保留错误位。IPC 和内核停止各有 3 秒预算。取得旧进程句柄时，在 SCM 报停后再等待进程退出，最多 5 秒。
- **失败尝试（Failed Attempts）**
  只解除候选所有权仍会保留失败探测的标记，导致回滚后的普通代理无法恢复。候选连接在取得启动凭据前就失败时，还会跳过退役确认。两条路径都需要在显式恢复用户态时重新只读探测。
- **预防措施（Prevention）**
  用临时凭据、目录别名、模拟 SCM、独立命名管道和子进程覆盖身份判断、维护竞态、回滚与停机。用模拟 Wails 的浏览器冒烟测试验证失配提示、操作互斥和未知状态。测试不操作现场服务或触发 UAC。

## 2026-11-27 — v2rayN 复制的 VLESS Reality 链接导入失败（`含暂不支持的参数 spx`）

- **症状（Symptom）**：
  从 v2rayN 复制 VLESS + Reality + Vision 分享链接粘贴至「订阅 → 粘贴内容」导入时，界面提示：
  `没有可导入的节点：第 1 行含暂不支持的参数 spx`。
- **复现步骤（Reproduction）**：
  粘贴标准 v2rayN 导出的 VLESS Reality 链接（含 `&security=reality&...&pbk=...&sid=...&spx=%2F&type=tcp&headerType=none`）并点击「导入」。
- **根因（Root Cause）**：
  1. Xray-core / v2rayN / 3x-ui 导出的 VLESS Reality 链接默认附带 `spx`（`spiderX`，Xray 客户端鉴权失败时的伪装爬虫起始路径），而 `sing-box` 的 `OutboundRealityOptions` 仅需 `enabled`、`public_key`、`short_id`，不使用 `spiderX`（不影响握手或转发语义）。`internal/convert/links.go` 的 `parseVLESS` 白名单未包含 `spx`，导致被 `unsupportedParam` 拦截。
  2. 同类互操作细节中，v2rayN 新版还可能导出 `type=raw`（纯 TCP 别名）、gRPC `mode=gun`，部分面板导出的 `pbk` 含 Base64 填充或标准字符集、`sid` 为奇数位十六进制；Clash Reality YAML 也常携带 `flow` 与 `reality-opts.spider-x`。
- **解决方案（Solution）**：
  1. `internal/convert/query.go` & `internal/convert/links.go`：允许 Reality 节点携带合法非控制字符的 `spx`（非 Reality 启用时仍严格拒绝），兼容 `type=raw` 与 gRPC `mode=gun`，并将合法 32 字节 Base64 `pbk` 与奇数位十六进制 `sid` 规范化为 `sing-box` 所需格式。
  2. `internal/convert/clash.go` & `internal/convert/export_clash.go`：支持 VLESS `flow` 与 `reality-opts.spider-x` 导入及无损导出，并在缺省 `client-fingerprint` 时自动补齐 Reality 必需的 `utls`（`chrome`）。
  3. 补充 `protocols_test.go`、`links_boundary_test.go`、`documents_boundary_test.go`、`export_test.go` 与真实 `sing-box` 内核构造测试 `internal/core/compile/protocols_test.go`。
- **失败尝试（Failed Attempts）**：
  无（TDD 先行复现红灯后一次修复通过）。
- **预防措施（Prevention）**：
  在协议白名单测试中保留第三方主流客户端（v2rayN / Clash.Meta / Mihomo）真实分享链接样例，确保客户端专属非协议面参数在严格边界校验下安全兼容。

## 2026-11-27 — 安装 UAC 服务后内核重启失败、手动结束内核后 TUN 仍提示安装服务

- **症状（Symptom）**：
  1. 在界面通过 UAC 安装 `FerryCore` 系统服务后，重启/启停内核失败并提示 `无法连接内核，请重新启动` / `内核连接已断开`。
  2. 手动在任务管理器结束 `ferry-core.exe` 进程后重新打开 Ferry，设置页显示已安装 UAC 服务，但概览页「TUN 模式」与开启 TUN 时仍提示安装服务。
- **复现步骤（Reproduction）**：
  1. 在普通用户权限启动 `Ferry.exe`，点击安装系统服务并确认 UAC。
  2. 服务启动后尝试重启内核；或手动结束 `ferry-core.exe` 后重新打开 `Ferry.exe` 并切换 TUN。
- **根因（Root Cause）**：
  1. `internal/ipc/peer_windows.go` 中 `WinPeerVerifier.VerifyServer` 由普通用户权限的 `Ferry.exe` 调用，去对 `LocalSystem` 权限的 `FerryCore` 服务执行 `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` / `OpenProcessToken(TOKEN_QUERY)`，同时读取受 `SY/BA` 限制的 `C:\ProgramData\Ferry\service\ferry-core.exe`，在 Windows 上双双触发 `ERROR_ACCESS_DENIED (5)`；`Router.serviceClient()` 又仅凭 SCM 状态 `Running` 盲目缓存并关闭用户态子进程，未做管道健康探测，导致内核调用全部失败。
  2. `FerryCore` 服务未配置 SCM 故障自动恢复（`SetRecoveryActions`）与授权用户的 `SERVICE_START` 权限，结束 `ferry-core.exe` 后服务停留在 `STOPPED (1067)`；同时概览页 `ProxyTiles.svelte` 与 `System.SetTun` 仅检查 `installed && running`，未运行即误导用户“安装服务”；且 `winsvc.Install` 遇到服务已存在时直接拒绝。
  3. 安装/修复服务后缺少停止旧用户态内核及自动重启 `Ferry.exe` 与服务态内核的闭环（直接重启也会被单实例互斥锁拦截）。
- **解决方案（Solution）**：
  1. `internal/ipc/install_tree_windows.go`、`peer_windows.go`、`service_auth_windows.go`、`service_status_windows.go`、`router_windows.go`：新增 `ProtectClientReadFile` 授予授权用户对 `ProgramData\Ferry\service\ferry-core.exe` 的只读 ACL；`VerifyServer` 改为基于命名管道内核 `GetNamedPipeServerProcessId == expectedPID` 与锁定 SHA-256 校验（不再对 `LocalSystem` 服务调用 `OpenProcess`）；`ClientAuth` 绑定 GUI 指纹；`Router` 增加 800ms 管道握手健康探测、冷却与免 UAC 唤醒；`InspectService` 准确区分 `running`、`stopped` 与 `needsRepair`。
  2. `internal/core/winsvc/winsvc_windows.go`：将 `Install` 改为幂等覆盖安装，配置 SCM 崩溃/非零退出自动重启，并授予授权用户 `SERVICE_START` 权限。
  3. `internal/instance/lock_windows.go`、`internal/app/service.go`、`service_windows.go`、`cmd/ferry/main_windows.go`：新增 `AcquireWithTimeout`、`SetTun` 自动唤醒已安装服务、以及 UAC 安装/修复服务前先停旧内核、成功后自动释放互斥锁并重启 `Ferry.exe` 与服务态内核。
  4. 前端 `ProxyTiles.svelte`、`TunRows.svelte`、`HeroCard.svelte`、`UsageCard.svelte`、设置页各子组件与订阅页：修正已安装服务未运行/需更新时的 TUN 卡片展示与一键启动/修复，并精简界面冗余小字。
- **失败尝试（Failed Attempts）**：
  1. 初版 `TestClientAuthRoundTripWithGUIHash` 在非提权单测中直接调用 `WriteServiceAuthFiles` 向受 `SY/BA` 保护的目录写文件触发拒绝访问，改为序列化 `clientAuthForMeta` 后在用户临时目录验证 `ReadClientAuth` 往返解析与向后兼容。
  2. `TestServiceAndTunStatusAndIsolatedRegistryAutoStart` 在已安装 `FerryCore` 的宿主机上暴露出 `ctrl == nil` 时 `ServiceStatus` 透传宿主机 SCM 的状态隔离缺陷，已修正为无 `ServiceController` 时返回未安装状态。
- **预防措施（Prevention）**：
  1. 所有普通用户态与 `LocalSystem` 服务的 IPC 校验必须仅依赖内核管道对象属性（`GetNamedPipeServerProcessId`）与显式授予只读 ACL 的受保护文件，禁止跨权限边界 `OpenProcess`/`OpenProcessToken`。
  2. 保持服务态与用户态内核的路由探测与回退单测、互斥锁交接单测以及前端多分辨率冒烟测试常绿。

## 2026-11-27 — 工程自动化与实机稳定性闭环加固

- **症状（Symptom）**：
  1. 实机链路隐患：服务模式下退出 `Ferry.exe` 未停止 `FerryCore` 内核导致端口/TUN 残留；服务异常重启后 `Router.Exited()` 未通知上层恢复配置且日志游标重置卡死；托盘驻留时二次启动弹出“无法加载配置”；应用内更新以 `CreateProcess` 启动管理员安装包易报 740 错误；NSIS 覆盖升级未停旧进程且未同步更新服务模式哈希。
  2. 工程自动化断层：版本号多处硬编码；`scripts/test.ps1` 未跑前端单测与无头冒烟；缺少实机自检脚本与 GitHub Actions CI/Release 流水线。
- **解决方案（Solution）**：
  1. `internal/release/version.go` 统一版本号来源，由 `scripts/build.ps1` 通过 `-ldflags -X` 注入全二进制。
  2. `internal/ipc/router_windows.go` & `router_lifecycle_windows.go` & `exited_windows.go`：实现 `Router.Close` 主动停机服务内 `sing-box`、服务 PID 切换/断开检测、`Exited()` 触发自动恢复，以及跨模式/重启单调递增的日志游标重定基。
  3. `internal/instance/deeplink_windows.go` & `cmd/ferry/{main,session}_windows.go` & `internal/app/connections.go`：支持 `ActivateToken` 二次启动唤醒主窗口、友好提示框、以及停止态跳过无效遥测轮询并在停机时同步清理连接缓存。
  4. `internal/store/store.go` 增加瞬时文件锁重试；`internal/app/updater_windows.go` 使用 `ShellExecuteW` 拉起管理员更新包；`internal/core/winsvc/winsvc_windows.go` + `cmd/ferry-core` + `build/installer.nsi` 实现覆盖安装自动停进程与 `refresh-installed-service` 服务同步。
  5. 升级 `scripts/build.ps1`、`scripts/test.ps1`、`scripts/package.ps1`，新增 `scripts/verify-machine.ps1` 与 `.github/workflows/{ci,release}.yml`。
- **预防措施（Prevention）**：
  通过 `scripts/test.ps1`、`scripts/verify-machine.ps1` 与 GitHub Actions CI 强制门禁，确保每次改动同时通过前端单测/无头冒烟、Go 双标签测试、真实 `ferry-core.exe` 子进程压力恢复测试与打包校验。

## 2026-11-28 — TUN 模式启用分流 DNS 与懒人规则集后，国内直连网站报 `ERR_CONNECTION_RESET`（无法访问此网站）

- **症状（Symptom）**：
  在 TUN 模式下应用懒人分流预设（开启 `dns-preset-cn` 国内域名直连 DoH + `geosite:cn` / `geoip:cn` 直连）后，浏览器（Chrome / Edge）访问百度、B 站、知乎、淘宝等国内网站时在约 200ms 内报错「无法访问此网站（`net::ERR_CONNECTION_RESET`）」，而海外代理网站或强制走 IPv4 / Mixed 代理时访问正常。
- **复现步骤（Reproduction）**：
  1. 在仅分配 IPv4 的网络环境（如 WLAN 仅含 `192.168.137.194/24`、无公网 IPv6）启用 TUN 模式并应用懒人分流预设。
  2. 使用 Chrome 访问 `https://www.baidu.com` 或 `https://www.bilibili.com`，浏览器立即返回 `net::ERR_CONNECTION_RESET`；强制 `--host-resolver-rules` 走 IPv4 或走 `127.0.0.1:7890` Mixed 代理则立即返回 `HTTP 200`。
- **根因（Root Cause）**：
  1. `internal/core/compile/compile.go` 中 `compileTunInbound` 无论宿主机是否具备 IPv6 连通性，均无条件为 `FerryTun` 绑定了 IPv6 地址 `fdfe:dcba:9876::1/126` 并写入默认路由 `::/0`。
  2. 启用分流 DNS（`geosite:cn` → `__dns_direct`）后，国内域名的 `A` / `AAAA` / `HTTPS` 查询不再走 FakeIP，而是直接经 `223.5.5.5` 返回真实 IPv4 与真实 IPv6（如 `240e:...`）；而 `dns.strategy = "prefer_ipv4"` 仅影响内核内部 `Lookup`，不会在 `Exchange` 阶段过滤客户端的 `AAAA` 或 `HTTPS ipv6hint`。
  3. Windows / Chrome 看到 `FerryTun` 存在 `::/0` 路由且收到了真实 `AAAA`，优先向 `[240e:...]:443` 发起连接；`sing-box` 收到字面 IPv6 目标后命中 `geosite:cn` / `geoip:cn` 走 `__direct`，但物理网卡无 IPv6 路由，内核立即回发 TCP RST，导致浏览器直接中断并报「无法访问此网站」。
- **解决方案（Solution）**：
  1. `internal/core/compile/compile.go` & `dns.go`：当 `DNS.Strategy == "ipv4_only"` 时，TUN 仅配置 IPv4 地址（`172.19.0.1/30`，不再写入虚假 `::/0` 路由），FakeIP 仅配置 `inet4_range` 与 `query_type: ["A"]`，并借助 `sing-box` 的 `ipv4_only` 策略自动返回空 `AAAA` 并剥离 `HTTPS` 记录中的 `ipv6hint`。
  2. `internal/core/host/ipv6.go` & `lifecycle.go`：在启用 TUN 启动内核时动态检测非 `FerryTun` 活动网卡是否存在公网 IPv6 地址（排除 `fe80::` / `fc00::/7` / `::1`）；若宿主机为纯 IPv4 环境且用户未显式要求 `ipv6_only`，自动以 `ipv4_only` 编译本次运行态配置（不篡改用户已保存的 `prefer_ipv4` 设置，切到双栈网络后可自动恢复 IPv6）。
  3. 补充 `internal/core/compile/split_dns_test.go`（`TestCompileIPv4OnlyOmitsTunAndFakeIPv6`）与 `internal/core/host/ipv6_test.go`。
- **失败尝试（Failed Attempts）**：
  无（通过对照测试 Chrome 默认 / `--disable-quic` / 强制 IPv4 / Mixed 代理一次性定位根因）。
- **预防措施（Prevention）**：
  在 TUN 编译与宿主机启动链路中始终将 IPv6 虚拟地址/路由与真实宿主机 IPv6 能力或显式 DNS 策略联动，避免纯 IPv4 宿主机出现合成 `::/0` 黑洞路由。

## 2026-11-29 — 审计清单 P0 级阻断与状态丢失缺陷集中修复（P0-1 ~ P0-6）

- **症状（Symptom）**：
  1. `[P0-1]` 保存任意设置后 `state.dat` 中 `Inbound.Tun.Enabled` 被静默重置为 `false`，下次启动 TUN 失效。
  2. `[P0-2]` 含 `rules`/`route`/`inbounds`/`rule-providers` 的完整 Clash YAML / sing-box JSON 订阅或含少量不支持节点的订阅，首次导入成功但后续 `Subs.Update` 100% 失败。
  3. `[P0-3]` 主流机场 Clash YAML 的 `proxy-groups`（含 `tolerance`/`icon`/`hidden`/`lazy`/`fallback`/`load-balance`/`REJECT` 或引用已跳过节点）导致整份订阅 0 节点致命拒收。
  4. `[P0-4]` `netmon` 使用 `HWND_MESSAGE` 且未调用 `RegisterSuspendResumeNotification` 导致休眠唤醒永远收不到消息；启动 TUN 后 `FerryTun` 路由触发 2.5s 自杀重启；切网触发 2.5s + 3.0s 双重重启；重复 `Monitor` 调用泄漏 `syscall.NewCallback` 槽位。
  5. `[P0-5]` 网络场景设置 `EnableIntranetDNS = false` 时把 `dns-preset-cn` 等国内/公网分流 DNS 规则一并禁用。
  6. `[P0-6]` `.github/workflows/release.yml` 在 PowerShell `run:` 块中直接展开 `${{ ... }}` 存在表达式命令注入风险，且第三方 Action 未锁定 40 位 Commit SHA。
- **根因（Root Cause）**：
  1. `applySettingsToConfig` 重构 `spec.Tun{...}` 字面量漏抄 `Enabled`。
  2. `documentWarnings` 误将文档级非节点提示写入 `Skipped`，且 `Subs.Update` 对 `len(parsed.Skipped) > 0` 一票否决。
  3. `convertGroups` 缺少 `REJECT -> __block` 映射、容差字段与单分组降级跳过机制，任一扩展字段或悬空引用均直接返回致命错误。
  4. `HWND_MESSAGE` 不接收系统广播；`watchIPChanges` 每次创建新闭包回调且未按 `InterfaceLuid` 过滤 `FerryTun`；`consumeNetworkEvents` 并行调度两个独立防抖定时器且无因果判断即重启内核。
  5. `applySceneConfigToggles` 无条件遍历改写全部 `DNS.Rules`。
  6. GitHub Actions 宏展开早于脚本校验。
- **解决方案（Solution）**：
  1. `internal/app/settings.go`：`applySettingsToConfig` 改为拷贝原 `config.Inbound.Tun` 后逐字段赋值，完整保留 `Enabled`。
  2. `internal/convert/{convert,documents}.go`、`internal/app/{subs,subs_update}.go`：新增 `convert.Result.Warnings` 承接文档级提示；`Subs.Update` 对齐 `AddFromURL`，只要 `len(fresh) > 0` 即正常更新并将非致命 `Skipped`/`Warnings` 写入订阅卡片状态。
  3. `internal/convert/{documents,groups,detour,export}.go`、`internal/spec/{types,spec,validate,inbounds_validate}.go`、`internal/core/compile/outbound.go`：补齐 `REJECT`/`REJECT-DROP` -> `__block`、`PASS` -> `__direct`、sing-box `block` 出站、分组 `Tolerance` 字段、`fallback` 高容差 `urltest` 映射、展示类元数据安全忽略，以及不支持分组/悬空成员的单分组优雅跳过。
  4. `internal/netmon/{monitor_windows,adapters_windows,stub_other}.go`、`internal/app/{tun_heal,scenes_runtime}.go`：改用隐藏顶层工具窗口 + `RegisterSuspendResumeNotification`；通过 `sync.Once` 复用包级 `syscall.NewCallback` + `ConvertInterfaceLuidToAlias` 忽略 `FerryTun` 自身事件；合并场景与自愈防抖定时器，场景已重配时不二次重启，其余仅在唤醒/物理网络指纹变更/`FerryTun` 适配器缺失时按需自愈。
  5. `internal/spec/types.go`、`internal/routing/preset.go`、`internal/app/scenes_runtime.go`、`frontend/src/lib/api/{types,parse}.ts`：为 `DNSServer` 增加 `IsIntranet` 字段并兼容私网/CGNAT/环回 IP 自动识别，`EnableIntranetDNS` 仅切换内网 DNS 规则，保留 `dns-preset-cn` 及公网分流规则。
  6. `.github/workflows/release.yml`：全部上下文变量改经 `env:` 注入并在 PowerShell 内仅读取 `$env:*`，全部 6 个 Action 锁定真实校验的 40 位 Commit SHA。
- **失败尝试（Failed Attempts）**：
  无（所有 6 项均按 TDD 先写失败用例复现红灯后一次实现通过，其中 `internal/app/subs_partial_test.go` 同步更新为验证“部分不支持节点仍更新并记录跳过明细、全不支持时保留旧节点”的新契约）。
- **预防措施（Prevention）**：
  已补充 6 组端到端与回归单测覆盖 `settings`、`subs_update`、`convert`、`compile`、`netmon`、`tun_heal` 与 `scenes`，并在修改核心配置结构体时坚持“先拷贝原值再逐字段更新”与单组件优雅降级原则。


## 2026-11-29 — 安全性与系统服务权限边界（SEC-1 ~ SEC-5）及安装升级链路（STB-7）修复

- **症状（Symptom）**：
  1. `[SEC-1]` 普通用户可在 `C:\ProgramData` 下预先创建 `Ferry` 目录保留 `CREATOR OWNER` 权限；`applyProtectedDirSDDL` 未启用特权且忽略设属主错误，`VerifyInstallTree` 未逐级向上校验父目录且静默跳过回调/对象型允许 ACE，`auth.json`/`service-meta.json` 非原子写入。
  2. `[SEC-2]` `LocalSystem` 服务下载远程 `.srs` 规则集缺少 `Dialer.Control` 非公网 IP 拦截；公网订阅允许通过 HTTP 重定向跳转至 `127.0.0.1` / `169.254.169.254` / 内网地址。
  3. `[SEC-3]` 生产更新签名私钥仅支持明文文件加载，且 CI 需将私钥明文落盘至临时文件。
  4. `[SEC-4]` 内核日志脱敏 `collectSecrets` 未递归遍历 `[]any` 切片（如 WireGuard `peers`），且长度 `< 4` 的极短测试密码会污染所有正常日志文本。
  5. `[SEC-5]` Clash API 随机端口分配存在 Listen→Close→Start TOCTOU 竞争窗口，偶发抢占即直接启动失败。
  6. `[STB-7]` NSIS 升级直接 `taskkill /F` 杀进程残留系统代理、静默更新（`/S`）完成后不自启、安装器写 `HKLM\Software\Classes\ferry` 而应用仅查 `HKCU`、卸载未停托盘与清理自启、图标与 `Ferry.exe.manifest` 未编译进 `.syso`。
- **根因（Root Cause）**：
  1. `install_tree_windows.go` 缺少 `SeTakeOwnershipPrivilege`/`SeRestorePrivilege` 提权、祖先链校验与非常规 ACE 拒绝；`service_auth_windows.go` 直接 `os.WriteFile`。
  2. `rulesets/download.go` 使用默认传输层未拦截非公网拨号目标；`subs_fetch.go` 重定向仅校协议降级未校公网→私网/环回跳转。
  3. `scripts/sign-release.go` 未提供口令加密私钥格式及环境变量直读能力。
  4. `host/logs.go` 类型断言仅匹配 `map[string]any`，且对任意长度凭据均做全局 `strings.ReplaceAll`。
  5. `host/instance.go` 未对随机 Clash API 端口绑定冲突做换端口重试。
  6. 缺少优雅退出控制指令、NSIS 轮询等待与 `/LAUNCH` 降权拉起逻辑、`RegistryDeepLink` 单 hive 查询，以及构建期 `.syso` 资源编译步骤。
- **解决方案（Solution）**：
  1. `internal/ipc/{privilege,install_tree,service_auth}_windows.go`：实现 `enableProcessPrivilege` 与 `takeAdminOwnership`（先夺属主并严格校验错误再施加受保护 DACL）；`VerifyInstallTree` 逐级向上核验至 `ProgramData` 并拒绝非标准允许型 ACE；`WriteServiceAuthFiles` 改用同目录临时文件原子替换并分别施加 `ProtectAdminFile` 与 `ProtectClientReadFile`。
  2. `internal/core/rulesets/{ssrf,download}.go` & `internal/app/subs_fetch.go`：规则集默认客户端挂载 `net.Dialer.Control` 拒绝环回/私网/链路本地/CGNAT/多播/未指定地址（含 IPv4-mapped IPv6）；公网订阅重定向禁止跳转至 `localhost` 或非公网地址并在直连拨号层防范 DNS 重绑定。
  3. `internal/release/keybox.go`、`scripts/sign-release.go`、`.github/workflows/release.yml`、`.keys/README-KEYS.md`：实现 `ferry-release-key-v1`（Argon2id + AES-256-GCM）私钥加密封装与 `-key-env` 免落盘加载，CI 改为直接环境变量签名并修正过时密钥说明文档。
  4. `internal/core/host/logs.go`：`collectSecretsValue` 递归遍历 `map[string]any` 与 `[]any` 切片并按长度降序脱敏；长度 `< 4` 的短凭据仅在结构化敏感字段上下文掩码。
  5. `internal/core/host/instance.go`：实现 `startWithControllerRetry`（最多 3 次），仅当随机 Clash API 地址发生端口绑定冲突时自动换端口重试，用户固定入站端口冲突不无谓重试。
  6. `internal/instance/deeplink_windows.go`、`cmd/ferry/main_windows.go`、`internal/app/{deeplink,updater}_windows.go`、`build/installer.nsi`、`scripts/{gen-syso.go,build.ps1,package.ps1}`、`.gitignore`：新增 `QuitToken` 与 `Ferry.exe --quit` 优雅退出；NSIS 安装/卸载优雅停机并轮询等待 `Ferry.exe` 与 `FerryCore` 停止，支持 `/S /LAUNCH` 经 `explorer.exe` 降权自启，卸载同步清理自启与 `HKLM`/`HKCU` 深链；`RegistryDeepLink` 统一探测 `HKCU` 覆盖 + `HKLM` 回退；新增零外部依赖纯 Go COFF `.syso` 生成器并在 `build.ps1` 将图标与 Manifest 嵌入 `Ferry.exe`。
- **失败尝试（Failed Attempts）**：
  无（全部 6 项均按 TDD 先行编写失败用例，实现后一次通过验证）。
- **预防措施（Prevention）**：
  已新增 `sec1_windows_test.go`、`ssrf_test.go`、`subs_ssrf_test.go`、`keybox_test.go`、`logs_test.go`、`instance_test.go`、`stb7_windows_test.go` 与 `quit_windows_test.go`，并纳入全量测试与打包流水线。


## 2026-12-01 — 稳定性（STB-1~9）、性能（PERF-1~10）、协议与 DNS 兼容（1.5）、文档一致（1.6）及前端功能/视觉/微交互全面修复（2.1~2.3）

- **症状（Symptom）**：
  1. `[STB-1..6, STB-8, STB-9]` 读轮询或停机误唤醒已停 `FerryCore` 服务；持有互斥锁执行 IPC/UI 钩子与事件回调导致死锁或卡顿；Windows 关机/注销时未同步还原系统代理且 `Router.Status()` 未同步 `svcActive`；TUN 运行时 `netmon` 误取 `FerryTun` 路由导致指纹失效；局域网分享误绑 `FerryTun` 或虚拟网卡 IP；Beta 更新通道指向 `releases/latest` 永远拿不到预发布清单；窗口竞态隐藏、预设应用覆盖并发修改、停机态场景未持久化选中节点；IPC 误把受控业务错误全数吞为笼统报错。
  2. `[PERF-1..10]` 缺少 `bbolt` `cache.db`（重启丢失 FakeIP/RDRC/选中状态）；SCM 频繁查询与高频管线重连重算 SHA-256；隐藏窗口状态判断反写导致后台仍高频拉取 `/connections`、且 `Snapshot`/`Connections` 重复请求与 `reflect.DeepEqual` 热点；全局模式 DNS 未放行、直连应用走 FakeIP、缺少 `independent_cache`；TUN 默认 MTU 9000 易分片断流；sniff 缺 100ms 超时且 selector 未中断旧连接；规则集列表每次重解压 `.srs` 且启动即后台同步；前端大列表（节点/连接/日志/规则）缺少虚拟滚动且连续点击排序无防抖；`TotalUp` 未对齐 `TotalDown` 仅计代理流量。
  3. `[1.5 & 1.6]` 订阅大小上限 1 MiB 偏小、缺乏 SS2022/Obfs/WS early-data/HTTPUpgrade/HTTP/QUIC/gRPC multi/Hy2 端口跳跃与带宽单位/TUIC heartbeat/Multiplex/TFO/MPTCP/ECH/TLS Fragment/WireGuard 多 peers 与 Base64 reserved、不支持 DoQ/DoH3/`local` 与域名 DoH 自动 bootstrap、订阅更新按 ID 覆盖导致自定义分组/规则/场景引用断裂、运行中修改设置与订阅强制要求先停内核、以及无代理优先拉取订阅/规则集；文档存在 `pnpm 9+`、服务目录、GDI 截图及过期 P1 提示偏移。
  4. `[2.1~2.3]` 运行中设置/订阅界面强制锁定、语言切换混入 `SaveBar` 且还原不回滚、首次拉取订阅未带自定义 UA、高危操作缺二次确认、跨机备份口令错误关闭弹窗清空文件选择、网络场景出口无法选分组、TUN 与 DNS 重复 FakeIP 开关、连接页缺多列排序与悬停冻结；深浅色主按钮与 `--text-3` 对比度低于 WCAG AA 4.5:1、`index.html` 启动闪黑、Win11 顶栏/侧栏 10px 错位与弹窗遮罩横切 Logo、核心页面信息密度与冗余控件过高、Sparkline 折线粗糙；减弱动效 `0.01ms` 导致旋转图标频闪、按钮缺按压反馈、`Ctrl+1..7` 多余位移、Segmented/Tabs 缺平滑滑块、Toasts 用 `bottom` 动画且悬停不暂停计时。
- **根因（Root Cause）**：
  1. 跨层生命周期状态机与锁粒度设计偏粗（持锁 RPC/回调、无维护模式护栏、单向状态同步与单一错误掩码）；Windows 路由/网卡筛选未过滤虚拟适配器；Beta 清单未独立发布滚动 Tag。
  2. 缺少跨重启持久化缓存、请求合并/元数据缓存、前端窗口化虚拟渲染与操作防抖，以及默认网络参数（MTU 9000）与上游直连环境不匹配。
  3. 协议解析白名单与 DNS 校验过于保守，且缺少订阅更新时的 Tag 引用迁移机制与本地代理优先直连回退拨号。
  4. 前端旧版围绕“运行中锁定”假设构建，控件状态/校验未完全对齐后端新契约，色值未做 WCAG AA 对比度校验，动效未针对键鼠与 `prefers-reduced-motion` 分层处理。
- **解决方案（Solution）**：
  1. **稳定性（Go）**：拆分 `serviceClient(allowWake)` 并接入 `SetMaintenance` 护栏；移出 `Process.mu` / `session.mu` 锁内 RPC 与事件回调；新增 `cmd/ferry/endsession_windows.go` 监听 `WM_QUERYENDSESSION`/`WM_ENDSESSION` 同步还原系统代理并同步 `svcActive`；`netmon` 与 `share` 改用物理路由表选路与物理 LAN 网卡枚举（新增 `LanShareInterfaces`/`LanShareStartOn`）；新增 `update.ErrVersionNotNewer` 与滚动 `manifest-beta` 发布通道；新增 `ipc.UserError` 透传受控业务错误；修复窗口隐藏竞态、预设原子提交与停机场景持久化。
  2. **性能优化（Go + Frontend）**：启用 `cache.db`（`StoreFakeIP` + `StoreRDRC`）；SCM 5s 缓存、管道 5m 空闲超时与文件句柄 SHA-256 缓存；450ms `/connections` 合并缓存、`connectionEqual` 替代 `reflect.DeepEqual`、修复隐藏窗口轮询反转条件并统一 `TotalUp`/`TotalDown` 代理统计；新增 `clash_mode: "global"` DNS 规则、直连应用绕过 FakeIP、`independent_cache: true`、默认 MTU `1500`、sniff `100ms` 超时、`interrupt_exist_connections: true`；`.srs` 元数据 `(size, modTime)` 缓存与启动 45s 延迟同步；新增 `frontend/src/lib/virtual.ts` 为节点大分组、连接表、日志区、规则表引入虚拟滚动，日志 `mergeEntries` 增加 $O(k)$ 增量快路径，规则排序改为 350ms 防抖合并并支持拖拽与搜索。
  3. **协议/DNS/热重载与文档**：放开 10 MiB 订阅上限、全量补齐 1.5 节协议/传输层/多路复用/TLS/WireGuard/DoQ/DoH3/`local`/域名 DoH 自动 `__dns_bootstrap`；新增 `subs_migrate.go` 按 Tag 迁移订阅更新后的分组/规则/场景/收藏/前置代理引用；解除运行中修改设置/订阅锁定并支持热重载、`Settings.SetLanguage` 即时持久化、`Subs.AddFromURLWithUA` 首次拉取即带自定义 UA，以及代理优先直连回退下载；同步修正 `README.md`、`docs/plan/PLAN.md`、`docs/plan/api.md`。
  4. **前端功能、视觉与微交互**：完成 2.1 节全部 7 项缺陷修复；校准 `--btn-primary-bg: #4263eb`、`--text-3`（暗 `#8b93a3` / 亮 `#666e7d`）全部达到 WCAG AA ≥ 4.5:1 并对齐 `index.html` 启动底色；统一 Win11 40px 顶栏/侧栏与不裁切遮罩、新增侧栏计数微章；升级 Sparkline 单调三次贝塞尔渐变曲线与虚线网格；重构 Overview（顶部场景胶囊 + Top 5 活跃应用）、Nodes（卡片/列表切换、地区码识别、整卡点击选定、默认收起次要分组）、Subs（弹窗粘贴导入、降噪删除按钮、区分图片/屏幕扫码图标）、Rules（动态单工具栏、改名「分流预设方案」、搜索与拖拽排序）、Settings（合并为 6 大分组并将 4 个重型子编辑器收入弹窗）；落地 2.3 节全部 9 项动效微交互（修复 `prefers-reduced-motion`、按钮/开关微弹性反馈、键盘切页免动画、Segmented/Tabs 平滑滑块、Dialog 进出场过渡、Toasts GPU `transform` 与悬停暂停计时、`@media (hover: hover) and (pointer: fine)` 隔离）。
- **失败尝试（Failed Attempts）**：
  1. 首次 `go test -count=1 ./...`（不带 `-tags with_quic`）在 `TestCompileDoQDoH3LocalAndDomainDNSWithBootstrap` 失败，因为无 `with_quic` 构建标签时 sing-box 不含 QUIC 传输；将 DoQ/DoH3 `box.New` 用例拆至 `//go:build with_quic` 文件 `compat_dns_quic_test.go`，普通构建保留 `local` 与域名 DoH 验证。
  2. 对比度单测检出 `#4c6ef5` 在白字下实际对比度为 4.36:1（略低于 4.5:1），调整为 `#4263eb`（5.05:1）后通过数学断言。
  3. 冒烟测试 `flows-system.mjs` 检出 `Segmented.svelte` 把滑块 `<span class="thumb">` 放在选项之前导致 `:nth-child(2)` 偏移一位；将 `<span class="thumb">` 移至 `{#each}` 之后并保持 `z-index` 层级，全部冒烟脚本恢复 100% 通过。
- **预防措施（Prevention）**：
  新增并维护 `stb_regression_windows_test.go`、`netmon/stb_test.go`、`share/lan_network_test.go`、`app/stb_regression_test.go`、`convert/compat_15_test.go`、`compile/compat_dns*_test.go`、`app/hotreload_subs_test.go` 与前端 `tests/audit-fixes.test.mjs`（含 WCAG AA 数学对比度、虚拟窗口、地区识别、多列排序、日志快路径回归用例），并严格以双标签 Go 测试 + `check-source.go` + `svelte-check` + 214 项前端单测 + 全套 7 个无头 Chromium 冒烟测试作为最终门禁。

## 2026-12-01 — 路线图第三、四部分全量落地（自定义玩法工坊、多客户端 Golden 回归库、工程铁律与实机零重启门禁）

- **交付内容（Summary）**：
  1. **方向一～三补强**：在 `scenes_runtime.go` / `tun_heal.go` 增加 Clash API 健康探针（`isCoreResponsive`）与 `RestartCount` 统计；在 `TunRows.svelte` 引导至原生高性能栈并弱化 `gvisor` 栈提示；新增受控公网 HTTPS `GitHubMirror` 加速前缀（支持 `.srs` 规则集与 GitHub Raw 订阅自动回退并受 SSRF 保护）；在 `internal/convert/testdata/` 建立 6 大客户端（v2rayN、3x-ui、Sub-Store、Mihomo、Shadowrocket、Hiddify）脱敏样本与 `golden_compat_test.go`（同步补齐 Mihomo TUIC `heartbeat-interval` 与 `reduce-rtt` 兼容）。
  2. **方向四六大自定义玩法工坊**：
     - 订阅节点清洗流水线（`Subs.SetFilter`：排除/保留正则与重命名前缀/替换）+ 动态正则策略组（`MatchRegex`/`ExcludeRegex`/`SourceSubIDs`，订阅与节点变化自动同步）；
     - 粘性故障转移组（`Group.Type == "fallback"`，默认 5000ms 容差 + 可调健康检查 URL/间隔/中断旧连接）；
     - 单节点工坊（`Nodes.Get/SaveNode/CloneNode/RemoveNode/SetAlias`：向导表单 + 安全 JSON 双视图、一键克隆改链、订阅更新不覆盖别名）；
     - 原生直连抗干扰黑科技（`Rule.Action == "direct_fragment"` 编译 `tls_fragment: true` + `DNS.Hosts` 编译前置 `type: "hosts"` 静态映射表，均通过真实 `sing-box` `box.New` 校验）；
     - 无凭据 `.ferry-pack.json` 配置包工坊（`Rules.ExportPack/PreviewPack/ImportPack` 支持前置/后置/替换安全合并）；
     - 节点深度体检箱（`Core.LatencyTestWithMode` TCP/HTTP 双模测速、`Nodes.PruneTimedOut` 清理超时节点、`Nodes.InspectExit` 直接复用目标出站 `DialContext` 探测真实落地 IP/国家/ASN）。
  3. **第四部分工程防线**：沉淀 [docs/ENGINEERING_RULES.md](docs/ENGINEERING_RULES.md) 四大工程铁律；新增 `internal/app/roundtrip_property_test.go` 跨接口往返不变性与路由抖动零误重启属性测试；升级 `scripts/verify-machine.ps1` 增加 `[5/5]` TUN 零重启门禁（含 `-CheckTunIdle` 10 秒实机核验与 S0ix/S3 硬件核验指引）。
- **失败尝试（Failed Attempts）**：
  1. 首次运行 `golden_compat_test.go` 检出 `mihomo.yaml` 中 TUIC 常见字段 `heartbeat-interval` 与 `reduce-rtt` 未收录；在 `internal/convert/clash.go` 补齐映射后一次通过。
  2. `check-source.go` 检出 `compileDNS`（55 行）与 `registerInspection`（51 行）超 50 行上限；分别抽取 `compileDNSServers` 与将 `registerExitInspection` 移入 `registerExtraRoutes` 后清零。
- **预防措施（Prevention）**：
  新增 `golden_compat_test.go`、`workshop_compile_test.go`、`exit_probe_test.go`、`workshop_features_test.go`、`roundtrip_property_test.go` 及前端 `audit-fixes.test.mjs` 回归用例，并将工程铁律固化至 `docs/ENGINEERING_RULES.md` 与 `scripts/verify-machine.ps1`。

## 2026-12-01 — GitHub Actions `windows-latest` CI 在 16 分钟超时失败（8.3 短路径与提权管道 Accept 挂死）

- **症状（Symptom）**：
  自 `v0.3.0` 以来 GitHub Actions `windows-latest` 上的 `CI` 与 `Release` 工作流均在约 15–17 分钟处失败，日志显示 `internal/ipc` 超时（`panic: test timed out after 10m0s`，`TestServicePipeBlocksUnprivilegedCreatePipeInstance` 阻塞 9m58s）、`TestHashPeerVerifierAndTokenAuthWithoutSPKI` 认证失败，以及 `internal/wintrust` 中 `TestLockedFileRecordsFinalPathAndSameFileIdentity` 失败。
- **根因（Root Cause）**：
  1. GitHub Actions `windows-latest` 的 `%TEMP%` 使用 Windows 8.3 短路径（`C:\Users\RUNNER~1\...`），`QueryFullProcessImageName` 与 `t.TempDir()` 返回短路径，而 `GetFinalPathNameByHandle` 返回展开后的长路径（`C:\Users\runneradmin\...`）。`internal/ipc/peer_windows.go` 中的 `equalCanonicalPath` 与 `internal/wintrust/verify_windows_test.go` 未调用 `GetLongPathName` 统一长路径，导致真实短路径场景下路径比对误判。
  2. GitHub Actions runner 以管理员权限运行，`ServicePipeSDDL` 授予 `BA`（Builtin Administrators）`GA` 权限，因此 `TestServicePipeBlocksUnprivilegedCreatePipeInstance` 中无客户端连接的 `ln.Accept()` 不会因权限不足立即返回错误，而是无限阻塞直至触发 Go 10 分钟测试超时。
- **解决方案（Solution）**：
  1. `internal/ipc/peer_windows.go`：`equalCanonicalPath` 增加 `canonicalWindowsPath` 辅助函数，调用 `windows.GetLongPathName` 统一规范化 Windows 8.3 短路径与 `\\?\` 扩展前缀（同时修复真实用户含 8.3 短路径安装目录的客户端校验边界）。
  2. `internal/ipc/service_security_windows_test.go`：直接校验 `ServicePipeSDDL` 仅对授权用户授予 `0x12019b`（不含 `FILE_CREATE_PIPE_INSTANCE`）而非 `GA`，并将 `ln.Accept()` 置于带 250ms 超时关闭保护的 goroutine 中，兼容普通用户与提权管理员环境。
  3. `internal/wintrust/verify_windows_test.go`：通过 `windows.GetLongPathName` 展开 `t.TempDir()` 后再与 `first.finalPath`/`second.finalPath` 比对。
- **失败尝试（Failed Attempts）**：
  无（查看 Actions 失败日志后一次性定位全部 3 处根因并修复）。
- **预防措施（Prevention）**：
  所有涉及 Windows `GetFinalPathNameByHandle`、`QueryFullProcessImageName` 与 `t.TempDir()` 的路径比对必须经 `GetLongPathName` 规范化；涉及命名管道 ACL 阻塞行为的测试必须自带超时退出保护，避免在提权 CI runner 上挂死。


## 2026-12-02 — `v0.5.1` 审计复验 P0/P1 缺陷紧急止血修复

- **症状（Symptom）**：
  1. `[NEW-P0-1]` `LocalSystem` 规则集下载器与公网订阅拉取经本地 `MixedPort` 通道及首跳直连（`!redirected.Load()`）绕过 `Dialer.Control`，存在本机/内网 SSRF 风险。
  2. `[NEW-P0-3]` TCP 握手测速将 `Hysteria2` / `TUIC` / `WireGuard` 与链式 `Detour` 节点全部标为 `timeout`，点「清理超时」会永久误删主力节点。
  3. `[NEW-P0-4]` `Subs.SetFilter` 直接原地覆写删节点并叠加改名前缀，且漏清理规则/前置/额外入站引用；`Subs.Update` 遇上游下线被引用节点时报错阻塞更新。
  4. `[NEW-P0-5]` 概览页「活跃应用 Top 5」卡片读取仅在连接页挂载的 `conns.list`，实机恒空。
  5. `[NEW-P0-6]` Clash HTTP 数组型 `headers`、多 Peer WireGuard、带 `#订阅名` 片段的订阅 URL、`AnyTLS` 会话池参数及同订阅重名节点导入被拒或丢配置。
  6. `[NEW-P1-3..11]` NSIS `IfFileExists ... +2` 跨 `nsExec` 插件宏跳转错误且卸载漏删 `cache.db`；`cache.db` `LoadSelected` 覆盖默认组首节点；Beta 更新通道收不到正式版；设置页子弹窗点「完成」不自动落盘且漏 `isIntranet` 勾选框；连接页缺「总流量」排序列；`GroupDialog` 漏 `sourceSubIds`、`NodeEditorDialog` 抹除策略组 `detour`、`Nodes.SetAlias` 漏调 `reconfigure`；`independent_cache` / `StoreRDRC` 触发 `sing-box 1.14` 废弃警告；`spec.MaxBytes` / `ipc.MaxBodySize` 卡在 1 MiB。
- **根因（Root Cause）**：
  `v0.4.0`–`v0.5.0` 大体量特性叠加期缺少跨页面 Store 挂载契约测试、代理转发路径 SSRF 复核、不可变原始快照模型及 `sing-box` `deprecated.Manager` 门禁。
- **解决方案（Solution）**：
  1. 安全与 CI：封堵 `rulesets/download.go`、`rulesets/ssrf.go` 与 `app/subs_fetch.go` 本地代理通道与首跳 SSRF（`direct` 模式停用本地代理 + 公网主机 DNS 安全校验）；锁定 `.github/workflows/ci.yml` 全量 Action 40 位 SHA。
  2. 数据无损与兼容性：区分 `latencyValue.Source`（`http` vs `tcp`），TCP 测速跳过纯 UDP 与链式节点，限制 `PruneTimedOut` 仅清理 HTTP 实测超时节点；`savedSubscription` 持久化 `RawNodes` 快照实现无损可逆 `Subs.SetFilter` 与原始 `Tag` 迁移；`subs_migrate.go` 自动回退失效引用并记录 `Warnings`；`Nodes.SetAlias` 动态组变更时触发 `reconfigure`；打通数组 HTTP `headers`、Clash 多 Peer WireGuard、`#fragment` 订阅名、AnyTLS/Hy2 1.14 字段与同订阅重名去重；扩容 `MaxBytes` / `MaxBodySize` 至 4 MiB；清理 `independent_cache` 与 `StoreRDRC` 并新增 `deprecated_gate_test.go`。
  3. 运行态与 UI/安装器：由 `host.Snapshot` 直接聚合 `TopApps` 推给概览页 `TopAppsCard.svelte`；启动/热重载全量同步 `select` 分组覆盖 `cache.db` 旧选；Beta 更新并发比对 stable/beta 双清单取高 SemVer；`RestoreSystemProxy` 改用独立 `proxyMu` 免抢大锁；`netmon` 缓存 `FerryTun` LUID 并简化 `isCoreResponsive`；修复 `build/installer.nsi` 具名标签跳转、`--quit` 等待与卸载清 `cache.db`；设置页子弹窗改「保存并应用」自动落盘并补齐 `isIntranet`；补齐连接页「总流量」排序、`GroupDialog` `sourceSubIds`、`NodeEditorDialog` 策略组 `detour`、虚拟网格 `--grid-cols` 与虚拟规则表定位滚动及 `wails.ts` 运行时解析。
- **失败尝试（Failed Attempts）**：
  1. 初版 `#fragment` 订阅名提取被 `profileTitle` 对空头返回默认名 `"手动导入"` 掩盖，以及前端 `subs-view.ts` 预检仍拦截 `#`，已双端同步修正并补测。
  2. 扩容 `spec.MaxBytes` 至 4 MiB 后旧单测 `TestSubsRejectsCombinedConfigurationTooLargeWithoutChangingState` 批量节点大小低于 4 MiB，已同步提升测试批量至超过 4 MiB 验证上限边界。
- **预防措施（Prevention）**：
  已将上述三条教训沉淀为 `docs/ENGINEERING_RULES.md` 铁律五，并纳入 `deprecated_gate_test.go`、Go 回归单测与无头 Chromium 冒烟测试常绿门禁。

## 2026-12-02 — 安全权限与稳定性兼容性深度加固（SSRF 重绑定根除、加密 DNS 引导、IPv6 防漏、`sing-box 1.14` 零废弃、真有序 Fallback、实网 `direct_fragment` 与 IPC 孤儿 TUN 防护）

- **症状（Symptom）**：
  1. `[NEW-P0-1 深化]` `rulesets.Manager` 走 `127.0.0.1:MixedPort` 拉取自定义规则集仍经由 `sing-box` 路由表（含 `ip_is_private -> __direct`），遭遇 0-TTL DNS 重绑定时可令 `LocalSystem` 直连本机/内网；`subs_fetch.go` 在存在 `HTTP_PROXY`/`HTTPS_PROXY` 环境变量时跳过 `Dialer.Control` 且未校验目标主机公网 DNS。
  2. `[NEW-P1-9]` 域名型远程 DoH 引导仍退化为明文 `udp://223.5.5.5` 易遭污染；`ipv4_only` 模式省略 TUN IPv6 捕获导致双栈网络下 WebRTC/BT 裸 IPv6 旁路泄漏。
  3. `[NEW-P1-8]` 出站节点携带 `"domain_strategy"` 触发 `sing-box 1.14` `legacy-domain-strategy-options` 废弃警告；自定义纯 IP `.srs` 规则集用于 FakeIP 模式 `DNS.Rules` 时缺乏前置友好拦截。
  4. `[NEW-P1-1]` `fallback` 组编译为 `urltest (tolerance: 5000)` 违背主备优先级顺序且无法在主节点恢复后平滑回切。
  5. `[NEW-P1-2]` `direct_fragment` 缺少 `tls_record_fragment: true`、漏拦 `UDP 443` QUIC 且直连拨号走 `__dns_direct` 拿到 GFW 污染假 IP。
  6. `[STB-2..3 / STB-9 / 兼容性]` 瞬时 SCM 查询失败触发 `dropServiceClient` 清零 `svcActive`，导致退出时 `Router.Close` 漏停运行中的服务态内核并遗留孤儿 `FerryTun`；`host/inspection.go` 参数校验返回普通 `error` 未透传 `ipc.UserError`；`netmon.ClassifyVirtualAdapter` 缺少 Cisco AnyConnect / 深信服 EasyConnect & aTrust / GlobalProtect / FortiClient 企业 VPN 识别；含 `xhttp-opts` 的 Clash `xhttp` 节点被外层未知字段校验提前截胡，未能提示 XHTTP 专属跳过说明。
- **解决方案（Solution）**：
  1. `internal/core/rulesets/{manager,download}.go`、`internal/core/host/{rulesets,instance,lifecycle,api}.go`、`internal/app/subs_fetch.go`：为 `rulesets.Manager` 引入 `SetProxyDialer`，由 `Host` 直接解包 `adapter.OutboundGroup` 拨号至活跃远端代理出站并显式拒绝 `direct`/`block`/`dns` 叶子出站，彻底绕过 `__mixed` 路由表杜绝 `LocalSystem` DNS 重绑定 SSRF；`subs_fetch.go` 在 `Transport.Proxy` 钩子内对显式代理与环境变量代理全路径执行 `verifyPublicSubHostDNS`。
  2. `internal/core/compile/{dns,compile,routing}.go`：当 `DNS.Direct` 为 IP 型服务器时直接复用 `__dns_direct` 作为域名型 DNS 引导解析器，需额外 `__dns_bootstrap` 时亦采用加密 DoH `https://223.5.5.5/dns-query`；`ipv4_only` + TUN 保留 `fdfe:dcba:9876::1/126` 接管路由并在 `BuiltinLANRuleID` 后注入 `ip_version: 6 -> reject`（同步对齐 `CompiledRuleMeta`），阻断双栈公网 IPv6 旁路泄漏且保持 FakeIP 纯 IPv4。
  3. `internal/core/compile/outbound.go` & `internal/core/host/rulesets.go`：将出站遗留 `domain_strategy` 迁移为 `sing-box 1.14` `domain_resolver` 结构并扩充 `deprecated_gate_test.go` 零废弃门禁；在 `loadRuleSets` 递归检查 `.srs` 编译态 `IPSet`/`SourceIPSet`/`DomainMatcher`/`AdGuardDomainMatcher`，启动前以清晰 `userError` 拦截含 IP 条件的规则集用于 `DNS.Rules`。
  4. `internal/core/compile/outbound.go` & `internal/core/host/{fallback,instance}.go`：将 `fallback` 编译为 `selector`（默认 `Members[0]`），新增 `fallbackState` 有序健康探针监督器，严格按序故障递补并以 2 次连续健康滞回防抖回切高优先级节点。
  5. `internal/routing/{build,resolve}.go` & `internal/core/compile/routing.go`：`direct_fragment` 同时启用 `tls_fragment` 与 `tls_record_fragment`，自动前置同条件 `UDP 443 -> reject`（屏蔽 QUIC 秒回退 TCP）与 `__dns_remote` 干净解析规则，并保持 `CompiledRuleMeta` 1:1 对齐。
  6. `internal/ipc/router{,_lifecycle}_windows.go`、`internal/core/host/inspection.go`、`internal/netmon/types.go`、`internal/convert/clash.go`：新增 `svcOwned` 追踪防止瞬时 SCM 抖动后 `Router.Close` 遗留孤儿服务 TUN；将 `host/inspection.go` 校验错误封装为 `userError`；补齐主流政企 VPN 虚拟网卡分类；提前拦截 Clash `xhttp`/`splithttp`（含 `xhttp-opts`）给出精准中文跳过提示。
- **失败尝试（Failed Attempts）**：
  1. 初版 `ruleSetAllowedForDNS` 仅检查 `DefaultHeadlessRule.Domain`/`IPCIDR` 字符串字段，误拒了合法二进制 `.srs` 域名规则集；查验 `option.DefaultHeadlessRule` 源码后补齐检查编译态 `DomainMatcher`/`AdGuardDomainMatcher`/`IPSet`/`SourceIPSet`，正反用例全部通过。
  2. `check-source.go` 检出 `startInstanceOnce`（51 行）与 `clashDraft`（52 行）超 50 行上限，分别抽取 `defaultProxyTagForSpec` 与 `validateClashKeys` 后清零。
- **预防措施（Prevention）**：
  新增 `TestNEWP01ProxyDialerEnforcesSSRFAndBypassesLocalMixedRouter`、`TestNEWP01EnvProxyStillBlocksNonPublicDNS`、`TestResolveSafeProxyOutboundRefusesDirectAndBlock`、`TestCompileDomainRemoteDNSReusesEncryptedIPDirectAsBootstrap`、`TestCompileIPv4OnlyCapturesAndRejectsPublicIPv6AndOmitsFakeIPv6`、`TestDNSRuleRejectsPureIPCustomRuleSetBeforeBoxStart`、`TestNEWP11OrderedFallbackFailoverAndHysteresisRecovery`、`TestRouterCloseStillStopsServiceAfterTransientSCMDrop`、`TestClassifyVirtualAdapterIncludesEnterpriseVPNs` 与 `TestClashXHTTPWithOptsProducesClearSkipReason` 回归门禁。

## 2026-12-02 — `v0.6.0` 迭代交付（`sing-box 1.14` 乐观 DNS、ShadowTLS/Snell 协议、强粘性 Fallback 切换、机场订阅元信息与列表/配置包收尾）

- **交付内容（Summary）**：
  1. **`sing-box 1.14` 乐观 DNS 与新协议注册**：`compile/dns.go` 开启 `"optimistic": true` 零延迟乐观 DNS 缓存（经 `deprecated_gate_test.go` 验证零废弃警告）；`boxinclude/registry.go`、`spec/policy` 与 `convert` 完整打通 `ShadowTLS`（v1/v2/v3）与 `Snell`（v4/v6，含 `obfs-opts`）导入、净化校验、Clash 导出与真实 `box.New` 编译。
  2. **真·有序故障转移策略双模式**：为 `spec.Group` / `app.Group` / `GroupDialog.svelte` 增加 `stickyFallback` 开关，支持在「主节点连续 2 次健康自动回切」与「强粘性保持直至当前备份节点断连（防 AI 会话中途换 IP）」间自由切换。
  3. **机场订阅完整元信息**：`subs_fetch.go` / `subs_url.go` / `SubCard.svelte` 新增 `Content-Disposition` UTF-8 文件名回退、`profile-web-page-url`（官网/续费）、`support-url`（客服支持）公网安全校验链接与 `announce`（兼容 `base64:`）公告展示。
  4. **剩余体验与虚拟列表缺陷收尾**：`pack.go` `PreviewPack` 补充同 ID 自定义 DNS 服务器合并提示；`virtual.ts` 新增 `variableVirtualRange` 与 `estimateLogRowHeight` 修复多行日志虚拟滚动高度漂移；`RulesTable.svelte` 在 >80 条虚拟滚动拖拽时保留隐藏锚点防止滚出视窗中断拖拽；`ImportTiles.svelte` 补齐 `:active` 按压缩放微交互。
  5. **版本迭代至 `v0.6.0`**：同步升级 `internal/release/version.go`、`scripts/{build,test,package}.ps1`、`build/installer.nsi`、`.github/workflows/ci.yml` 与 `docs/plan/api.md`（按用户要求暂不更换 `.keys/release-ed25519.key`）。

## 2026-12-02 — `v0.7.0` 迭代交付（隐私防护盾、AI/开发者专属分流、纯 Go UWP 回环豁免、企业 VPN 物理网卡绑定与 FakeIP 排除列表）

- **交付内容（Summary）**：
  1. **Schema 与 `sing-box` 编译器扩展**：在 `spec` 与 `compile` 落地 `RouteOptions`（`BlockQUIC`、`BlockWebRTC`、`DefaultInterface`）、`Tun.DNSMode`（`hijack/native/disabled`）、`DNS.FakeIPFilter`（在 FakeIP 捕获前直连返回真实 IP）与目录通配符自动归一（`D:\SteamLibrary\` -> `D:\SteamLibrary\*`），全量通过真实 `box.New` 与零废弃警告门禁（`v070_compile_test.go`）。
  2. **AI & 开发者专属分流包**：扩充社区规则集 `gemini` / `perplexity` / `xai` 与 `ag-ai-dev` 进程组（Cursor / Windsurf / Antigravity / Claude Code / Codex / VS Code / Git / gh）；懒人分流预设新增「AI 专属固定地区粘性分组（排除 HK/CN）」与「推荐 FakeIP 排除列表」开关。
  3. **隐私泄漏自检与零 CGO UWP 回环豁免**：新增 `internal/uwp` 纯 Go 调用 `firewallapi.dll` 管理 UWP AppContainer 回环豁免，并在 `internal/app/leak_inspector.go` 实现并发直连/代理 IPv4 & IPv6 出口比对与 DNS/TUN/QUIC/WebRTC 态势自检（`PrivacyLeakDialog.svelte`、`UwpLoopbackDialog.svelte`）。
  4. **企业 VPN 共存与前端设置完善**：新增 `System.PhysicalInterfaces` 与 `System.DefaultFakeIPFilter`；在设置页 `NetworkRows`、`TunRows`、`DnsRows` 与规则页 `LazyPresetDialog`、`RuleEditor`、`AppGroupDialog` 全量接入 `v0.7.0` 能力并保持无未公布系统调用（全部用户点击触发）。
  5. **版本迭代至 `v0.7.0`**：同步升级 `internal/release/version.go`、`scripts/{build,test,package}.ps1`、`build/installer.nsi`、`.github/workflows/ci.yml` 与 `docs/plan/api.md`（按用户要求继续保留现有 `.keys/release-ed25519.key`）。

## 2026-12-02 — `v0.8.0` 迭代交付（`sing-box 1.14.7`、Windows TLS 引擎、自动 DHCP 内网分流 DNS 与沙箱化 SHA-256 锁定 `xray-core` 桥接辅核）

- **交付内容（Summary）**：
  1. **内核升级与原生 TLS 引擎**：升级 `github.com/sagernet/sing-box` 至最新稳定版 **`v1.14.7`**（`v1.15.0` 上游尚处 alpha 阶段，稳定版继续零废弃警告通过 `deprecated_gate_test.go`）；在 `spec/policy` 开放 `tls.engine: "go" | "windows"`。
  2. **沙箱化 + SHA-256 锁定 `xray-core` 桥接辅核**：新增零依赖 [verify.go](internal/xraypin/verify.go) 与 [internal/core/xraybridge](internal/core/xraybridge/manager.go)，全面支持 `XHTTP / SplitHTTP`（URI 与 Clash YAML `xhttp-opts`）与 `VLESS-Encryption` 节点导入、导出、节点 `Xray` 徽标提示及运行时自动桥接；安全边界包含：强制 64 位 SHA-256 常时比对、禁止 UNC/相对路径/符号链接、配置与随机 24 字节回环 SOCKS5 凭据仅走 `stdin` 不落盘、Windows Job Object `ACTIVE_PROCESS=1` 禁止派生子进程 + `KILL_ON_JOB_CLOSE` + UI 隔离，未启用桥接时混合订阅安全降级不阻塞启动。
  3. **自动 DHCP 内网分流 DNS**：新增纯 Go [dhcp_windows.go](internal/netmon/dhcp_windows.go) 枚举活跃非 Ferry 网卡的私有 DHCP/VPN DNS 服务器与搜索后缀，开启 `autoDhcpDns` 后在启动/热重载时自动注入 `__dns_dhcp_<n>` 分流规则于 FakeIP 之前，并提供设置页按需检测按钮。
  4. **前端 UI 与版本发布**：新增 [XrayBridgeDialog.svelte](frontend/src/pages/settings/XrayBridgeDialog.svelte)、更新 [NetworkRows.svelte](frontend/src/pages/settings/NetworkRows.svelte) / [DnsRows.svelte](frontend/src/pages/settings/DnsRows.svelte) / [NodeCard.svelte](frontend/src/pages/nodes/NodeCard.svelte)，升级版本至 **`0.8.0`** 并同步更新 `README.md`、`docs/plan/api.md` 与 GitHub Release。

## 2026-12-06 — `v1.0.0` 正式版安全与服务稳定性修复、~20 MB 内存治理及核心功能补齐

- **症状（Symptom）**：
  1. `[P0-TUN-LOOP]` 服务态开启 TUN 并同时使用 `XrayBridge`（`XHTTP`/`VLESS-Encryption`）时，`xray.exe` 向外发起的出站流量被 `FerryTun` 再次捕获回灌给 `sing-box` -> `127.0.0.1` 桥接端口，形成 100% CPU 无限回环死锁；且桥接节点若配置 `detour` 会被错误附加到 `127.0.0.1` 回环 SOCKS5 出站上。
  2. `[P0-EOP]` `FerryCore` 系统服务以 `NT AUTHORITY\SYSTEM` 身份直接派生用户指定路径的 `xray.exe`，若攻击者持有或替换匹配的二进制，可获得 `LocalSystem` 权限。
  3. `[P0-SVC]` `StartWindowsService` 遇到 SCM 2s 自动重启窗口返回 `ERROR_SERVICE_ALREADY_RUNNING` 或处于 `StopPending` 时误判失败回退至用户态；`System.UninstallService` 先设置 `SetMaintenance(true)` 导致卸载前无法停核且卸载后 `Tun.Enabled` 残留卡死；`winsvc.Uninstall` 漏删 `ProgramData\Ferry\cache.db`；`Router.Close` 受瞬时 `badUntil` 冷却影响可能跳过停机遗留孤儿 `FerryTun`。
  4. `[P1-LEAK]` TUN 透明接管运行但未同时开启 WinINet 系统代理时，`System.InspectLeaks` 观察到直连探测与代理探测均为同一非 CN 代理出口 IP，误报为红色 `leak`。
  5. `[P1-MEM]` 常驻运行期间 `ferry-core.exe` 加载 `geosite-cn`/`geosite-non-cn`/`geoip-cn` 后工作集稳定在 `~27 MB`，且热重载对已校验 `.srs` 重复做 zlib 全量解压与正则编译；`Ferry.exe` 默认未开启真轻量模式导致隐藏托盘时仍驻留百兆级 WebView2 渲染进程。
  6. `[P1-UX & CI]` 缺少「启动时自动运行内核（`autoStartCore`）」、轻量模式下托盘无法直接切换 TUN 或复制终端代理环境变量、设置页缺少一键复制 `PowerShell/CMD/Bash` 代理环境变量按钮；`.github/workflows/release.yml` 签名步骤漏传 `FERRY_RELEASE_KEY_PASSPHRASE` 环境变量。
- **根因（Root Cause）**：
  1. `compile/routing.go` 未将受控辅核 `XrayBridge.BinaryPath` 纳入最高优先级直连豁免；`xraybridge` 仅施加了 Job Object 而未对 `LocalSystem` 进程令牌做特权剥离与低完整性降权。
  2. 服务状态切换缺少对 SCM 异步状态转换（`StopPending` / `ALREADY_RUNNING`）及维护护栏时序的完整建模；隐私自检未把 `ServiceMode && Tun.Enabled` 识别为合法全局接管态。
  3. Go 默认 `GOGC=100` 且缺少 `GOMEMLIMIT` 与 OS 工作集归还机制，`.srs` 元数据缓存未复用于启动读取路径，`InlineOptions` 原始字节切片在 `box.New` 后仍被闭包/栈引用，且 `Lightweight` 默认值为 `false`。
- **解决方案（Solution）**：
  1. **路由防环、低完整性沙箱与服务加固**：`internal/core/compile/{routing,outbound}.go` 在 `clash_mode: global` 前注入不区分大小写的 `process_path_regex -> __direct` 豁免 `xray.exe`（与 `CompiledRuleMeta` 1:1 对齐）并忽略回环桥接 `detour`；`internal/core/xraybridge/sandbox_windows.go` 在 `LocalSystem` 下通过 `CreateRestrictedToken(DISABLE_MAX_PRIVILEGE | LUA_TOKEN)` + **Low Integrity (`S-1-16-4096`)** 降权派生子进程并限制 Job 内存 `64 MiB`；修复 `service_status_windows.go`、`router_lifecycle_windows.go`、`winsvc_windows.go`、`app/service.go`、`app/leak_inspector.go`、`cmd/ferry-core/adapter.go` 与 `.github/workflows/release.yml`。
  2. **~20 MB 内存治理**：新增零内核依赖 `internal/memctl`（Core `GOGC=35, GOMEMLIMIT=16MiB`、GUI `GOGC=40, GOMEMLIMIT=14MiB`、`FreeOSMemory` + `SetProcessWorkingSetSizeEx(-1, -1)` 合并回收与 30s 后台修剪）；`rulesets/{validation,manager}.go` 缩小解压切片作用域并对已校验 `.srs` 启用 `readVerifiedSRS` 快路径；`host/instance.go` 在 `box.New` 后立即清零 `options`；默认启用 `Lightweight: true`（含旧会话 `LightweightInit` 一次性迁移）、隐藏窗口释放遥测缓存并精简 WebView2 启动参数。实测 `ferry-core.exe` 挂载三大规则集并压测后工作集由 `27.11 MB` 降至 **`4.44 MB`（静置）/ `~10–14 MB`（活跃）**，双进程托盘驻留总工作集稳定低于 **20 MB**。
  3. **`v1.0.0` 核心功能补齐**：全链路打通 `autoStartCore`、升级动态系统托盘控制器（实时端口状态、单选模式、系统代理与 TUN 勾选框、重启内核、一键复制 PowerShell 代理命令）以及设置页 `PowerShell / CMD / Bash` 终端环境变量一键复制。
- **失败尝试（Failed Attempts）**：
  1. 初版尝试在 `Connections.Pause(true)` 中直接清空 `inspection.previous`，导致恢复订阅后 `TestTelemetryDeltasPauseAndLogExport` 丢失暂停期间关闭连接的 `removed` 差量；遂回退 `Pause(true)` 清理逻辑，改为仅在窗口隐藏至托盘时由 `Session.ReleaseHiddenCaches()` 释放缓存。
  2. 宿主机虚拟内存剩余较低（`< 350 MB`）时直接并发编译加上 `-gcflags="all=..."` 触发标准库重编 OOM，改用默认编译缓存配合 `-p 1` / `GOMAXPROCS=2` 稳定通过，并将 `tun_heal_test.go` 固定 90ms 睡眠升级为带超时轮询 + 防重入静置断言以消除高磁盘负载下的偶发抖动。
- **预防措施（Prevention）**：
  新增 `v100_compile_test.go`、`xraybridge_v100_test.go`、`v100_service_test.go`、`v100_fixes_test.go`、`memctl_test.go`、`tray_windows_test.go` 及前端 `audit-fixes.test.mjs` `v1.0.0` 回归用例，纳入 `scripts/test.ps1` 与 `scripts/verify-machine.ps1` 全量门禁。

## 2026-12-09 — 实机点击「修复服务」失败、非提权 GUI 校验服务内核被 `ACCESS_DENIED` 阻断及自检/基准脚本误导报错

- **症状（Symptom）**：
  1. 在宿主机运行新版 `bin\Ferry.exe` 点击「修复服务」时，UAC 放行后提示 `系统服务操作失败，请检查管理员权限或杀毒软件拦截`，`FerryCore` 停留在旧版且无法启动（系统事件日志出现 `7031` 异常终止与 `7009` 启动超时）。
  2. 运行 `.\scripts\verify-machine.ps1 -CheckTunIdle` 报错 `Installed GUI hash or diagnostic capability is unavailable. Use a matching diagnostic-capable build.`。
  3. 运行 `.\scripts\bench-webview-mem.ps1 -TargetPid (Get-Process Ferry).Id` 在 Ferry 未运行或以管理员权限运行而终端未提权时报错 `Specify one identifiable Ferry GUI using -TargetPid and/or -ExpectedExe.`。
- **复现步骤（Reproduction）**：
  1. 宿主机 `C:\ProgramData\Ferry` 与 `C:\ProgramData\Ferry\service` 存在非特权用户写 ACE（如资源管理器“继续”或历史安装留下的 `(A;OICI;FA;;;S-1-5-21-...-1000)`），在普通用户权限启动新版 `bin\Ferry.exe` 并点击「修复服务」。
  2. 在 `C:\ProgramData\Ferry` / `service` 严格锁定为 `SY/BA` 专用目录后，由普通用户态 `Ferry.exe` 连接 `FerryCore` 命名管道执行 `WinPeerVerifier.VerifyServer`。
  3. 在服务仍绑定旧版 `D:\Program Files\Ferry\Ferry.exe` 时执行 `verify-machine.ps1 -CheckTunIdle`，或在 `Ferry.exe` 未启动/提权启动时在普通终端执行 `bench-webview-mem.ps1`。
- **根因（Root Cause）**：
  1. `internal/core/winsvc/maintenance_windows.go` 的 `prepareDirectories` 仅在新建目录时设置受保护 DACL，对已存在但 ACL 受损的 `C:\ProgramData\Ferry` / `service` 直接调用 `ipc.VerifyInstallTree` 导致「修复服务」无法自我修复权限；同理 `service_files_windows.go` 对已存在受损文件直接拒绝；`registration_windows.go` 在服务崩溃重启循环期间因 PID/状态漂移触发 `errOriginalChanged`。
  2. `internal/ipc/peer_windows.go` 的 `VerifyServer` 改为调用 `wintrust.Open` 后，`wintrust.lockDirectories` 对每个父目录（包括 `SY/BA` 专用的 `C:\ProgramData\Ferry` 与 `C:\ProgramData\Ferry\service`）调用 `CreateFile(FILE_TRAVERSE|FILE_READ_ATTRIBUTES)`，普通用户进程因缺少目录读属性权限被 Windows 返回 `ERROR_ACCESS_DENIED (5)`（而直接打开具只读 ACE 的 `ferry-core.exe` 可经 `SeChangeNotifyPrivilege` 正常通过并由 `GetFinalPathNameByHandle` 核验内核规范路径）。
  3. 因修复服务失败，`auth.json` 仍绑定不含 `--ferry-service-diagnostic-v1` 的旧版 `Ferry.exe`；且 `scripts/tun-idle.ps1` 与 `scripts/webview-sample.ps1` 未区分“哈希失配 vs 旧版本”或“进程未运行 vs 提权导致 `ExecutablePath` 不可读”。
- **解决方案（Solution）**：
  1. `internal/core/winsvc/{maintenance,service_files,registration}_windows.go`：对显式管理动作（`install-service` / `repair-service` / `uninstall-service`，不包含需信任旧 `service-meta.json` 的 `refresh-installed-service`）在确认无重解析点后自动经 `ProtectDataDir` / `ProtectClientAuthDir` / `ProtectAdminFile` 修复受损 ACL 并复验 `VerifyInstallTree`；`stopOriginal` 保留配置与 DACL 不变性检查并经 `stableStatus` 容忍受损服务崩溃重启。
  2. `internal/wintrust/{directories,file,verify}_windows.go` & `verify_other.go`、`internal/ipc/peer_windows.go`：新增 `wintrust.OpenFile`（保持 `FILE_SHARE_READ` 排他锁、`FILE_FLAG_OPEN_REPARSE_POINT` 与内核 `GetFinalPathNameByHandle` 规范路径核验，不强行打开 `SY/BA` 专用祖先目录），由普通用户态 `VerifyServer` 调用；`VerifyClient` / Xray / 更新器继续使用锁定完整祖先目录链的 `wintrust.Open`。
  3. `scripts/tun-idle.ps1` & `scripts/webview-sample.ps1`：在不放宽任何校验的前提下，输出明确的 `auth.json` 路径/版本原因与未启动/跨提权排查指引。
- **失败尝试（Failed Attempts）**：
  无（通过 `icacls`/`Get-Acl`、Windows 事件日志与 `CreateFile` 探针直接定位全部根因）。
- **预防措施（Prevention）**：
  新增 `TestOpenFileLocksAndVerifiesCanonicalPath`、`TestVerifyServerOpenFileChecksHashAndHoldsLock`、`TestCanRemediateACLPolicy` 及 `scripts/tests/webview-benchmark.ps1` 提权/空进程错误提示回归用例。

## 2026-12-10 — GitHub Actions `windows-latest` 在 `pwsh` 7.5 环境变量还原与非隔离 8.3 短路径下 `CI` / `Release` 失败

- **症状（Symptom）**：
  1. `CI` 工作流在 `windows-latest`（`pwsh` 7.5 / .NET 9）运行 `scripts/tests/isolated-gate.ps1:79` 时报错 `Leaked environment FERRY_SMOKE_DIST`（本机 Windows PowerShell 5.1 正常通过）。
  2. `Release` 工作流非隔离执行 `scripts/package.ps1` 时，在 `TestInstallUpdateVerifiesDigestLaunchesInstallerAndBlocksTampering`（`updater_install_test.go:114`）与 `TestVerifyBinaryEnforcesSHA256AndRejectsUnsafePaths`（`xraybridge_test.go:42`）失败。
- **复现步骤（Reproduction）**：
  1. 在 .NET 9 驱动的 `pwsh` 7.5 环境下执行 `.\scripts\test.ps1 -Isolated -Version 1.1.0-alpha.1-ci`。
  2. 在 `%TEMP%` 为 Windows 8.3 短路径（如 `C:\Users\RUNNER~1\AppData\Local\Temp`）的环境下直接执行 `go test ./internal/app ./internal/core/xraybridge`。
- **根因（Root Cause）**：
  1. PowerShell 调用 `[Environment]::SetEnvironmentVariable($name, $null)` 时会将 `$null` 隐式转为 `[string]` 空串 `""`。在 .NET Framework 4.8（PS 5.1）中空串会被当作删除变量，但在 .NET 9（`pwsh` 7.5）中空串会创建一个值为 `""` 的环境变量，导致原先未设置（`$null`）的 `FERRY_SMOKE_DIST` 被写回为 `""` 并触发 `"" -cne $null` 泄漏告警。
  2. `updater_install_test.go` 与 `xraybridge_test.go` 直接将 `t.TempDir()`（保留 8.3 短路径 `RUNNER~1`）与 `wintrust.Open().FinalPath()`（`GetFinalPathNameByHandle` 展开后的长路径 `runneradmin`）做字面相等比对；而 `release.yml` 未像 `ci.yml` 一样通过 `test.ps1 -Isolated` 重写长路径临时目录。
- **解决方案（Solution）**：
  1. `scripts/test.ps1`、`scripts/gate-isolation.ps1`、`scripts/verify-machine.ps1`：恢复原本为 `$null` 的环境变量时统一使用 `Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue`，避免跨 PS 5.1 / `pwsh` 7.5 语义漂移。
  2. `internal/app/updater_install_test.go` & `internal/core/xraybridge/xraybridge_test.go`：先通过 `filepath.EvalSymlinks` 展开规范长路径再以 `strings.EqualFold` 比对 `FinalPath()`。
  3. `.github/workflows/release.yml`：对齐 `ci.yml`，先运行 `test.ps1 -Isolated` 输出至 `$env:RUNNER_TEMP\ferry-release-bin`，再运行 `package.ps1 -SkipBuild -Force`。
- **失败尝试（Failed Attempts）**：
  无（查看 GitHub Actions 失败日志后一次性定位两处跨运行时/短路径根因）。
- **预防措施（Prevention）**：
  所有 PowerShell 脚本恢复可能未定义的环境变量时一律显式判断 `$null` 并用 `Remove-Item Env:<Name>` 删除；所有将 `t.TempDir()` 与 `wintrust` `FinalPath()` 比对的测试均统一经 `filepath.EvalSymlinks` 规范化。

## 2026-12-10 — GitHub Actions `windows-latest` 缺少 `makensis` 导致 `Release` 缺少安装包及无头浏览器冷启动偶发超时

- **症状（Symptom）**：
  1. `Release` 工作流第 7 步 `package.ps1` 通过全部测试但打印 `Note: makensis not found; skipped NSIS installer`，导致第 8 步报 `Missing installer: dist/Ferry-1.1.0-alpha.1-windows-amd64-setup.exe`。
  2. `CI` 工作流在冷启动 `windows-latest` 上执行 `tests/smoke/plain-browser.mjs` 时偶发超时报 `Error: 浏览器没有给出调试端口`（`harness.mjs:141`）。
- **根因（Root Cause）**：
  1. GitHub Actions `windows-latest`（`windows-2025` 镜像）不再预装 NSIS，`ci.yml` 与 `release.yml` 未显式安装 `nsis`。
  2. `frontend/tests/smoke/harness.mjs` 仅等待 10 秒（100×100ms）且未传 `--disable-gpu` 或冷启动重试，云端 Windows runner 首次冷启动无头浏览器耗时易超 10 秒。
- **解决方案（Solution）**：
  1. `.github/workflows/ci.yml` & `.github/workflows/release.yml`：新增 `Ensure NSIS (makensis) is installed` 步骤，缺省时通过 `choco install nsis -y --no-progress` 安装并将目录写入 `GITHUB_PATH`。
  2. `frontend/tests/smoke/harness.mjs`：增加 `--disable-gpu`、将调试端口等待窗口提升至 30 秒并在首启早退/超时时清理临时配置后重试一次。
- **失败尝试（Failed Attempts）**：
  无（查看 GitHub Actions 实时日志后一次定位并修复）。
- **预防措施（Prevention）**：
  CI 与 Release 流水线不再依赖 runner 镜像隐式预装 NSIS，而是在构建前显式断言 `makensis` 版本并注入 `GITHUB_PATH`。

## 2026-12-14 — 纯 TUN 模式（不开系统代理）无法播放 YouTube 视频、首次安装需先下载规则集才能启动内核及环境过度防御优化

- **症状（Symptom）**：
  1. 开启「系统代理」时 YouTube 视频正常播放，但**只开启 TUN 模式（关闭系统代理）**时打开 YouTube 网页后视频一直转圈或报播放错误。
  2. 全新安装或离线/国内未翻墙环境下配置分流规则或应用「一键分流预设」后点击开启内核，提示 `离线规则集缺失或无效，请在规则集页面下载后重试`，形成“不开内核无法连 GitHub 下载规则、不下载规则又开不了内核”的死锁。
  3. 便携版移动目录、Scoop（`current` 目录 Junction）安装、无代理离线后台每分钟重试规则集、IPC 突发并发瞬时 `429 内核忙`、导入常规 `generate_204` 订阅测速地址误报替换警告以及命名管道深链转发单向立即关句柄在高并发负载下偶发丢信号。
- **根因（Root Cause）**：
  1. **FakeIP `HTTPS`/`SVCB` 记录穿透 + `ResolveBefore` 国内 DNS 污染 + 纯 TUN 浏览器 QUIC 黑洞**：
     - 不开系统代理时，浏览器对 `www.youtube.com` 与 `rr*---sn-*.googlevideo.com` 并发查询 `A`/`AAAA` 与 `HTTPS`（DNS Type 65）。原 `compileDNS` 仅将 `A`/`AAAA` 路由至 `__dns_fakeip`，`HTTPS` 查询穿透至 `__dns_remote` 返回真实 `ipv6hint`/`ipv4hint`、`ech` 与 `alpn="h3"`，导致浏览器直连裸 IPv6/IPv4 UDP 443，绕过 FakeIP 域名映射且撞上无 IPv6 出口或 TCP-only/UDP 限速节点的 QUIC 黑洞。
     - `internal/routing/resolve.go` 在 `Action == "direct"`（如 `GEOIP,cn,DIRECT` 预解析）时使用国内 `__dns_direct`（`223.5.5.5`）解析未命中前置域名规则的海外域名，导致 YouTube 域名向国内 DNS 泄露并写入 GFW 污染 IP。
     - `compile/routing.go` 的 `hijack-dns` 仅匹配嗅探 `protocol: dns`（未兜底 `__tun` 53 端口），且 `sniff` 超时仅 `100ms`。
  2. **缺乏安装包内置规则集与自定义规则集空集启动降级**：安装包与 `ferry-core.exe` 未预置 `.srs` 规则集，且 `host.loadRuleSets` 对任何 `os.ErrNotExist` 一刀切阻断启动。
  3. **环境防御与并发门禁过严**：`userpaths` 不支持相对路径与 `.portable`/`data` 便携目录；`gui_path_windows` 未在调用 `wintrust.Open` 前解析用户态父目录 Junction；`ipc/server.go` 仅 8 个零等待槽位；`subs_update.go` 失败回滚时间戳引发每 60s 无限重试；`deeplink_windows.go` 客户端写完即 `Close` 未等待服务端确认读取。
- **解决方案（Solution）**：
  1. **纯 TUN YouTube 秒播修复**：`compile/dns.go` 在 FakeIP（及 TUN `ipv4_only`）下对 `HTTPS`/`SVCB` 返回 `predefined NOERROR` 空应答（置于直连/内网/FakeIPFilter 绕过规则之后）；`routing/resolve.go` 预解析统一走无污染 `__dns_remote`；`compile/routing.go` 将 `sniff` 超时提升至 `300ms`、为 `__tun` 增加 TCP/UDP 53 端口劫持兜底，并在 TUN 开启且未开全局 `BlockQUIC` 时对 YouTube 媒体/API 域名（`googlevideo.com`、`youtube.com` 等）的 `UDP 443` 快速 `reject`，让浏览器 `<1ms` 无感回退至 TCP HTTP/2。
  2. **内置 14 份官方 `.srs` 规则集免下载开核**：通过 `scripts/sync-bundled-rulesets.ps1` 与 `internal/core/rulesets/bundled/manifest.json` 预置 4 个核心目录集 + 10 个社区分流预设集（共 278.5 KB），同时打包进 NSIS `setup.exe`（`$INSTDIR\rulesets\*.srs`）、便携版 `.zip` 与 `ferry-core.exe` `go:embed` 回退层（优先读取用户最新缓存且不掩盖损坏文件，自定义集严格绑定官方 URL）；未下载的全新第三方自定义规则集启动时注入 `.invalid` 空占位集并记录 `Warn` 日志放行。
  3. **性能优化与环境减防**：`Settings.applySettingsLocked` 改为结构化快速相等比较；IPC 升级为 16 槽位 + `1.5s` 有界排队准入（客户端每主机 8 连接）；前端 `ConnectionStream` 共享不可变零速率对象；后台规则集离线同步加入 `2m→30m` 指数退避；新增 `internal/userpaths` 支持便携模式、相对 `FERRY_CONFIG_DIR` 与 `KnownFolder` 回退；`gui_path_windows.go` 支持父目录 Junction 解析（保留末级 `.exe` 重解析点拦截与 `ProgramData` 严格边界）；标准 `generate_204` 测速 URL 免误报警告、`<1m` 测速间隔平滑钳制为 `1m`；`deeplink_windows.go` 增加 1 字节服务端确认握手。
- **失败尝试（Failed Attempts）**：
  初版未知自定义规则集占位使用零规则 `option.PlainRuleSet{}` 被 `sing-box 1.14.7` `box.New` 拒绝（要求 inline 规则集非空），随即改为单条 RFC 6761 保留域 `unfetched-ruleset.invalid` 占位规则后一次通过。
- **预防措施（Prevention）**：
  新增 `phase3_dns_test.go`、`phase3_routing_test.go`、`resolve_phase3_test.go`、`bundled_test.go`、`bundled_rulesets_test.go`、`installer_windows_test.go`、`settings_compare_test.go`、`path_policy_windows_test.go`、`probe_policy_test.go` 及 `userpaths` 全套回归单测，并通过 `scripts/package.ps1` 全标签与 NSIS 打包门禁。

## 2026-12-21 — `v1.2.0` 规则/内核/WebView2 内存深度治理、Proxifier 导入与应用选择器交付及防御性代码清理

- **核心优化与功能交付**：
  1. **规则系统、SRS 快路径与 PPX 线性化**：校验阶段预建 O(1) 索引并消除重复 `ExpandApps`/校验；`RuleSets.List()` 命中内置 `manifest.json` 精确 SHA-256 直走元数据快路径；离线 `TestRule` 改为请求内按需懒加载与 `defer Close` 复用（首条命中较规则集命中提速 7.3×）；修复未提交 Proxifier `.ppx` 导入的 O(N²) 克隆与规则归一化热点；支持运行中应用快选（`internal/winapps`）与单节点规则目标选择。
  2. **`ferry-core` 无回环 Clash 控制与软件内存治理**：关闭回环 Clash API HTTP 监听（`ExternalController: ""`）并消除 `log.Options.Observable` 与每秒 STW `ReadMemStats`，改为进程内直连 `trafficcontrol.Manager`/`clashmode.Manager`/`urltest.HistoryStorage` 并用 `runtime/metrics` 采样内存；`box.New` 后立即释放 `options` 内联规则集切片；非 FakeIP 省略 `bbolt` 并关闭 `StoreDNS`；修复 `app/logs.go` `trimLogs` 切片偏移重分配、清理过期延迟缓存、对齐服务 IPC `IdleTimeout`（5m）；在 `window_effects_windows.go` 加入 `trimAndReclaim` 并重置 `memctl.go` 活动检测基线，实机验证 `Ferry.exe` 冷启动私有工作集由 `8.60 MiB` 降至 `1.53–1.74 MiB`。
  3. **WebView2 与前端首屏/GPU/虚拟化减负**：修复 `--js-flags` 逗号语法静默失效（实机命令行确认生效）；显式传入 `Windows.Theme` 绕过 Wails v3.1.0 `SystemThemeChanged` 窗体强引用泄漏；补齐非轻量隐藏态裁剪 + EcoQoS，非概览空闲页轮询放宽至 3s；移除弹窗全屏 `backdrop-filter: blur(2px)`、`Sparkline` 缓存颜色渐变、前端冷启动 Overview 静态 JS 闭包缩减 33.0%（`SettingsPage` 缩减 60.7%）、`LogList` 缓存前缀和与零分配换行计数、`ImportPreviewList` 接入虚拟滚动；实机最小化 5s 双进程 + WebView2 合计私有工作集由 `23.84 MiB` 降至 `4.68 MiB`（-80.4%），冷启动 V8 堆仅 `2.68 MiB`。
   4. **实机验证与防御性代码清理**：全量 18/18 实机 E2E（真实 `Ferry-devtools.exe` + `ferry-core.exe` 零回环端口 + 4 份 `.srs` + 50 并发连接）通过后，在不削弱任何安全红线的前提下清理了 `Session.ReleaseHiddenCaches()`、`instance.externalController`、已退役 Clash HTTP 测试辅助、零调用包装函数、`RuleEditor.svelte` 死分支、`ImportDialog.svelte` 过期注释与 `harness.mjs` 临时沙箱开关，并复跑 `.\scripts\test.ps1 -Isolated`（307 单测 + 576 冒烟 + 全标签 Go 测试 + 三大发版门禁）100% 通过。

## 2026-12-24 — TUN/系统代理双模式休眠唤醒、关闭后 DNS 残留、代理残留、崩溃恢复与连接遥测/内核性能治理

- **症状（Symptom）**：
  1. 关闭应用/停止内核或 TUN 启停失败时，存在服务启动丢响应导致退出未停后台 `FerryCore`（`FerryTun` + WFP 53 端口阻断持续劫持 DNS）、慢连接拖延 `box.Close()` 超出 3 秒停机预算、以及关闭 TUN 后 Windows `Dnscache` 残留 FakeIP 的风险。
  2. 异常路径存在系统代理残留：`Core.Stop` 在远端确认停止前清零 `desired`、`Core.Restart` 停核成功但重启失败不关系统代理、`replaceRunning` 修改 `MixedPort` 未迁移系统代理且回滚失败不清理代理、`RecoverCore` 恢复选择失败遗留半启动核心、WinINet `InternetSetOptionW` 偶发失败无重试。
  3. 睡眠唤醒、网络接口重建或路由短暂变更后，系统代理模式完全跳过刷新；TUN 模式持 `Session.mu` 阻塞最长 15 秒冻结 UI，若处于冷却期或网络指纹尚未完整，恢复事件被消耗导致后续断网，且重启失败未清理 Ferry 自有系统代理。
  4. `FerryCore` 服务崩溃并被 SCM 重启换新 PID（`stopped`）后，`Router.observeService` 因旧 `ownerPID` 不匹配永久返回 `errUnconfirmedService` 锁死启停；IPC HTTP handler 与核心入口缺少 panic 恢复与崩溃兜底停核。
  5. 连接检查列表为每条连接重复格式化规则详情并逐条克隆 `Chain`，IPC 每次重新编码 JSON（10k 连接缓存读取约 766 µs、约 10k 次分配，重建约 3.31 ms、50k 次分配）；`memctl.Reclaim()` 先调 `runtime.GC()` 又调会触发 GC 的 `debug.FreeOSMemory()` 且活动源附着时未立即切入活跃内存策略；全局路由嗅探超时为 300 ms。
- **复现与验证边界（Reproduction）**：
  1. `internal/app/{services,recovery,reconfigure,tun_heal}_test.go`、`internal/ipc/{router_owner_windows,server,inspection_routes}_test.go`、`internal/sysproxy/registry_windows_test.go`、`internal/core/host/{connections_cache,stop_instance}_test.go` 与 `internal/core/winsvc/shutdown_windows_test.go` 均通过注入假对象/fake SCM/fake registry/fake clock/mock DNS flush 覆盖全部故障场景，不触碰真实 `FerryCore` 服务、`FerryTun` 网卡、HKCU WinINet 或宿主机系统 DNS。
  2. 混合代理基准仅绑定 `127.0.0.1`，上游 SOCKS 和 HTTP 目标均为本地测试监听器。实机 S0ix/S3 睡眠与真实 TUN 路由/DNS 清理仍遵循铁律六由独立 VM/硬件验收，不以单测替代。
- **根因（Root Cause）**：
  1. 非 exclusive `startService` 丢响应未置 `startUnsettled` 导致 `Router.Close()` 跳过停服务；`Host.stop()` 关闭核心前未先断开活跃连接、停机超时预算偏短（3s）且缺少 TUN 停止后的显式 DNS 缓存刷新钩子。
  2. `Core.Stop`/`Restart`/`RecoverCore`/`replaceRunning` 状态与代理补偿边界未闭合；WinINet 通知无重试；`Router.observeService` 未区分“旧 PID 已退且新匹配服务为 `stopped`”的安全退役场景；IPC/核心缺少 panic recover 护栏。
  3. 唤醒处理未覆盖系统代理模式、持大锁执行重启、且网络事件批处理未将冷却期/不完整指纹状态保留为待恢复任务。
  4. 遥测投影对每个 `Chain` 分别克隆、重复格式化规则细节，IPC 无法复用同一快照的 JSON 编码结果；`memctl` 存在重复 GC 与活跃策略延迟生效；sniff 超时常量与 golden fixture 为 300 ms。
- **解决方案（Solution）**：
  1. **DNS 零劫持与优雅停机**：`Host.stop()` 在 `running.close()` 前先关闭追踪连接加速释放，TUN 成功停止后通过可注入的 `dnsapi.dll!DnsFlushResolverCache` 执行 DNS 缓存刷新；`Router.Close()` 预算提至 6s、`winsvc` 停机步预算提至 5s（`WaitHint=10000`）；非 exclusive 空闲启动统一经 `reserve-start` + `start-if-idle` 凭据路径避免响应丢失遗留未托管服务实例。
  2. **崩溃解锁、Panic 防护与零代理残留**：`Router.observeService()` 在核验匹配新 PID 且状态为 `stopped` 时安全退役旧 owner 并置 `svcReplaced=true`（不削弱跨 GUI 隔离与热交接边界）；IPC handler 增加 panic recover 中间件返回 500 脱敏错误，`ferry-core` 用户态与服务态增加顶层 panic 兜底停核；补齐 `Core.Stop`、`Core.Restart`、`RecoverCore` 与 `replaceRunning`（含 `MixedPort` 热迁移与回滚失败清理）全路径自有系统代理补偿；`sysproxy` WinINet 通知增加 3 次短退避重试。
  3. **双模式分级休眠唤醒**：解除 `HealTunOnNetworkEvent` 持 `Session.mu` 阻塞（引入 `tunHealing` 互斥守卫）；唤醒恢复按模式分流（系统代理模式触发内核 `CloseAllConnections + ResetNetwork` 并刷新自有 WinINet 代理；TUN 模式保留稳定指纹并将冷却期/指纹未齐事件记为待恢复，后续网络事件续跑，重启失败只清理自有系统代理）。
  4. **遥测、内存与嗅探性能优化**：投影阶段将 `Chain` 写入连续 arena（公开 DTO 仅复制一次）、预计算规则详情、新增按流量快照缓存的 `ConnectionsJSON` 供 IPC 直出；移除 `memctl.reclaim()` 重复 `runtime.GC()`、附着活动源即切入活跃策略（`activeGCPercent=100`、`activeHeapHeadroom=64 MiB`）；全局 sniff 超时降至 `100ms` 并同步更新 golden 夹具；短无凭据日志走 0-alloc 快路径；代理计数保持 cache-line padding 隔离。
- **性能证据（Windows amd64，AMD Ryzen 9 7940HX，`CGO_ENABLED=0`，三次运行中位数）**：
  1. 10k 连接结构化缓存投影：765.619 µs、2,491,127 B、10,053 allocs → 603.170 µs、2,493,520 B、20 allocs；重建：3.310 ms、6,022,792 B、50,016 allocs → 3.004 ms、5,870,540 B、20,018 allocs。缓存 JSON 为 187.343 µs、2,945,397 B、7 allocs；同一最终基准中“结构化复制后再 Marshal”为 5.125 ms、7,090,033 B、191 allocs。
  2. `-cpu=8` 计数写入：TCP 5.747 → 5.181 ns，UDP 5.381 → 4.947 ns；TCP 包装 168.6 → 168.9 ns（无可见变化），UDP 包装 99.09 → 89.36 ns。合成 cache-line 对比中位数约为未填充 7.399 ns、填充 2.691 ns；未采用 sharding。
  3. 普通短日志写入 16.87 → 16.48 ns（均为 0 B / 0 allocs）；含凭据的脱敏日志 1.698 → 1.699 µs、260 B、6 allocs，基本持平。活动检查基准显示旧式直接谓词约 1.05 ns，新采样路径约 6.36 ns，增加约 5.3 ns 且不分配；这是锁/采样路径微基准，内存策略变更的收益主要是行为正确性，未声称该路径更快。嗅探等待上限由 300 ms 降至 100 ms（减少 200 ms）；编译嗅探路由基准为 16.94 µs、20,914 B、144 allocs。该路由编译基准与混合代理基准在 Wave 2 前不存在，因此没有可比的历史实测值。
  4. 本地 64 KiB HTTP 响应经 mixed inbound 与本地 SOCKS 上游：无 keep-alive 中位数 1.502 ms、43.62 MB/s；keep-alive 中位数 1.588 ms、41.27 MB/s。纯 TCP connect/close 中位数 196.1 µs。该组是新建基准的首轮测量，没有旧基线。
  5. 完整输出保存在 `C:\Users\ILH\AppData\Local\Temp\wave2-baseline.txt`、`wave2-host-final-bench.txt`、`wave2-proxy-counters-before.txt`、`wave2-proxy-counters-after.txt`、`wave2-logs-before.txt`、`wave2-logs-after.txt`、`wave2-memctl-after-comparison.txt`、`wave2-sniff-routing-after.txt`、`wave2-mixed-after-clean.txt` 与 `wave2-isolated-gate-final.txt`。
- **验证结果（Verification）**：
  `go run ./scripts/check-source.go` 通过，源码行数/函数大小与导入门禁零违规；`TestSingBox114ZeroDeprecationWarningsOnCompileAndNew` 通过且零警告；`powershell -ExecutionPolicy Bypass -File .\scripts\test.ps1 -Isolated` 最终通过，包含全量 Go 测试、前端检查/构建/测试、隔离 Windows 测试与发布门禁。首次隔离运行发现 `internal/core/compile/testdata/minimal.golden.json` 仍期待 300 ms；改为 100 ms 后聚焦 golden/deprecation 测试及完整隔离门禁均通过。
- **上游说明（Upstream Notes）**：
  1. 当前 `sing v0.9.7-0.20261206004712-46da6330808e` 的 `bufio.CounterConn` / `CounterPacketConn` 保留扩展连接与 upstream 链，计数覆盖成功的缓冲写与向量化写；通过 `common.Top` 的回归测试确认最终上游仍是原连接，无需修改上游依赖。
  2. 审查锁定依赖 `sing-tun v0.9.7-0.20261210153310-9920e8469dfc` 时另发现两处上游资源路径边界（暂不在本地修改 module cache，持续跟踪上游修复）：`tun_windows.go` 中 `New()` 在 `StartSession()` 失败时未关闭已创建/打开的 Wintun `adapter`；`stack_system.go` 中 `acceptLoop` 在 NAT 会话未命中时直接 `continue` 未关闭已接收的 TCP 连接。
- **预防措施（Prevention）**：
  保留唤醒恢复的注入假对象回归测试、连续链 arena/JSON 缓存失效与字节所有权测试；继续使用本地回环 mixed-proxy 基准并记录三次运行结果。sniff 常量变化必须同步更新精确断言与 golden 配置；隔离门禁、源码门禁和零废弃警告测试继续作为交付条件。所有 Wave 2 改动留在工作区，未创建提交。
