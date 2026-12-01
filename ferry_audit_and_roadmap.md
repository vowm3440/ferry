# Ferry（渡）深度项目审计、UI 重构与演进路线图

> **顶层结论摘要（Top-Line Summary）**：Ferry 具备极佳的底层安全骨架（GUI 与 `sing-box` 双进程隔离、DPAPI + Argon2id 加密存储、白名单净化编译与零 CGO 纯 Go 构建），但在真实机场生态兼容性、`v0.4.0` 网络监听自愈闭环、设置/订阅生命周期状态保持以及高频轮询性能上存在 **6 项 P0 级阻断/状态丢失缺陷** 与 **30+ 项中高优先级问题**。围绕「稳定、极速、高兼容、可自定义玩法与精致桌面审美」目标，建议按 **P0 止血修复 → 协议与订阅全兼容 → 内核缓存与免停机热重载提速 → UI 视觉减负与高阶自定义工坊** 四阶段推进迭代。

---

## 0. 代码质量八维审计总览

基于代码质量审计规范，对当前仓库（含工作区未提交的 `v0.4.0` 变更）进行全量源码与测试核验（`check-source`、`go vet`、`svelte-check`、208 项前端单测及核心 Go 包单测均通过）后的综合评估如下：

| 审计维度 | 当前评级 | 核心亮点 | 主要短板与风险点 |
| :--- | :---: | :--- | :--- |
| **1. 可读性** | **A-** | 严格执行单文件 ≤ 800 行、单函数 ≤ 50 行（[check-source.go](file:///d:/do/singbox-gui/scripts/check-source.go#L48-L61)）；包职责清晰 | Win32 裸指针偏移魔法数（如 `16+512`、`520`）缺少结构体布局注释；部分设置与场景布尔耦合隐晦 |
| **2. 模块化与可维护性** | **B+** | `cmd/ferry` 零 `sing-box` 依赖（CI 强制断言）；`RunSpec` 纯函数编译器解耦清晰 | `Session.mu` 大锁横跨配置读写、IPC 调用与生命周期；前端 `SettingsPage` 混杂即时生效与草稿保存两套状态机 |
| **3. 性能优化** | **C+** | 二进制裁剪得当（剔除服务端协议），支持轻量模式销毁 WebView2 | 未启用已链接的 `bbolt` FakeIP 缓存；每秒 5 次无缓存查 SCM + 双次拉取解析 `/connections`；前端四大列表零虚拟滚动 |
| **4. 错误处理与鲁棒性** | **C** | 存储原子替换、崩溃恢复系统代理、单实例令牌唤醒机制较完善 | `Settings.Set` 静默抹除 `Tun.Enabled`；`Subs.Update` 遇任一 `Skipped` 整包拒更；`HWND_MESSAGE` 无法接收休眠广播；IPC 吞掉全部具体业务错误 |
| **5. 安全性** | **B** | 命名管道 DACL + 内核 PID/SID + 锁定句柄 SHA-256 + 256 位随机令牌；`os.Root` 防目录穿越 | [release.yml](file:///d:/do/singbox-gui/.github/workflows/release.yml#L47) 存在表达式注入；`ProgramData\Ferry` 存在 `CREATOR OWNER` 提权缺口；`LocalSystem` 下载 `.srs` 缺内网 SSRF 拦截；私钥明文留存工作区 |
| **6. 测试覆盖率** | **B** | 前后端单测、边界测试、Fuzz 与无头浏览器 Smoke 测试体系扎实 | 跨模块状态联动漏测（如「开 TUN → 停核 → 改设置 → TUN 丢失」）、Win32 真实广播投递与并发生命周期竞态缺集成断言 |
| **7. 一致性与风格** | **B-** | Go 侧命名规整，Svelte 5 Runes 语法统一，双语文案覆盖完整 | 内部包中英错误混杂；前端暗色主按钮对比度不达标、弹窗页脚/确认框交互不一致、设置项跨分区重复 |
| **8. 文档完整性** | **B-** | 具备 `PLAN.md`、`api.md`、`STATUS.md`、`ISSUES_LOG.md` 完整链路 | 多处文档严重滞后于代码实现（[.keys/README-KEYS.md](file:///d:/do/singbox-gui/.keys/README-KEYS.md#L15)、[PLAN.md](file:///d:/do/singbox-gui/docs/plan/PLAN.md#L48)、[api.md](file:///d:/do/singbox-gui/docs/plan/api.md#L72) 残留失效说明） |

---

## 第一部分：全量实证问题清单（Issue Checklist）

### 1.1 致命与核心功能阻断级问题（P0 / Critical）

#### `[P0-1]` 保存任意设置会静默重置 `Tun.Enabled = false`，导致重启后 TUN 莫名失效
- **位置**：[settings.go](file:///d:/do/singbox-gui/internal/app/settings.go#L127-L140)
- **具体示例**：
  ```go
  func applySettingsToConfig(config spec.RunSpec, v SettingsValue) spec.RunSpec {
      ...
      config.Inbound.Tun = spec.Tun{Stack: v.Tun.Stack, StrictRoute: v.Tun.StrictRoute, Excludes: slices.Clone(v.Tun.Excludes), MTU: v.Tun.MTU}
  ```
- **根因分析**：`TunSettings`（[settings_types.go](file:///d:/do/singbox-gui/internal/app/settings_types.go#L5-L11)）不包含 `Enabled` 字段（因为 TUN 开关由 `System.SetTun` 控制），但 `applySettingsToConfig` 重新构造 `spec.Tun` 字面量时漏写了 `Enabled: config.Inbound.Tun.Enabled`。用户在设置页修改**任何**配置（哪怕是改语言、改端口、甚至专门去编辑 TUN 的 `MTU` 或排除网段）并点击保存后，`state.dat` 中的 `Tun.Enabled` 都会被静默覆写为 `false`。
- **修复建议**：在 [settings.go](file:///d:/do/singbox-gui/internal/app/settings.go#L131) 补齐 `Enabled: config.Inbound.Tun.Enabled`，并补充「开启 TUN → 保存设置 → 验证 `Tun.Enabled == true`」的回归单测。

#### `[P0-2]` 99% 以上的完整 Clash YAML / sing-box JSON 订阅永远无法完成手动或自动更新
- **位置**：[subs_update.go](file:///d:/do/singbox-gui/internal/app/subs_update.go#L41-L43) 与 [documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L59-L70)
- **具体示例**：
  - [documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L64-L68) 只要检测到文档含 `rules`、`route`、`inbounds` 或 `rule-providers`，就会向 `result.Skipped` 追加一条提示：`Skipped{Reason: "此处仅导入节点和分组，文档中的规则或入站设置未应用"}`。
  - [subs_update.go](file:///d:/do/singbox-gui/internal/app/subs_update.go#L41-L43) 紧接着判断：`if len(parsed.Skipped) > 0 { return errors.New("订阅包含不支持或无效的节点...") }`！
- **根因分析**：首次导入 `AddFromURL`（[subs.go](file:///d:/do/singbox-gui/internal/app/subs.go#L99-L102)）只要 `len(fresh) > 0` 即放行并将 `Skipped` 作为非致命提示展示；但 `Subs.Update` 将任何 `Skipped`（包括文档级非节点警告、机场附带的 1 条不支持协议节点、或 2 条同名「剩余流量/到期时间」提示节点触发的重复跳过）一律视为致命失败。结果是**首次能正常导入的真实机场订阅，后续 100% 更新失败**。
- **修复建议**：将文档级提示拆分为独立的 `Warnings []string`；在 `Subs.Update` 中与 `AddFromURL` 对齐——只要 `len(fresh) > 0` 即正常更新，并将 `Skipped` 明细记录到订阅卡片状态提示中而非中断更新。

#### `[P0-3]` 主流机场 Clash YAML 的 `proxy-groups` 触发整份订阅 0 节点致命拒收
- **位置**：[documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L54-L57)、[documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L87) 与 [groups.go](file:///d:/do/singbox-gui/internal/convert/groups.go#L26-L133)
- **根因分析**：`documentNodes` 对不支持的单个节点会优雅跳过，但 `convertGroups` 只要遇到以下**任一标准 Clash 配置写法**，就会直接返回 `error` 并令 `parseDocument` 丢弃全部已解析节点（返回 `0` 节点）：
  1. 分组含常见字段 `tolerance`、`lazy`、`icon`、`hidden`、`filter`、`exclude-filter`、`use`、`disable-udp`（[groups.go](file:///d:/do/singbox-gui/internal/convert/groups.go#L98-L102) 白名单仅放行 5 个字段）；
  2. 分组类型为极常见的 `fallback`（故障转移）或 `load-balance`（负载均衡）（[groups.go](file:///d:/do/singbox-gui/internal/convert/groups.go#L118-L120)）；
  3. 去广告分组引用了 `REJECT` / `REJECT-DROP` / `PASS`（[documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L87) 仅映射了 `"DIRECT": "__direct"`，未映射 `"REJECT": "__block"`）；
  4. 分组成员中引用了哪怕 1 个在 `documentNodes` 阶段被跳过的节点（如 SSR 节点），触发 `"分组引用了不存在的节点"`（[groups.go](file:///d:/do/singbox-gui/internal/convert/groups.go#L64-L67)）。
- **修复建议**：
  1. 映射 `"REJECT": "__block"`、`"REJECT-DROP": "__block"`；
  2. `convertGroups` 忽略纯展示/扩展字段（`icon`、`hidden`、`lazy`、`disable-udp`），将 `tolerance` 映射至 `spec.Group`；
  3. 自动剔除分组内已被跳过的节点引用（若剔除后成员为空则仅跳过该分组并记入 `Skipped`）；
  4. 将 `fallback` 兼容映射为高容差 `urltest`（或原生支持故障转移语义），不支持的分组类型降级为跳过该分组而非拒绝整份订阅。

#### `[P0-4]` 休眠唤醒监听 `HWND_MESSAGE` 100% 死代码 + TUN 启动 2.5 秒自触发重启 + 切网双重重启 + `NewCallback` 泄漏
- **位置**：[monitor_windows.go](file:///d:/do/singbox-gui/internal/netmon/monitor_windows.go#L38-L191)、[tun_heal.go](file:///d:/do/singbox-gui/internal/app/tun_heal.go#L48-L89)、[scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L313-L353)
- **根因分析**：
  1. **休眠唤醒完全收不到消息**：`createPowerWindow`（[monitor_windows.go](file:///d:/do/singbox-gui/internal/netmon/monitor_windows.go#L38) / [L171-L174](file:///d:/do/singbox-gui/internal/netmon/monitor_windows.go#L171-L174)）创建了 `HWND_MESSAGE`（消息专用窗口）。根据微软 Win32 规范，`HWND_MESSAGE` **不接收系统广播消息（`WM_POWERBROADCAST`）**，除非显式调用 `RegisterSuspendResumeNotification(hwnd, DEVICE_NOTIFY_WINDOW_HANDLE)`——当前代码从未注册，因此休眠恢复自愈在真实机器上永远不会触发。
  2. **开启 TUN 后 2.5 秒必自杀重启一次，且后台路由刷新频繁断流**：`watchIPChanges`（[monitor_windows.go](file:///d:/do/singbox-gui/internal/netmon/monitor_windows.go#L95-L102)）未过滤 `FerryTun` 自身的网卡/路由变更。用户每次点击启动 TUN，创建 `FerryTun` 虚拟网卡并写入路由会立即触发 `NotifyRouteChange2`；2.5 秒防抖到期后，`HealTunOnNetworkEvent` 因 `lastHealAt.IsZero()` 直接执行 `Stop + Start` 销毁重建刚启动的内核！此后只要超过 15 秒冷却期，任何 WSL/Docker/IPv6 RA/DHCP 续租引起的无关路由波动都会无条件重启 `sing-box`，掐断所有活跃连接。
  3. **切网触发 2.5s + 3.0s 连续两次重启内核**：`consumeNetworkEvents`（[scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L332-L351)）同时启动 `healTimer (2.5s)` 和 `sceneTimer (3.0s)`，切 Wi-Fi 时先在 2.5s 重启一次 TUN，0.5s 后命中场景 `reconfigure` 又销毁重建一次 Wintun。
  4. **Go 运行时回调槽永久泄漏**：每次调用 `Monitor(ctx)` 都会新建 2 个 `syscall.NewCallback` 闭包（Go Windows 运行时全局上限仅约 2000 个且永不回收，超限直接 `fatal panic`）。
- **修复建议**：
  1. 调用 `RegisterSuspendResumeNotification` + `UnregisterSuspendResumeNotification`（或创建隐藏顶层窗口 `hWndParent = 0`）；
  2. 用 `sync.Once` 复用包级 `syscall.NewCallback`；在回调中读取 `MIB_IPINTERFACE_ROW` / `MIB_IPFORWARD_ROW2` 忽略 `FerryTun` 的 `InterfaceIndex`/`InterfaceLuid`；
  3. 合并防抖调度：网络事件先执行 `EvaluateScene`；若场景未触发 `reconfigure`，仅在 `ReasonPowerResume` 或真实物理出口网卡指纹（`NetworkFingerprint.Hash`）发生变化、抑或探测发现 `FerryTun` 接口丢失时才执行 `HealTun`。

#### `[P0-5]` 网络场景 `EnableIntranetDNS = false` 会误关全部国内分流 DNS 规则
- **位置**：[scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L198-L211)
- **根因分析**：`applySceneConfigToggles` 遍历 `next.Config.DNS.Rules` 的**所有规则**并统一设为 `*sc.EnableIntranetDNS`。当用户配置「离开公司场景关闭内网 DNS」时，连同懒人预设生成的 `dns-preset-cn`（`geosite:cn -> 国内 DoH`）及用户其他自定义分流 DNS 规则会被一并全部禁用。
- **修复建议**：为 `DNSServer` 增加 `IsIntranet bool`（或仅匹配指向私有 IP / 内网标记上游服务器 ID 的 `DNSRule`），只切换关联内网 DNS 上游的规则。

#### `[P0-6]` GitHub Actions 发布工作流存在 PowerShell 表达式命令注入风险
- **位置**：[release.yml](file:///d:/do/singbox-gui/.github/workflows/release.yml#L46-L65)
- **具体示例**：
  ```yaml
  $raw = if ('${{ github.event_name }}' -eq 'workflow_dispatch') { '${{ inputs.version }}' } else { '${{ github.ref_name }}' }
  ```
- **根因分析**：GitHub Actions 会在 PowerShell 解析前直接做字符串宏展开（早于第 49 行的正则校验），且同一 Job 持有 `contents: write` 权限与 `secrets.FERRY_RELEASE_ED25519_KEY` 发布签名私钥；此外第三方 Action（如 `softprops/action-gh-release@v2`）未固定 40 位 Commit SHA。
- **修复建议**：通过 `env:` 传递 `INPUT_VERSION` 与 `GITHUB_REF_NAME`，脚本内仅读取 `$env:INPUT_VERSION`；所有第三方 Action 锁定完整 Commit SHA。

---

### 1.2 安全性与系统服务权限边界问题（Security）

| 编号 | 位置 | 问题描述与根因 | 修复建议 |
| :--- | :--- | :--- | :--- |
| **`[SEC-1]`** | [install_tree_windows.go](file:///d:/do/singbox-gui/internal/ipc/install_tree_windows.go#L25-L150)<br>[service_auth_windows.go](file:///d:/do/singbox-gui/internal/ipc/service_auth_windows.go#L109-L134) | **本地提权（LPE）边界缺口**：Windows 默认允许普通用户在 `C:\ProgramData` 下预先创建 `C:\ProgramData\Ferry` 并成为 `CREATOR OWNER`（隐式拥有 `WRITE_DAC`）。`applyProtectedDirSDDL` 第 147 行执行 `SetNamedSecurityInfo(..., OWNER_SECURITY_INFORMATION, adminSID, ...)` 时未启用 `SeTakeOwnershipPrivilege` 且直接忽略错误（`_ = ...`）；同时 `VerifyInstallTree(paths.ServiceDir)` 未向上逐级校验父目录 `C:\ProgramData\Ferry` 的 Owner/DACL，也跳过了 `ACCESS_ALLOWED_CALLBACK_ACE_TYPE` 等非常规 ACE。 | 安装服务时显式开启 `SeTakeOwnershipPrivilege` / `SeRestorePrivilege`，强制将 `ProgramData\Ferry` 及其子目录 Owner 设为 `Administrators` 并检查返回错误；`VerifyInstallTree` 逐级向上核验至 `ProgramData`；`auth.json` 与 `service-meta.json` 改为原子写入并显式施加受保护 DACL。 |
| **`[SEC-2]`** | [download.go](file:///d:/do/singbox-gui/internal/core/rulesets/download.go#L13-L76)<br>[subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L17-L66) | **`LocalSystem` 服务与订阅拉取 SSRF 风险**：服务模式下 `ferry-core.exe` 以 `SYSTEM` 身份下载自定义远程 `.srs` URL，未在 `DialContext` 层拦截解析到 `127.0.0.0/8`、`::1`、`169.254.169.254`（云元数据/本机管理口）或内网地址的请求；订阅拉取也允许从公网 `http://` 重定向至 `127.0.0.1`。 | 为远程规则集下载器挂载带 `Control` IP 校验的自定义 `net.Dialer`（拒绝环回、链路本地、未指定及多播地址）；订阅重定向禁止从公网主机跳转至环回/私网地址。 |
| **`[SEC-3]`** | [release-ed25519.key](file:///d:/do/singbox-gui/.keys/release-ed25519.key)<br>[update.go](file:///d:/do/singbox-gui/internal/release/update.go#L12-L17) | **生产更新签名私钥明文置于活跃开发目录**：虽然 `.keys/` 已加入 `.gitignore` 并从源码包排除，但与线上公钥配对的明文私钥直接放在工作区目录内，任何本地进程、第三方依赖脚本或 AI 工具均可直接读取。 | 将私钥移出代码仓库至离线加密介质或 Windows 凭据管理器，或为 `sign-release.go` 增加 Argon2id 口令加密私钥封装；正式公开发版前建议轮换一次密钥对。 |
| **`[SEC-4]`** | [logs.go](file:///d:/do/singbox-gui/internal/core/host/logs.go#L46-L70) | **日志脱敏漏检数组结构且短密码污染输出**：`collectSecrets` 递归时仅遍历 `map[string]any` 未遍历 `[]any` 切片；且若测试节点密码极短（如 `"1"` 或 `"ab"`），全局 `strings.ReplaceAll` 会把正常日志里的数字字母全部替换成 `[REDACTED]`。 | 递归遍历 `[]any`；对长度 `< 4` 的过短凭据仅在结构化字段处掩码，不做全文无差别字符串替换。 |
| **`[SEC-5]`** | [instance.go](file:///d:/do/singbox-gui/internal/core/host/instance.go#L101-L109) | **Clash API 随机端口 TOCTOU 竞态**：先 `Listen("tcp", "127.0.0.1:0")` 取端口立即 `Close()`，再交给 `sing-box` 绑定，高并发下存在极小端口抢占窗口。 | 保持随机高端口重试（若 `box.Start` 因端口占用失败自动换端口重试 1 次）。 |

---

### 1.3 稳定性、并发锁与生命周期问题（Stability & Lifecycle）

1. **`[STB-1]` 后台 1Hz 轮询 `tryWakeService` 与卸载/修复服务竞争冲突**（[router_windows.go](file:///d:/do/singbox-gui/internal/ipc/router_windows.go#L85-L91)、[service.go](file:///d:/do/singbox-gui/internal/app/service.go#L105-L159)）：
   - **根因**：只读轮询（`Status`、`Exited`、`Snapshot`）每秒调用 `serviceClient()`，只要看到服务已安装但未运行且 `auth.json` 尚存，就会自动调用 `StartWindowsService` 把服务拉起来！导致在执行卸载/覆盖安装（先 `Stop` 后 `Delete`）的间隙，GUI 后台轮询会把刚停掉的 `FerryCore` 重新拉起，造成卸载失败或文件占用。
   - **修复**：仅在显式启动动作（`Router.Start`、`EnsureRunning`）中自动唤醒服务，严禁在只读状态/遥测轮询中唤醒服务；并在服务安装/修复/卸载期间设置维护静默锁。
2. **`[STB-2]` 粗粒度互斥锁阻塞 UI 与回调锁反转隐患**（[inspection_windows.go](file:///d:/do/singbox-gui/internal/ipc/inspection_windows.go#L11-L58)、[settings.go](file:///d:/do/singbox-gui/internal/app/settings.go#L86-L109)、[scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L53)）：
   - **根因**：用户态 `ipc.Process` 在长达 14~20 秒的 `LatencyTest` 或 `.srs` 下载期间全程持有 `p.mu.Lock()`，锁死状态查询、切节点与日志轮询；`Settings.Set` 在持有 `s.session.mu.Lock()` 期间同步调用 `winCtrl.SetLightweight` 与 `tray.SetMenu`（UI 线程操作），`markSceneManualOverrideLocked` 持锁调用 `s.emit`，存在 UI 主线程互锁风险。
   - **修复**：`ipc.Process` 仅持锁拷贝 `client` 指针，网络 I/O 在锁外并发执行；`Session` 读写配置锁与内核启停操作锁分离，所有 Wails 事件发送与窗口/托盘回调一律移至 `mu.Unlock()` 之后。
3. **`[STB-3]` Windows 关机/注销残留系统代理导致次日断网 + 重连服务退出遗留孤儿 TUN**（[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go#L84-L159)、[router_lifecycle_windows.go](file:///d:/do/singbox-gui/internal/ipc/router_lifecycle_windows.go#L16-L25)）：
   - **根因**：未拦截 Win32 `WM_QUERYENDSESSION` / `WM_ENDSESSION`，Windows 关机时不等 Wails `OnShutdown` 完成即终止进程，注册表 `ProxyEnable=1` 残留（未开开机自启时次日开机浏览器全部断网）；同时若 GUI 重启后重连到已在运行的 `FerryCore`，`r.svcActive` 为 `false`，退出客户端时 `Router.Close()` 不会停止服务内的 TUN。
   - **修复**：在顶层隐藏消息窗口拦截 `WM_ENDSESSION` 同步清理系统代理；`Router.Status()` 探测到服务内核处于 `running` 时同步置 `r.svcActive = true`。
4. **`[STB-4]` 开启 TUN 时 `GetBestInterface(8.8.8.8)` 命中 `FerryTun` 引发网络指纹跳变**（[fingerprint_windows.go](file:///d:/do/singbox-gui/internal/netmon/fingerprint_windows.go#L123-L149)）：
   - **根因**：TUN 开启后，`8.8.8.8` 的最佳路由接口变成 `FerryTun`，导致物理网卡匹配全部落空，退化为按链表顺序盲取第一张带网关网卡（多网卡环境下开/关 TUN 前后指纹哈希不一致，诱发场景误切换）。
   - **修复**：调用 `GetIpForwardTable2` 按物理网卡最小路由跃点数（`Metric + InterfaceMetric`，排除 `FerryTun` 与已知虚拟网卡）确定真实物理出口网卡。
5. **`[STB-5]` 局域网分享优先绑定 `172.19.0.1` (`FerryTun`) / WSL / Tailscale 地址**（[lan_network.go](file:///d:/do/singbox-gui/internal/share/lan_network.go#L26-L40)）：
   - **根因**：对所有 `FlagUp` IPv4 按字节序升序排列，`100.64.x.x`（Tailscale）与 `172.16~31.x.x`（`FerryTun` `172.19.0.1`、WSL、Docker）排在真实局域网 `192.168.x.x` 前面，导致生成的分享二维码手机根本连不上。
   - **修复**：复用真实物理默认路由网卡筛选逻辑，排除 `FerryTun` 与虚拟网卡，并支持前端下拉切换本机多张物理网卡 IP。
6. **`[STB-6]` Beta 更新通道永久返回 HTTP 404**（[update.go](file:///d:/do/singbox-gui/internal/release/update.go#L11)、[release.yml](file:///d:/do/singbox-gui/.github/workflows/release.yml#L98)）：
   - **根因**：GitHub `/releases/latest/download/...` 只会重定向到最新的正式版（`prerelease: false`），而 Beta 发布包标记为 `prerelease: true`，请求 `/releases/latest/download/manifest-beta.json` 必定 404。
   - **修复**：发布流水线维护滚动 Tag（如 `manifest-beta` / `latest-beta`）或独立 `manifests` 分支存放各通道清单。
7. **`[STB-7]` NSIS 升级安装强杀进程漏清代理、更新后不自启、深链注册表分裂、未嵌入图标/Manifest**（[installer.nsi](file:///d:/do/singbox-gui/build/installer.nsi#L47-L110)、[deeplink_windows.go](file:///d:/do/singbox-gui/internal/app/deeplink_windows.go#L33-L62)、[build.ps1](file:///d:/do/singbox-gui/scripts/build.ps1#L51-L53)）：
   - **根因**：安装脚本直接 `taskkill /F` 杀死 `Ferry.exe` 导致系统代理未复位；应用内静默更新（`/S`）装完后直接退出，用户以为客户端崩溃；安装器写 `HKLM\Software\Classes\ferry` 而应用只读写 `HKCU\Software\Classes\ferry`；卸载段未先关闭托盘中的 `Ferry.exe` 也未清理开机自启项；`build/ferry.ico` 与 `Ferry.exe.manifest` 从未编译进 `.syso`。
   - **修复**：安装/卸载前先发优雅退出信号并轮询 `FerryCore` 停止；支持 `/LAUNCH` 参数在更新后自动拉起新版本；统一深链 `HKCU`/`HKLM` 探测；在构建脚本编译 `.syso` 嵌入图标与 Manifest。
8. **`[STB-8]` 轻量模式关窗/唤醒竞态、懒人预设无乐观锁、场景初评丢失出站选择**（[window_windows.go](file:///d:/do/singbox-gui/cmd/ferry/window_windows.go#L79-L123)、[rules_preset.go](file:///d:/do/singbox-gui/internal/app/rules_preset.go#L28-L110)、[scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L138-L155)）：
   - **根因**：`handleClosing` 在核对 `c.current == target` 前无条件置 `c.hidden.Store(true)`；`ApplyLazyPreset` 下载 `.srs` 期间释放锁，提交时未比对 `revision` 会覆盖并发改动；启动时内核未运行，自动场景评估写死 `lastEvaluatedHash` 却跳过写入 `PrimaryOutbound`。
   - **修复**：`handleClosing` 加锁核对当前窗口实例；`commitPreset` 重新基于最新快照合并；场景评估无论内核是否运行均将 `PrimaryOutbound` 持久化进 `Selected`。
9. **`[STB-9]` IPC 管道层吞掉所有领域可读错误**（[server.go](file:///d:/do/singbox-gui/internal/ipc/server.go#L135-L148)、[client.go](file:///d:/do/singbox-gui/internal/ipc/client.go#L84-L86)）：
   - **根因**：`Host` 层精心准备的中文错误（如规则集缺失、端口被某进程占用、分组不存在）在 `ipc/server.go` 被一刀切替换为 `"内核操作失败，请检查配置或端口占用"`，且 `client.go` 根本不解析错误响应 JSON。
   - **修复**：对受控领域错误类型（`UserError`）透传脱敏文案，客户端解析 `responseError.Error` 展示准确排障原因。

---

### 1.4 速度、内核配置与前后端性能问题（Speed & Performance）

1. **`[PERF-1]` 未启用已编译进内核的 `experimental.cache_file` (`bbolt`)**（[instance.go](file:///d:/do/singbox-gui/internal/core/host/instance.go#L38-L51)）：
   - **根因**：`go.mod` 与 `ferry-core.exe` 已经链接了 `bbolt`（零额外体积成本），但未开启 `CacheFile`（`StoreFakeIP: true, StoreRDRC: true`）。每次改规则、改分组、自愈重启都会清空 `198.18.0.0/15` FakeIP 映射表与被污染 DNS 拒答缓存（RDRC），导致系统/浏览器缓存的旧 FakeIP 在重启后被分配给完全不同的新域名（**FakeIP 串号错乱**），且每次重启都要重新经历 DNS 探测冷启动。
   - **修复**：在 `<coreStateDir>/cache.db` 开启 `CacheFile: &option.CacheFileOptions{Enabled: true, Path: cachePath, StoreFakeIP: true, StoreRDRC: true}`，启动后仍以 Ferry 自身的 `Mode` 与 `Selected` 状态为准覆盖即可。
2. **`[PERF-2]` 每秒 5 次无缓存查询 Windows SCM 服务管理器 + 读盘解析 `auth.json` + 重复哈希整包二进制**（[router_windows.go](file:///d:/do/singbox-gui/internal/ipc/router_windows.go#L75-L115)、[peer_windows.go](file:///d:/do/singbox-gui/internal/ipc/peer_windows.go#L89-L147)）：
   - **根因**：1Hz 遥测循环每轮发起 5 次 `Router` 调用，每次都执行 `OpenSCManager` + `OpenService` + 读盘 `auth.json`（每分钟 300 次系统调用与磁盘 I/O）；且管道连接空闲 30 秒回收后重建会重读并计算 50MB+ 可执行文件的 SHA-256。
   - **修复**：在 `Router` 内缓存健康的 `*ipc.Client`，仅在 RPC 报错或主动检查服务状态时重查 SCM；延长管道 HTTP 连接池保活并使用基于 `(PID, CreationTime, FileIndex, ModTime)` 的受锁句柄级指纹缓存。
3. **`[PERF-3]` 每秒重复拉取两次 Clash API `/connections` + `reflect.DeepEqual` + 双倍全量序列化**（[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go#L189-L205)、[traffic.go](file:///d:/do/singbox-gui/internal/core/host/traffic.go#L27-L30)、[connections.go](file:///d:/do/singbox-gui/internal/app/connections.go#L46-L85)）：
   - **根因**：每秒 `Snapshot` 拉一次 `/connections` 算连接数，紧接着 `PollTelemetry` 又拉一次 `/connections`；`connections.go` 用慢速 `reflect.DeepEqual` 逐条对比，且事件同时携带完整 `items` 数组和 `updated` 数组；窗口隐藏但未开轻量模式时（[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go#L189) 布尔条件写反：`!isHidden || winCtrl == nil || !winCtrl.IsLightweight()`）仍持续向隐藏 WebView 推送事件！
   - **修复**：合并单次 `/connections` 采集；不在连接页时暂停推送连接明细（仅保留顶栏计数）；用轻量字段对比替代 `reflect.DeepEqual`；修正隐藏态判断为 `!isHidden`。
4. **`[PERF-4]` 全局代理模式（`global`）漏写 DNS 规则导致国内查询走直连 DNS 后绕海外代理**（[dns.go](file:///d:/do/singbox-gui/internal/core/compile/dns.go#L22-L28)）：
   - **根因**：`compileDNS` 只写了 `clash_mode: "direct"` 规则，漏写了 `clash_mode: "global"`。切到全局模式后，域名仍先命中 `geosite:cn -> 223.5.5.5` 解析出国内 CDN IP，随后路由层又强制把连往国内 CDN IP 的流量塞进海外代理节点（严重减速且泄漏 DNS 意图）。
   - **修复**：在 `clash_mode: "direct"` 后紧跟插入 `clash_mode: "global"` 规则（FakeIP 模式下 A/AAAA 走 `__dns_fakeip`，其余走 `__dns_remote`）。
5. **`[PERF-5]` 按进程直连应用仍分配 FakeIP 破坏 UDP/STUN + 缺少 `independent_cache`**（[dns.go](file:///d:/do/singbox-gui/internal/core/compile/dns.go#L29-L48)）：
   - **根因**：微信、QQ、飞书、国服游戏命中应用直连规则时，其非 `geosite:cn` 域名查询仍落入末尾 `__dns_fakeip` 拿到 `198.18.x.x` 假 IP，导致无 SNI 的 UDP 语音/视频/P2P 握手失败；同时混用 FakeIP 与多路真实 DNS 未设 `independent_cache: true`。
   - **修复**：自动提取纯 `direct` 进程规则生成前置 DNS 规则直通 `__dns_direct`，并在 `dns` 根节点启用 `"independent_cache": true`。
6. **`[PERF-6]` TUN 默认 `MTU: 9000` 引发 QUIC/UDP 黑洞 & `tun.stack` 演进风险**（[spec.go](file:///d:/do/singbox-gui/internal/spec/spec.go#L15)）：
   - **根因**：Windows 家宽 PPPoE（1492）、手机热点及嵌套 Hysteria2/WireGuard 下，`MTU: 9000` 极易造成 UDP/QUIC 大包分片丢包与网页卡白屏；此外上游 `sing-box` 1.15 已标记废弃 `tun.stack`（`gvisor`/`mixed`），默认收敛至高性能原生栈。
   - **修复**：将默认 TUN MTU 下调为业界标准稳态值 **`1500`**（保留高级自定义能力）。
7. **`[PERF-7]` `sniff` 默认 300ms 阻塞服务端先发包协议 & 切节点不断旧连接**（[routing.go](file:///d:/do/singbox-gui/internal/core/compile/routing.go#L17)、[outbound.go](file:///d:/do/singbox-gui/internal/core/compile/outbound.go#L78-L92)）：
   - **根因**：`{"action": "sniff"}` 未设 `timeout`，使用默认 `300ms` 拖慢非标端口 SSH/MySQL/Redis 连接建立；`selector` 未开启 `"interrupt_exist_connections": true`，手动切换节点后，浏览器 H2/H3 复用流、Telegram 与长连接仍卡在旧故障节点上。
   - **修复**：设置 `{"action": "sniff", "timeout": "100ms"}`；为 `selector` 开启 `"interrupt_exist_connections": true`（`urltest` 做成可选项）。
8. **`[PERF-8]` 启动即拉起内核全量下载 4 个规则集 & `RuleSets.List()` 重复解压 64MB 编译正则**（[subs_update.go](file:///d:/do/singbox-gui/internal/app/subs_update.go#L123-L185)、[manager.go](file:///d:/do/singbox-gui/internal/core/rulesets/manager.go#L106-L161)）：
   - **根因**：`lastRuleSetSync` 仅存内存，每次冷启动立即全量同步内置规则集；每次打开规则集页调用 `List()` 都会重新解压全部 `.srs` 并重编译十万条规则的 AST。
   - **修复**：基于磁盘文件 `ModTime` 判断更新时间并延迟首轮后台检查 45 秒；在 `Manager` 中按 `(ModTime, Size)` 缓存校验结果。
9. **`[PERF-9]` 前端四大列表零虚拟滚动 + 规则排序每点一次重启一次内核**（[NodesPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/NodesPage.svelte#L22)、[ConnTable.svelte](file:///d:/do/singbox-gui/frontend/src/pages/conns/ConnTable.svelte#L69-L150)、[LogList.svelte](file:///d:/do/singbox-gui/frontend/src/pages/logs/LogList.svelte#L102-L108)、[RulesTable.svelte](file:///d:/do/singbox-gui/frontend/src/pages/rules/RulesTable.svelte#L46-L58)）：
   - **根因**：违背 [PLAN.md](file:///d:/do/singbox-gui/docs/plan/PLAN.md#L160) 虚拟滚动设计——节点页默认展开全部分组（5 个分组 × 400 节点 = 2000 张卡片、3 万+ DOM 节点同步挂载卡顿）；连接页硬截断 300 条导致第 301+ 条连接无法查看；日志每次新消息分配 `Set` 重排 2000 条；规则页上下移按钮每点 1 格立刻触发后端重建重启 `sing-box`！
   - **修复**：引入轻量固定行高虚拟列表；节点页默认仅展开主分组与收藏；规则排序增加前端拖拽 + 400ms 防抖合并提交。
10. **`[PERF-10]` 主页总流量统计口径不对称**（[traffic.go](file:///d:/do/singbox-gui/internal/core/host/traffic.go#L36-L70)）：
    - **根因**：`TotalDown` 已改为仅统计代理流量，但 `TotalUp` 仍直接取全局 `UploadTotal`（混入局域网 NAS 拷贝、百度网盘直连上传）。
    - **修复**：同步接入 `proxyTraffic.Upload()`，或在 UI 提供「仅代理流量 / 全局总流量」明确切换。

---

### 1.5 协议、传输层与订阅兼容性缺口清单（Compatibility）

以下特性**在当前依赖的 `sing-box v1.14.4` 与 `go.mod` 中均已原生内置支持**，仅因 Ferry 自身的转换器（`internal/convert`）与白名单净化器（`internal/spec/policy`）过度严苛而被拦截或劣化：

| 协议 / 模块 | 源码位置 | 真实场景报错 / 失效现象 | 修复方案（零新增依赖） |
| :--- | :--- | :--- | :--- |
| **Shadowsocks 2022 & UoT / 插件** | [policy/outbound.go](file:///d:/do/singbox-gui/internal/spec/policy/outbound.go#L90-L105)<br>[links.go](file:///d:/do/singbox-gui/internal/convert/links.go#L233-L246) | 仅放行 3 种旧 AEAD，**100% 拒收所有 `2022-blake3-*`、`xchacha20-ietf-poly1305`、`uot`（UDP over TCP）及 `obfs-local`/`v2ray-plugin`**（现代高速机场主力协议）。 | 放行 `2022-blake3-aes-128-gcm`、`2022-blake3-aes-256-gcm`、`2022-blake3-chacha20-poly1305`、`xchacha20-ietf-poly1305`、`aes-192-gcm`、`udp_over_tcp` 及内置 `plugin`/`plugin_opts`。 |
| **Hysteria2 端口跳跃与带宽单位** | [modern.go](file:///d:/do/singbox-gui/internal/convert/modern.go#L40-L76)<br>[clash.go](file:///d:/do/singbox-gui/internal/convert/clash.go#L101-L110)<br>[policy/modern.go](file:///d:/do/singbox-gui/internal/spec/policy/modern.go#L28-L38) | **1. 100% 拒收端口跳跃**（URI `mport=20000-50000`、Clash `ports` + `hop-interval`）；<br>**2. Clash 写 `up: "50 Mbps"` 字符串直接类型校验失败**（`clash.go` 原样塞入字符串而 `policy` 只收整数）！ | 解析 Clash 带宽字符串提取 Mbps 数值；支持 `mport`/`ports` 转为 `sing-box` `server_ports`（`"20000:50000"` 冒号格式）与 `hop_interval`。 |
| **Clash `alpn` 与非 TLS 残留字段** | [clash.go](file:///d:/do/singbox-gui/internal/convert/clash.go#L10-L14)<br>[clash.go](file:///d:/do/singbox-gui/internal/convert/clash.go#L142-L144)<br>[query.go](file:///d:/do/singbox-gui/internal/convert/query.go#L18-L50) | **1. `clash.go` 未收录 `alpn` 字段**，导致带 `alpn: [h3]` 的 Clash Hysteria2/TUIC/Trojan 节点全军覆没；<br>**2. `tls: false` / `security=none` 附带模板残留 `skip-cert-verify` 或 `fp` 时整节点被拒**；<br>**3. URL 含重复参数（如 `&fp=chrome&fp=chrome`）被拒**。 | `clash.go` 支持 `alpn`、`tfo`、`mptcp`、`ip-version`；未开启 TLS 时忽略无害的 TLS 子字段；URL 重复同名同值参数去重放行。 |
| **WS `?ed=2048` 早期数据与传输层** | [links.go](file:///d:/do/singbox-gui/internal/convert/links.go#L109-L118)<br>[policy/transport.go](file:///d:/do/singbox-gui/internal/spec/policy/transport.go#L51-L92) | **1. 隐蔽断连 Bug**：URI 中 `/ws?ed=2048` 被原样作为字面路径传给 `sing-box`（Xray 会自动剥离为 `max_early_data: 2048` + `Sec-WebSocket-Protocol`），导致 Cloudflare Workers 与严格路径服务端握手失败！同时 Clash/JSON 的 `max_early_data` 被直接拒收；<br>**2. `httpupgrade`、`http`/`h2`（含 `host`）、gRPC `multi`、`packet_encoding` (`xudp`)、Trojan Reality 全部被拒**。 | 自动剥离 WS 路径中的 `?ed=N` 转为 `max_early_data` + `early_data_header_name`；放行 `httpupgrade`、`http` (`host`/`method`)、`quic`、`packet_encoding` (`xudp`/`packetaddr`) 与 Trojan Reality。（对 `sing-box` 1.14 尚未内置的 Xray `xhttp`/`splithttp` 给出明确中文协议提示）。 |
| **多路复用 (`multiplex`) & TLS ECH/分片** | [policy/outbound.go](file:///d:/do/singbox-gui/internal/spec/policy/outbound.go#L86-L97)<br>[policy/transport.go](file:///d:/do/singbox-gui/internal/spec/policy/transport.go#L7) | `sing-mux`（`smux`/`yamux`/`h2mux`/`brutal`）已编译进二进制却被白名单全部拦截；TLS `ech`、`fragment`、`record_fragment` 全部被拒。 | 在 `policy` 与 `clash.go` 中放行并映射 `multiplex`/`smux` 及 TLS `ech`、`fragment`、`record_fragment`。 |
| **WireGuard 扩展格式** | [wireguard.go](file:///d:/do/singbox-gui/internal/convert/wireguard.go#L49-L65)<br>[policy/wireguard.go](file:///d:/do/singbox-gui/internal/spec/policy/wireguard.go#L51-L65) | Cloudflare WARP / Mihomo 常见的 Base64 格式 `reserved`（如 `"AAAA"`）、`persistent_keepalive_interval`、多 Peer 配置被拒。 | 解码 4 字符 Base64 `reserved` 为 3 字节数组，放行 `persistent_keepalive_interval`、`workers` 与多 `peers`。 |
| **订阅体积上限与节点 ID 漂移** | [convert.go](file:///d:/do/singbox-gui/internal/convert/convert.go#L24)<br>[convert.go](file:///d:/do/singbox-gui/internal/convert/convert.go#L148-L149)<br>[subs_update.go](file:///d:/do/singbox-gui/internal/app/subs_update.go#L72-L87) | **1. `MaxBytes = 1 MiB`**：含几千条规则的 Clash YAML 常达 2~5 MiB，直接下载报错；<br>**2. 内容哈希 `node.ID`**：机场改节点 IP/端口即改变 `node.ID`，导致引用该节点的自定义分组/规则/前置校验失败拒更，且 `Subs.Update` 每次清空全部已选节点 `Selected` 与手动设置的 `Detour`！ | 将 `convert.MaxBytes` 提升至 `10 MiB`；节点 ID 优先基于 `(subID, Tag)` 稳定映射或更新时按 `Tag` 自动迁移 `Groups`/`Rules`/`Detour`/`Selected` 引用。 |
| **停核门禁与无代理拉取死结** | [subs.go](file:///d:/do/singbox-gui/internal/app/subs.go#L90)<br>[settings.go](file:///d:/do/singbox-gui/internal/app/settings.go#L88)<br>[boxinclude/registry.go](file:///d:/do/singbox-gui/internal/core/boxinclude/registry.go#L75-L85)<br>[validate.go](file:///d:/do/singbox-gui/internal/spec/validate.go#L58-L79) | 挂着代理时禁止新增订阅/修改设置（必须先断网停核！），而停核后 `raw.githubusercontent.com` 与海外订阅地址在大陆网络下又无法直连下载；此外未注册已编译的 DoQ/DoH3 DNS 传输，且禁止 `local`/`dhcp` 与域名形式 DoH（如 `dns.alidns.com`）。 | 移除 `Subs` 与 `Settings` 的 `requireStopped`，统一走 `Session.reconfigure` 热重载；内核运行时优先经本地 `MixedPort` 拉取订阅与 `.srs`（失败回退直连 + 支持镜像前缀）；注册 DoQ/DoH3 并支持 `local` DNS 与带 bootstrap `domain_resolver` 的域名 DoH/DoT。 |

---

### 1.6 工程一致性与文档漂移清单（Documentation & Consistency）

1. **[.keys/README-KEYS.md](file:///d:/do/singbox-gui/.keys/README-KEYS.md#L15)**：仍写着去修改早已删除的 `updater.go` 中的 `currentAppVersion`（现已改为 [version.go](file:///d:/do/singbox-gui/internal/release/version.go) `-ldflags` 注入）。
2. **[PLAN.md](file:///d:/do/singbox-gui/docs/plan/PLAN.md#L48-L54) & [api.md](file:///d:/do/singbox-gui/docs/plan/api.md#L72-L250)**：`PLAN.md` 仍写服务位于 `Program Files` 与 `kbinani/screenshot`；`api.md` 多处残留“当前 P1 子集未公布 `system.service`/`system.tun`”的过时警告，且漏记 `System.InstallUpdate`、`Scenes` 等新接口。
3. **[README.md](file:///d:/do/singbox-gui/README.md#L10)**：要求 `pnpm 11`，而锁文件 `pnpm-lock.yaml` 实际为 `pnpm 9` 格式（`lockfileVersion: '9.0'`）。
4. **内部错误语言与脆弱字符串匹配**：[updater.go](file:///d:/do/singbox-gui/internal/app/updater.go#L123) 用 `strings.Contains(err.Error(), "newer")` 判断英文错误子串，应改为 `errors.Is(err, update.ErrVersionNotNewer)`。

---

## 第二部分：UI 交互缺陷与视觉审美重构方案

### 2.0 原设计稿视觉基准 vs 当前实现退化对照

````carousel
![原设计稿：节点页 4 列紧凑可点击网格卡片与地区徽章](/C:/Users/ILH/.gemini/antigravity/brain/72997316-cadd-4d04-86d7-89c468d6cfc9/proxies.png)
<!-- slide -->
![原设计稿：概览页平滑贝塞尔渐变面积图与清晰双栏卡片](/C:/Users/ILH/.gemini/antigravity/brain/72997316-cadd-4d04-86d7-89c468d6cfc9/overview.png)
<!-- slide -->
![原设计稿：订阅页紧凑四宫格导入入口与无内联大表单列表](/C:/Users/ILH/.gemini/antigravity/brain/72997316-cadd-4d04-86d7-89c468d6cfc9/subs.png)
<!-- slide -->
![原设计稿：设置页克制的单行配置与弹窗收纳](/C:/Users/ILH/.gemini/antigravity/brain/72997316-cadd-4d04-86d7-89c468d6cfc9/settings.png)
````

> [!IMPORTANT]
> 对比 `docs/design/shots/` 原设计稿与当前 Svelte 5 代码可见：在 `v0.3.0`–`v0.4.0` 快速堆叠新功能（链式前置、网络场景、分流 DNS、多端口入站）的过程中，大量复杂 CRUD 表单被直接平铺塞进卡片与列表行内，导致原本克制优雅的桌面工具界面出现了明显的**“套娃边框（Box-in-Box）”、“按钮汤（Button Soup）”与交互心智割裂**。

### 2.1 前端功能与交互心智 Bug 清单

1. **设置页「双轨保存」心智严重割裂 + 切页静默丢弃修改**（[SettingsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SettingsPage.svelte#L78-L86)、[NetworkRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/NetworkRows.svelte#L81)、[ScenesRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/ScenesRows.svelte#L75)）：
   - 主题、协议注册、安装服务、备份导出是**立即生效**；而语言切换、添加入站端口、添加分流 DNS、添加网络场景则是**草稿态且在内核运行时全部禁用保存**！点击 `[+ 添加]` 后界面立刻渲染出带开关和 `[复制 http://127.0.0.1:7891]` 按钮的卡片，给用户造成“已生效”假象，结果一切换侧边栏页面草稿被静默销毁。
2. **切换语言点击「还原」导致界面语言与后端状态永久错位**（[GeneralRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/GeneralRows.svelte#L28-L31)）：
   - 点 `English` 立即调用 `i18n.set('en-US')` 改写全局界面，同时又触发底部 `SaveBar` 报错“内核运行中无法保存”；此时点「还原」只回滚了 `draft.language`，界面却留在英文。语言应与主题一样即时独立持久化，无需停核也无需走 `SaveBar`。
3. **`UrlImportDialog` 自定义 User-Agent 顺序写反导致首导必败**（[UrlImportDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/subs/UrlImportDialog.svelte#L57-L65)）：
   - 先用默认 UA 调 `subs.importUrl(...)` 下载订阅，成功后再调 `subs.setUserAgent(...)`！遇到校验 `Shadowrocket` / `Clash.Meta` UA 才下发节点的机场，首次导入直接失败。应将可选 `userAgent` 直接作为 `AddFromURL` 参数一并传入。
4. **运行代理时锁死整个订阅导入面板**（[SubsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SubsPage.svelte#L39-L40)）：
   - `locked = core.running || core.transitioning` 导致开启代理期间（99% 的日常时间）所有导入磁贴全部置灰不可点且无任何悬停原因说明。
5. **新建分组默认暗选前 2 个节点 + 危险删除无二次确认**（[GroupDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/nodes/GroupDialog.svelte#L65-L97)、[TunRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/TunRows.svelte#L166-L233)）：
   - 新建策略组时静默勾选 `list.nodes.slice(0, 2)`，用户搜索 `"US"` 点“全选可见”会把隐藏的前两个香港节点误塞进美国组；且「删除分组」、「卸载系统服务」、「清空全部排除网段」均无 `ConfirmDialog` 确认。
6. **多处模态框可访问性与状态缺陷**：
   - `prefers-reduced-motion: reduce`（[base.css](file:///d:/do/singbox-gui/frontend/src/styles/base.css#L636)）设置 `animation-duration: 0.01ms !important`，导致 `infinite` 旋转加载图标以屏幕刷新率疯狂频闪！
   - `ShareDialog`（[ShareDialog.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/ShareDialog.svelte#L128)）将 `data-autofocus` 绑在初始 `disabled` 的复制按钮上，导致焦点逃逸出模态框；
   - `BackupRows`（[BackupRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/BackupRows.svelte#L168)）恢复跨机备份输错一次口令直接关闭弹窗清空已选文件路径；
   - `ScenesRows`（[ScenesRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/ScenesRows.svelte#L220-L225)）首选出站下拉框漏掉了自定义策略分组（只列了单节点）；
   - `DnsRows` 与 `TunRows` 在同一设置页重复放置了两个绑定同一字段的 `FakeIP` 开关；`MTU` 输入框无客户端范围校验。
7. **连接页缺少列排序与冻结功能**（[conns-view.ts](file:///d:/do/singbox-gui/frontend/src/lib/conns-view.ts#L175-L177)）：
   - 写死按新建时间倒序，无法按「实时下载速率 `↓` / 累计流量 / 进程名」排序排查跑流量的元凶进程，且每秒新连接不断把表格往下顶导致点歪操作按钮。

---

### 2.2 视觉审美、色彩对比度与分页面重构设计

1. **色彩对比度（WCAG AA 合规修正）与首屏闪黑修复**：
   - **暗色模式主按钮对比度不及格**：当前 [tokens.css](file:///d:/do/singbox-gui/frontend/src/styles/tokens.css#L25-L26) 中白色文字 `#fff` 叠在 `--accent: #6f8dff` 上对比度仅 **2.96:1**，悬停 `--accent-strong: #8ea6ff` 时更跌至 **2.18:1**（远低于 4.5:1 标准，发白刺眼）。**修改方案**：将主按钮填充色拆分为独立 Token `--btn-primary-bg: #4c6ef5`（悬停 `#5c7cfa`），保留 `#6f8dff` 用于文字高亮与图表线条；同时将暗/亮色下的三级辅助字色 `--text-3` 从 `#6a717e` / `#8a919e` 提亮/加深至 `#858d9d` / `#6b7280`（达到 ≥ 4.5:1）。
   - **首屏闪烁**：将 [index.html](file:///d:/do/singbox-gui/frontend/index.html#L10-L15) 硬编码背景色与 `--bg` 完全对齐。
2. **Windows 11 桌面壳层对齐细节**：
   - **顶栏与侧栏基线错位 10px**：[Sidebar.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Sidebar.svelte#L89) 的 `padding-top: 10px` 导致左上角 `Ferry 渡` 比右侧 `TitleBar`（`height: 36px`）低了 10px，且顶部 10px 缝隙无法拖拽窗口；同时 [Dialog.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Dialog.svelte#L153) 的 `.overlay { inset: 36px 0 0; }` 横向一刀切穿侧栏 Logo 中部！**修改方案**：统一侧栏顶部 Brand 区高度为 `40px` 与 `TitleBar` 水平对齐，全顶栏区补齐 `--wails-draggable: drag`；模态框遮罩改为覆盖主内容区或全窗口圆角遮罩；恢复侧栏右侧微胶囊计数徽章（节点数 / 活跃连接数）。
3. **分页面视觉减负与审美升级**：
   - **节点页（最高优先级重塑）**：回归原设计稿的**响应式多列紧凑网格卡片（2~3 列自适应，支持视图切换）**！整张卡片可点击直接选中节点（左侧微妙竖条 + `--accent-soft` 底色指示当前选中，彻底消灭因隐藏 `[使用]` 按钮造成的 68px 错位）；移除卡片内重复的第二遍协议文字；将低频操作（`设置前置代理`、`复制分享`、`编辑/克隆`、`收藏`）收进悬停显现的紧凑图标组或右键上下文菜单；内置地区国旗/代码胶囊自动识别（HK/TW/JP/SG/US）与按延迟排序按钮。
   - **概览页**：将 `HeroCard` 内嵌套的「自动场景提示条」提炼为顶栏右侧轻巧的状态胶囊（避免撑高左卡拉空右卡）；恢复 [Sparkline.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Sparkline.svelte) 的 Catmull-Rom 三次贝塞尔平滑曲线 + 渐变面积填充 + 虚线参考网格；在底部右侧补齐高价值的「实时应用流量 Top 5」卡片，与左侧订阅用量形成均衡双栏；为运行时长与秒数加上 `font-variant-numeric: tabular-nums` 消除数字跳动。
   - **订阅页**：将常驻占掉半屏高度的 [PasteImport.svelte](file:///d:/do/singbox-gui/frontend/src/pages/subs/PasteImport.svelte) 改为点击「粘贴链接/内容」磁贴弹出的模态框；订阅卡片上的红色边框 `删除` 按钮降级为与其他图标一致的静音图标（悬停变红 + 二次确认），避免危险按钮抢夺全页视觉焦点；区分「图片二维码」与「屏幕扫码」图标。
   - **规则页**：顶部操作栏随当前 Tab 动态切换（在「规则集」Tab 只显示 `[+ 添加远程规则集]` 与 `[全部更新]`，不再叠两层工具栏）；在规则列表顶部补齐即时搜索框與拖拽手柄；将口语化的“懒人预设”更名为更契合产品气质的 **「分流预设方案」**。
   - **连接与日志页**：修正连接页上传箭头颜色为统一的 `--chart-up`（紫色）而非警告黄 `--warn`；为右侧 `sticky` 操作列增加滚动阴影遮罩；增加表头点击排序（`↓ 速率`、`↑ 速率`、`总流量`、`时长`）与悬停暂停行重排防误触。
   - **设置页**：将 10 个平铺超长分区收敛整合为 **6 个清爽分组**，并将「多端口入站编辑」、「分流 DNS 规则编辑」、「自动网络场景编辑」、「TUN 排除网段管理」从行内多排表单抽离为摘要行（如 `已启用 2 个附加端口 · [管理]`）+ 独立抽屉/弹窗；废除“必须手动停核才能点保存”的反直觉锁，改为实时校验自动应用（需重载内核的项防抖合并热重载并显示轻量状态提示）。

---

### 2.3 动效与微交互工程打磨表（Design Engineering Review）

| Before | After | Why |
| :--- | :--- | :--- |
| `base.css:632-638` — `prefers-reduced-motion: reduce` 下全局强制 `* { animation-duration: 0.01ms !important; }` | 移除位移类 `transform` 动画，将 `.spin > svg.i, .spinner` 设为 `animation: none`（改用静态或柔和透明度呼吸），保留 `120–150ms` 的 `opacity` / `background-color` 过渡 | `0.01ms` 叠加 `infinite` 会令测速与加载图标以 60/144Hz 剧烈频闪；减弱动态应消除前庭眩晕位移而非破坏状态反馈 |
| `base.css:197-286`、`HeroCard.svelte:219`、`ImportTiles.svelte:70` — 所有 `.btn`、`.icon-btn`、`.power` 大开关与导入磁贴均无 `:active` 按压反馈 | 增加 `transition: transform 140ms cubic-bezier(0.23, 1, 0.32, 1), background-color 150ms ease;` 及 `:active:not(:disabled) { transform: scale(0.97); }`（圆形电源键用 `scale(0.95)`） | 缺乏按下瞬间的物理微缩会让桌面软件显得僵硬迟钝；`scale(0.97)` 提供即时的触觉确认感 |
| `App.svelte:97-104` + `base.css:126-139` — 使用快捷键 `Ctrl+1…7` 切页时仍播放 `translateY(4px)` 的 `page-in` 入场动画 | 键盘快捷键触发导航时跳过位移动画（直切），鼠标点击侧栏时仅做 `120ms` 极轻柔透明度过渡 | 高频键盘操作严禁附带位移动画，否则会产生明显的跟手延迟感 |
| `Segmented.svelte:81-108` & `RulesPage.svelte:221-250` — 分段控制器（规则/全局/直连）与 Tab 下划线在切换时瞬间跳变 | 使用共享滑块指示器配合 `transform: translateX(...)` 与 `cubic-bezier(0.23, 1, 0.32, 1)`（`180ms`）平滑滑动 | 保持空间连续性，清晰传达焦点移动方向，显著提升核心模式切换的精致感 |
| `Dialog.svelte:124-178` — `{#if open}` 打开有动画，关闭时 `0ms` 硬切瞬间消失 | 采用不对称进出场过渡：入场 `180ms cubic-bezier(0.23, 1, 0.32, 1)`（`scale(0.96)` + `opacity: 0 -> 1`），退场加快至 `130ms ease-out`（`scale(0.97)` + `opacity: 1 -> 0`） | 模态框 0ms 凭空消失会产生生硬断裂感；响应用户关闭动作时退场比入场快约 30% 最干脆利落 |
| `Toasts.svelte:38, 86-95` — 对 `bottom` 属性做过渡，使用不可打断的 `@keyframes`，且鼠标悬停时倒计时继续自动销毁 | 改用 GPU 合成层 `transform: translateY(...)` 与 `@starting-style` CSS `transition`，并在 `pointerenter` / `focusin` 时暂停自动消失计时器 | 动画化 `bottom` 每帧触发 Layout 重排；悬停暂停方便用户从容阅读或复制报错详情 |
| `Switch.svelte:25-62` — 拨动开关仅做线性平移，按下无物理形变 | 按住 `:active:not(:disabled)::after` 时微展圆点宽度（`14px -> 17px`）并采用 `180ms cubic-bezier(0.23, 1, 0.32, 1)` 弹性曲线 | 赋予高频开关类似原生系统的清脆弹簧阻尼手感 |
| `base.css:215, 283`、`NodeCard.svelte:155` — `:hover` 样式未加指针媒体查询门控 | 将悬停背景/位移包裹在 `@media (hover: hover) and (pointer: fine)` 内 | 避免在 Windows 11 触屏二合一笔记本上点按后残留粘滞的 `:hover` 状态 |
| `Sparkline.svelte:37-62` — 折线图使用生硬直线段 `L` 且无渐变填充 | 升级为单调三次贝塞尔平滑路径 + `--accent` 纵向线性渐变面积填充（`0.22 -> 0`）+ 3 条细虚线参考轴 | 消除每秒刷新时的尖锐锯齿感，还原原设计稿的仪表盘质感 |

---

## 第三部分：项目迭代方向与具体落地指南（该怎么做）

围绕你提出的 **「稳定、速度快、兼容性高、有一定自定义玩法 + 审美在线」** 核心诉求，建议规划 **4 个递进迭代里程碑（v0.4.1 → v0.7.0）**：

```mermaid
flowchart LR
    P1["Phase 1 (v0.4.1)<br/>止血与零断流稳定底座"] --> P2["Phase 2 (v0.5.0)<br/>全协议与真实订阅兼容突围"]
    P2 --> P3["Phase 3 (v0.6.0)<br/>极速热重载、缓存与 UI 焕新"]
    P3 --> P4["Phase 4 (v0.7.0)<br/>高阶自定义玩法工坊"]
```

---

### 方向一：把「稳定性」做到无感常驻（Zero-Drop Stability）—— 怎么做？

1. **重构网络监听与 TUN 自愈状态机（修好 `[P0-4]`、`[STB-4]`）**：
   - 在 `internal/netmon/monitor_windows.go` 中补齐 `RegisterSuspendResumeNotification` 捕获现代笔记本 S0ix 现代待机与 S3 睡眠唤醒；将 `syscall.NewCallback` 改为 `sync.Once` 全局单例。
   - **变“盲目重启”为“健康探测后按需自愈”**：在回调层过滤掉 `FerryTun` 自身的接口变更；合并场景与自愈防抖定时器（统一 2.5s）：先用 `GetIpForwardTable2` 计算真实物理网卡指纹执行 `EvaluateScene`；若未触发重配，仅当「刚从睡眠唤醒」或「探测发现 `FerryTun` 适配器丢失 / Clash API 无响应」时才重启内核——普通路由表小幅刷新完全交由 `sing-box` 内置的 `auto_detect_interface` 无损接管，彻底终结切网/续租断流！
2. **修复状态持久化与系统退出闭环（修好 `[P0-1]`、`[P0-5]`、`[STB-1]`、`[STB-3]`、`[STB-7]`）**：
   - 修复 `applySettingsToConfig` 保留 `Tun.Enabled`；内网 DNS 开关仅作用于带 `intranet` 标签的 DNS 规则。
   - 只读轮询严禁自动唤醒 Windows 服务；新增隐藏顶层窗口监听 `WM_QUERYENDSESSION` / `WM_ENDSESSION` 确保关机必清系统代理；重构 NSIS 脚本实现优雅停进程、轮询服务停止与静默升级后自动重拉起客户端。
3. **补齐安全纵深闭环（修好 `[P0-6]`、`[SEC-1..3]`）**：
   - 修复 GitHub Actions 环境变量传参；安装服务时强制接管 `ProgramData\Ferry` 目录 Owner 为 `Administrators` 并逐级向上校验；为远程 `.srs` 下载加上内网/环回 IP 拨号阻断。

---

### 方向二：把「速度」推向极致（内核转发快 + 切节点快 + 界面响应快）—— 怎么做？

1. **开启 `bbolt` 持久化缓存 + 校正 DNS 与 TUN 黄金参数（修好 `[PERF-1]`、`[PERF-4..7]`）**：
   - 在 `internal/core/host/instance.go` 启用 `Experimental.CacheFile`（`StoreFakeIP: true, StoreRDRC: true`），实现重启/热重载后 **0ms 恢复 FakeIP 映射且绝不串号**。
   - 在 `compileDNS` 补齐 `clash_mode: "global"` 远端解析规则、`independent_cache: true` 及纯直连进程绕过 FakeIP 规则；在 `boxinclude` 注册已编译好的 **DoQ (`quic://`) 与 DoH3 (`h3://`)** 低延迟加密 DNS。
   - 将默认 TUN MTU 调整为 **`1500`**（消除 QUIC/Hysteria2 分片黑洞），`sniff` 超时收敛至 **`100ms`**，并为 `selector` 开启 **`"interrupt_exist_connections": true`**——点击切换节点的瞬间立即切断旧节点僵死复用流，新连接毫秒级切到新节点！
   - 面向后续升级 `sing-box 1.15+` 提前做好兼容准备：弱化 UI 对 `gvisor` 栈的暴露，默认引导至吞吐更高、CPU 占用更低的原生栈。
2. **消除免停机热重载摩擦与 IPC/遥测轮询空转（修好 `[PERF-2..3]`、`[PERF-8]`）**：
   - **彻底移除设置保存与订阅增删的“必须先停止内核”限制**：UI 类设置（语言、主题、自启、更新通道）直接写盘即时生效；网络/规则类变更走事务化 `Session.reconfigure`（若仅改分组选择或代理模式走 Clash API 0 中断切换）。
   - 缓存 `Router` 服务客户端句柄（砍掉每分钟 300 次 SCM 查询）；将 `/connections` 合并为单次采集，窗口隐藏或不在连接页时按需降频/停推连接明细。
3. **前端渲染全面虚拟化**：
   - 为「节点网格/列表」、「实时连接表」、「实时日志流」、「规则表」封装统一的轻量虚拟滚动容器（仅渲染视口内 20~40 行），彻底解除 300 条连接 / 1000 条日志硬截断，即使导入 2000 个节点也能 60fps 丝滑滚动。

---

### 方向三：实现「高兼容性」（通吃主流机场面板与分享格式）—— 怎么做？

1. **把转换器从“洁癖式一票否决”升级为“宽进严出 + 优雅降级”（修好 `[P0-2]`、`[P0-3]`）**：
   - **订阅级容错**：解除 `1 MiB` 硬限制至 `10 MiB`；区分 `Warnings` 与 `Skipped`，允许含少量不支持节点的混合订阅正常导入并自动定时更新。
   - **分组级容错**：在 `convertGroups` 中原生映射 `"REJECT" -> "__block"`，忽略 Clash 装饰属性（`icon`、`hidden`、`lazy`），自动过滤掉被跳过节点的悬空引用，将 `fallback` 映射为高容差自动容灾组。
   - **稳定节点标识与代理拉取闭环**：将订阅节点的用户态引用（收藏、手动前置 `Detour`、自定义分组成员、当前选中项）在更新时按 `(subID, Tag)` 智能继承迁移；当内核运行中拉取订阅或 `.srs` 规则集时，支持**「优先走当前代理 → 失败回退直连」**双通道策略与 GitHub 镜像加速源配置。
2. **一次性补齐 `sing-box v1.14.4` 已内置但被封禁的高频协议能力**：
   - **Shadowsocks**：开启全部 `2022-blake3-*`、`xchacha20-ietf-poly1305`、`uot`（UDP over TCP）及内置 `obfs-local` / `v2ray-plugin`；
   - **Hysteria2 & TUIC**：支持端口跳跃（`mport` / `ports` -> `server_ports` + `hop_interval`）、Clash 字符串带宽解析（`"100 Mbps"`）、`alpn`、`zero_rtt_handshake`、`heartbeat`；
   - **VLESS / VMess / Trojan**：自动转换 WS 路径中的 `?ed=2048` 为 `max_early_data`（救活全网 CF Workers 节点），开放 `httpupgrade`、`http` (`host`)、gRPC `multi`、`packet_encoding` (`xudp` 游戏 FullCone NAT 必备) 与 Trojan Reality；
   - **通用增强**：开放 `multiplex` (`smux`/`yamux`/`h2mux`/`brutal`)、TLS `ech` 与 `fragment`/`record_fragment`、WireGuard Base64 `reserved` 及本地 `local`/`dhcp` DNS 与域名 DoH/DoT（自动挂接 `__dns_bootstrap` 防死锁）。
   - **自动化兼容回归库**：在 `internal/convert/testdata/` 建立真实脱敏样例库（覆盖 v2rayN、3x-ui、Sub-Store、Mihomo、Shadowrocket、Hiddify 导出的混合配置），用 Golden Test 锁死兼容性。

---

### 方向四：打造有辨识度的「自定义玩法」（易上手、上限高、依然安全）—— 怎么做？

在不破坏 Ferry「服务端不跑任意外部进程、不裸奔不安全路径」安全底线的前提下，可以开放 **6 项极具吸引力的进阶自定义玩法**：

1. **正则智能自动分组 + 订阅节点清洗流水线（零维护成本玩转多机场）**：
   - **订阅级预处理（Pre-Filter & Rename）**：每个订阅可配置「排除正则」（如自动剔除 `剩余流量|到期|官网|套餐|倍率.*[3-9]x`）、「保留正则」及「节点重命名前缀/正则替换」（例如自动给 A 机场加 `[主力] ` 前缀）。
   - **动态正则策略组（Dynamic Regex Groups）**：新建 `select` / `urltest` / `fallback` 分组时，支持切换为「按正则自动匹配模式」（例如 `(?i)HK|香港|Hong Kong` 叠加限定来源订阅），每次订阅后台更新自动纳管新节点，彻底告别“机场换一次 IP 自定义分组就失效”的痛点！
2. **故障转移组（Sticky Fallback）与精细化健康检查**：
   - 新增「故障转移（固定出口，仅断连切换）」分组模式与可调 `tolerance` / `interval` / 自定义测速 URL，专为 **ChatGPT / Claude 防风控锁区、SSH 终端长连接、外服联机游戏** 场景量身打造。
3. **单节点工坊（自建节点向导 + 克隆改链 + 受控 JSON 专家编辑）**：
   - 支持**手动新建/编辑单节点**（表单 + 经过 `policy` 净化器校验的 JSON 双视图）、**一键克隆节点**（例如把某个香港直连节点克隆一份，专门挂上前置中转变成「香港落地-经由专线」，原节点保持不动）、自定义节点别名（订阅更新不覆盖）。
4. **原生免流/直连抗干扰黑科技：按规则启用 `TLS Fragment` + 自定义 `Hosts`**：
   - 利用 `sing-box 1.14` 原生路由动作 `route` 中的 `tls_fragment` / `tls_record_fragment` 能力，在规则编辑器增加**「直连 + TLS 分片抗 SNI 阻断」**动作！让高级玩家可以配置 Steam 社区、GitHub、Discord 等支持直连分片的域名不消耗机场流量高速直连；同时在 DNS 页提供轻量可视化 `Hosts` 静态映射表。
5. **配置模板覆写（Safe Mixin / Pre-Post Rules）**：
   - 在「开发配置 / 高级工坊」提供经过 `RunSpec` 安全校验的**「前置自定义路由规则 / 自定义出站模板（Mixin）」**导入导出能力：玩家可以把调校好的分流方案、AI 专属规则包 + 策略组模板导出为单文件 `.ferry-pack.json` 一键分享给朋友或社区复用。
6. **节点深度体检箱（延迟排序 + TCP/HTTP 双模测速 + 落地出口 IP/解锁速查）**：
   - 节点页增加一键「按延迟升序排列」、「清理超时失效节点」；点击节点详情可发起一次轻量请求检测该节点的**真实落地出口 IP、ASN 运营商与国家地区**（验证链式代理 `detour` 是否真的生效落到了目标住宅 IP！）。

---

## 第四部分：教训总结（Lessons Learned）、预防措施与待确认事项

### 4.1 教训总结与项目工程规则升级建议

1. **教训一：子结构体字面量全量重建极易引发“隐式零值丢失”**（如 `[P0-1]` 重建 `spec.Tun{...}` 丢掉 `Enabled`，`[P0-5]` 全量循环改写 `DNS.Rules`）。
   - **预防措施**：凡涉及部分视图（`SettingsValue`、`Scene`）回写核心状态（`RunSpec`）的函数，**禁止构造空字面量覆盖原结构体**，必须先拷贝原结构体（`tun := config.Inbound.Tun`）再逐字段赋新值，并编写跨接口往返不变性测试（Round-Trip Property Test）。
2. **教训二：Win32 / 系统级监听不能只测“Context 取消能否退出”，必须验证真实内核事件语义**（如 `[P0-4]` `HWND_MESSAGE` 静默丢弃 `WM_POWERBROADCAST`，以及 TUN 自身路由变动触发自杀循环）。
   - **预防措施**：任何系统自愈动作必须具备**因果幂等判定**（先检查健康度或真实物理状态差异，再决定是否重启内核），并在 `scripts/verify-machine.ps1` 中纳入真实启动 TUN 静置 10 秒断言无额外内核重启（`RestartCount == 0`）的验收门禁。
3. **教训三：协议白名单安全净化 ≠ 对非安全类客户端元字段一刀切拒收**（如 `[P0-2]`、`[P0-3]` 因 Clash `icon`/`lazy`/`alpn` 或 1 条废弃节点拒绝整份订阅）。
   - **预防措施**：严格区分**安全边界字段**（本地文件路径、可执行命令——必须 100% 拒绝）与**生态互操作元字段**（图标、懒加载、重复同值参数、部分不支持的单节点——应当安全忽略或局部跳过并给出清晰可展开的诊断提示）。
4. **教训四：功能叠加期若缺乏容器收纳规范，极易侵蚀原有 UI 秩序**。
   - **预防措施**：确立前端组件铁律——超过 3 个输入控件的复杂子配置一律使用「摘要行 + 弹窗/抽屉」模式；所有列表超过 50 项必须接入虚拟滚动；所有颜色 Token 变更必须在单测中跑通 WCAG AA 对比度断言。

### 4.2 待实机环境验证与需你决策的事项（Unresolved & Decisions Needed）

1. **实机硬件休眠验证**：修复 `RegisterSuspendResumeNotification` 后，需在支持现代待机（S0ix Connected Standby）与传统 S3 睡眠的实机笔记本上核验合盖唤醒后的 Wintun 恢复耗时。
2. **上游 `sing-box` 版本演进策略**：当前锁定 `v1.14.4` 非常稳健；若后续需要原生支持 Xray 生态近期兴起的 **`XHTTP / SplitHTTP`** 传输协议，或跟进 `v1.15` 移除 `gvisor` 栈减重（可再缩减数 MB 体积），需评估是否规划升级内核分支。
3. **迭代启动优先级确认**：你可以直接指示从哪一部分开始动手修改代码（例如：**先一次性修复全部 P0 阻断缺陷 + 协议兼容包**，还是**同步启动节点页/设置页的 UI 视觉重构**）。

---

## 落地状态追踪（2026-12-01 全量完成）

- **第一部分（P0-1~6、SEC-1~5、STB-1~9、PERF-1~10、1.5 协议兼容、1.6 文档一致）**：✅ 已全部落地并通过双标签单测与回归断言。
- **第二部分（2.1 交互修复、2.2 视觉/对比度/分页面重构、2.3 动效微交互）**：✅ 已全部落地并通过 `svelte-check`、WCAG AA 对比度单测与全套无头 Chromium 冒烟测试。
- **第三部分（方向一～四）**：
  - 方向一～三补强（Clash API 响应健康探针、`RestartCount`、原生 TUN 栈引导、公网 HTTPS `GitHubMirror` 加速镜像、6 大客户端 `internal/convert/testdata/` Golden 回归库）：✅ 已完成。
  - 方向四六大自定义玩法工坊（订阅正则清洗流水线 + 动态正则策略组、粘性故障转移组 `fallback`、单节点工坊/克隆改链/持久化别名、直连 `TLS Fragment` + 静态 `Hosts` 表、`.ferry-pack.json` 配置包导入导出、TCP/HTTP 双模测速 + 清理超时节点 + 落地出口 IP/ASN 体检）：✅ 前后端与 Demo 模式已全链路完成。
- **第四部分（教训总结与工程防线）**：
  - [docs/ENGINEERING_RULES.md](file:///d:/do/singbox-gui/docs/ENGINEERING_RULES.md)（四大工程铁律固化）：✅ 已创建。
  - [internal/app/roundtrip_property_test.go](file:///d:/do/singbox-gui/internal/app/roundtrip_property_test.go)（跨接口往返不变性与路由抖动零误重启属性测试）：✅ 已完成。
  - [scripts/verify-machine.ps1](file:///d:/do/singbox-gui/scripts/verify-machine.ps1)（`[5/5]` TUN 零重启门禁与 `-CheckTunIdle` 10 秒实机核验 / S0ix/S3 核验指引）：✅ 已升级。
