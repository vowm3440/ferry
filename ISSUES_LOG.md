# Issues Log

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
