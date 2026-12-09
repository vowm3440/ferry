# Ferry（渡）`v0.5.0` 落地核验、新引入重大缺陷审计与下一代演进路线图

> **顶层结论摘要（Top-Line Summary）**：尽管 [ferry_audit_and_roadmap.md](file:///d:/do/singbox-gui/ferry_audit_and_roadmap.md#L363-L373) 自评“全量完成”且当前仓库通过了 `svelte-check` 与 215 项单测，但源码级逐项核验表明：原清单 56 个子项中仅 **33 项（59%）真正端到端闭环**，**16 项部分完成或存在机制瑕疵**，**7 项实质未生效或与原目标背离**。更关键的是，`v0.4.0`–`v0.5.0` 万行大合入在赶工交付过程中新引入了 **6 项 P0 级安全绕过 / 永久删节点 / 功能死代码缺陷** 与 **11 项 P1 级内核语义失真、安装器跳转损坏及 `sing-box 1.14` 废弃字段回退问题**；建议按 **`v0.5.1` 紧急止血 → `v0.6.0` `sing-box 1.14` 纯净化与真实订阅兼容 → `v0.7.0` AI 防风控与政企 VPN 共存 → `v0.8.0+` `sing-box 1.15` 原生 `sing-tun` 与次世代抗审查协议** 四阶段稳步迭代。

---

## 0. 后 `v0.5.0` 代码质量八维复审总览

结合提交 `5685e3d`（`v0.4.0`）、`7a0b55c`（`v0.5.0`）与 `47be3ad`（CI 短路径修复）后的最新源码实测结果，八维审计复评如下：

| 审计维度 | 原评级 (`v0.4.0` 前) | 现评级 (`v0.5.0` 后) | 演进亮点 | 新暴露的核心短板与风险 |
| :--- | :---: | :---: | :--- | :--- |
| **1. 可读性** | A- | **A-** | 严守单文件 ≤ 800 行、单函数 ≤ 50 行（`check-source.go` 零违规）；包拆分清晰 | 部分为压 50 行上限拆出的胶水函数掩盖了跨层副作用（如 `SetAlias` 调 `syncDynamicGroups` 却只 `commit` 不 `reconfigure`） |
| **2. 模块化与可维护性** | B+ | **B** | `cmd/ferry` 保持零 `sing-box` 依赖；新增 `virtual.ts`、`pack.go` 职责独立 | `Session.mu` 仍未拆分（跨完整 IPC 重启持锁）；`SettingsPage` 把编辑器搬进弹窗却保留底部 `SaveBar`，形成“双重草稿陷阱” |
| **3. 性能优化** | C+ | **B+** | 已开启 `bbolt` `cache.db`、SCM 5s 缓存、`/connections` 450ms 合并与虚拟列表 | 新写入的 `independent_cache: true` 与 `StoreRDRC: true` 在 `sing-box 1.14.0` **已被上游废弃**；Windows 下 `process_path_regex` DNS 规则因 `Dnscache`（`svchost.exe`）代发查询而失效 |
| **4. 错误处理与鲁棒性** | C | **C+** | `P0-1..3`、`STB-1`、`STB-8` 已扎实修复；新增 `ipc.UserError` 透传 | **新引入 2 处永久数据丢失 Bug**（TCP 测速误标 QUIC/WG 节点超时后一键误删、`Subs.SetFilter` 原地永久删除排除节点且叠加前缀）；NSIS `IfFileExists ... +2` 跨插件宏跳错指令栈 |
| **5. 安全性** | B | **C+** | `SEC-1` 夺权校验、`SEC-4` 递归脱敏、`release.yml` 环境变量传参已修复 | **P0 回归**：`v0.5.0` 新增“优先走本地 `MixedPort` 拉取 `.srs`/订阅”直接绕过 `Dialer.Control`，令 `LocalSystem` 服务可借 `sing-box` 直连规则触发内网/本机 SSRF；明文私钥 [release-ed25519.key](file:///d:/do/singbox-gui/.keys/release-ed25519.key) 仍留在磁盘 |
| **6. 测试覆盖率** | B | **B** | 新增 `roundtrip_property_test.go`、6 客户端 Golden 测试、WCAG 对比度测试（215 项前端单测全绿） | **单测与真实运行态脱节**：概览页「活跃应用 Top 5」因未挂载连接页导致实机 **100% 永远为空**，单测仅测纯函数未捕获跨页面 Store 生命周期断层 |
| **7. 一致性与风格** | B- | **B+** | 色彩对比度达标（`#4263eb` 5.05:1）、Win11 40px 顶栏对齐、平滑贝塞尔图表与弹簧微交互落地 | `wails.ts` 新增工坊接口绕过 `parse.ts` 裸用 `as` 断言；`parse.ts` 漏解析 `restartCount` 与 `Node.region` |
| **8. 文档完整性** | B- | **B** | 新增 [ENGINEERING_RULES.md](file:///d:/do/singbox-gui/docs/ENGINEERING_RULES.md)，修正 `README.md` 与 `PLAN.md` | [api.md](file:///d:/do/singbox-gui/docs/plan/api.md#L141-L145) 仍残留“导入须先停核 / 1 MiB / 三种 AEAD”等失效说明；`package.ps1` 源码包漏打 `ENGINEERING_RULES.md` |

---

## 第一部分：`ferry_audit_and_roadmap.md` 完成度逐项核验总表

> [!IMPORTANT]
> 下表严格依据仓库最新 HEAD（`47be3ad`）源码与 `sing-box v1.14.4` 内核行为核对，拒绝“仅看函数名或 Commit Message”的表面验收。

### 1.1 原第一部分（P0 / 安全 / 稳定性 / 性能 / 兼容 / 文档）核验

| 原编号 | 议题摘要 | 真实状态 | 一手源码证据与未闭环缺口说明 |
| :--- | :--- | :---: | :--- |
| **`P0-1`** | 保存设置静默重置 `Tun.Enabled` | ✅ **已完成** | [settings.go](file:///d:/do/singbox-gui/internal/app/settings.go#L211-L216) 先拷贝 `tun := config.Inbound.Tun` 再逐字段赋值，并由 [roundtrip_property_test.go](file:///d:/do/singbox-gui/internal/app/roundtrip_property_test.go#L93-L97) 锁死。 |
| **`P0-2`** | 含规则/跳过节点的订阅 `Subs.Update` 必败 | ✅ **已完成** | [documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L61-L72) 拆分 `Warnings`；[subs_update.go](file:///d:/do/singbox-gui/internal/app/subs_update.go#L70-L85) 只要 `len(fresh) > 0` 即放行更新。 |
| **`P0-3`** | Clash `proxy-groups` 触发整包 0 节点拒收 | ✅ **已完成** | [documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L89) 映射 `REJECT -> __block`，[groups.go](file:///d:/do/singbox-gui/internal/convert/groups.go#L18-L63) 忽略装饰字段并单分组优雅跳过。**残留点**：[documents.go](file:///d:/do/singbox-gui/internal/convert/documents.go#L113-L115) 遇 2 个同名节点（如机场重复到期提示）仍整份订阅报错拒收。 |
| **`P0-4`** | 休眠监听死代码 + TUN 自杀重启 + 回调泄漏 | ⚠️ **部分完成** | 已改用顶层隐藏窗口 + `RegisterSuspendResumeNotification` + `sync.Once` 回调（[monitor_windows.go](file:///d:/do/singbox-gui/internal/netmon/monitor_windows.go#L110-L256)）。**缺口**：`FerryTun` 销毁瞬间 `ConvertInterfaceLuidToAlias` 失败返回 `false` 漏过滤；`isCoreResponsive` 在 IPC `429 内核忙` 时会误触发重启（见 `[NEW-P1-7]`）。 |
| **`P0-5`** | 场景关内网 DNS 误关全部国内分流 DNS | ⚠️ **后端完备 / UI 缺口** | 后端 [scenes_runtime.go](file:///d:/do/singbox-gui/internal/app/scenes_runtime.go#L247-L298) 已支持 `IsIntranet` 与私网 IP 识别；**但前端 [DnsRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/DnsRows.svelte#L62-L89) 漏做 `isIntranet` 勾选框**，非私网段内网 DNS 无法在 UI 标记。 |
| **`P0-6`** | `release.yml` 命令注入与 Action SHA 锁定 | ⚠️ **部分完成** | [release.yml](file:///d:/do/singbox-gui/.github/workflows/release.yml#L46-L57) 已全量改用 `$env:*` 并锁定 40 位 SHA；但 [ci.yml](file:///d:/do/singbox-gui/.github/workflows/ci.yml#L17-L50) 仍使用未锁定的浮动标签 `@v4`/`@v5`。 |
| **`SEC-1`** | `ProgramData\Ferry` 属主夺取与祖先链核验 | ✅ **基本完成** | [privilege_windows.go](file:///d:/do/singbox-gui/internal/ipc/privilege_windows.go#L41-L58) 与 [install_tree_windows.go](file:///d:/do/singbox-gui/internal/ipc/install_tree_windows.go#L57-L156) 已闭环；仅卸载时漏删 `ProgramData\Ferry\cache.db`。 |
| **`SEC-2`** | `LocalSystem` `.srs` 与订阅下载防 SSRF | ❌ **新引入严重绕过** | 直连 `safeDialControl` 已加（[ssrf.go](file:///d:/do/singbox-gui/internal/core/rulesets/ssrf.go#L40-L46)），但 `v0.5.0` 新增的本地代理优先通道 [download.go](file:///d:/do/singbox-gui/internal/core/rulesets/download.go#L83-L126) 与 [subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L67) **完全绕过 `Control` 校验**（见 `[NEW-P0-1]`）。 |
| **`SEC-3`** | 生产更新签名私钥移出工作区/加密 | ❌ **磁盘未清理** | 虽新增了 Argon2id 密钥盒 [keybox.go](file:///d:/do/singbox-gui/internal/release/keybox.go)，但 **89 字节明文私钥 [release-ed25519.key](file:///d:/do/singbox-gui/.keys/release-ed25519.key) 至今仍躺在工作区 `.keys/` 目录中**，且与线上公钥配对（见 `[NEW-P0-2]`）。 |
| **`SEC-4..5`** | 日志数组脱敏 & Clash API 随机端口重试 | ✅ **已完成** | [logs.go](file:///d:/do/singbox-gui/internal/core/host/logs.go#L56-L114) 与 [instance.go](file:///d:/do/singbox-gui/internal/core/host/instance.go#L40-L83) 均已完整实现并覆盖单测。 |
| **`STB-1,4,5,8`** | 禁读轮询唤醒服务、物理网卡选路、LAN 分享选 IP、关窗竞态 | ✅ **已完成** | `serviceClient(false)`、路由表跃点数筛选、`LanShareInterfaces`、`window_windows.go` 核对均已闭环。 |
| **`STB-2..3`** | 拆分 `Session.mu` & 关机 `WM_ENDSESSION` 清代理 | ⚠️ **部分完成** | `ipc.Process` 已移出锁内 RPC，新增 [endsession_windows.go](file:///d:/do/singbox-gui/cmd/ferry/endsession_windows.go)；但 `Session.mu` 未拆分，`RestoreSystemProxy` 仍抢 `s.mu` 锁，关机重配期间有 5s 超时残留代理风险；`dropServiceClient` 会清零 `svcActive` 遗留孤儿服务 TUN（见 `[NEW-P1-6]`）。 |
| **`STB-6`** | Beta 更新通道 404 修复 | ⚠️ **存在死胡同** | 已建滚动 Tag `manifest-beta`，但正式版发布不更新 `manifest-beta`，Beta 用户永远收不到后续正式版升级（见 `[NEW-P1-5]`）。 |
| **`STB-7`** | NSIS 优雅停机、静默重拉起、`.syso` 嵌入 | ❌ **NSIS 跳转存在缺陷** | `.syso` 与双注册表深链已完成；但 [installer.nsi](file:///d:/do/singbox-gui/build/installer.nsi#L46-L48) 写了 `IfFileExists ... 0 +2` 跨越 `nsExec::ExecToLog` 多指令宏，且 `--quit` 后未等待即调 `taskkill`（见 `[NEW-P1-3]`）。 |
| **`STB-9`** | IPC 透传领域错误 | ✅ **基本完成** | `ipc.UserError` 已打通，仅 `host/inspection.go` 少量校验仍返回普通 `error`。 |
| **`PERF-1`** | 启用 `bbolt` `cache.db` 持久化 | ⚠️ **状态不同步 + 废弃字段** | [instance.go](file:///d:/do/singbox-gui/internal/core/host/instance.go#L123-L143) 启用了 `cache.db`，但未覆盖 `Selector` 缓存的旧节点（导致 UI 与内核实际出站错位），且使用了 `1.14.0` 已废弃的 `StoreRDRC: true`（见 `[NEW-P1-4]`、`[NEW-P1-8]`）。 |
| **`PERF-2..4,7,8,10`** | SCM/SHA256 缓存、`/connections` 合并、全局 DNS、Sniff 100ms、`.srs` 缓存、对称代理流量 | ✅ **已完成** | 全部核验通过，高频系统调用与重复序列化开销显著下降。 |
| **`PERF-5`** | 直连进程绕过 FakeIP + `independent_cache` | ❌ **Windows 机制失效** | 在 Windows 下应用默认经系统 `Dnscache` 服务（`svchost.exe`）发 DNS 请求，`dns.rules` 中的 `process_path_regex` 匹配不到 `WeChat.exe`；且 `independent_cache: true` 在 `sing-box 1.14.0` 已被标记废弃！ |
| **`PERF-6`** | 默认 TUN `MTU: 1500` | ✅ **基本完成** | `spec.Default()` 已改为 `1500`（仅 [compile.go](file:///d:/do/singbox-gui/internal/core/compile/compile.go#L85-L87) `mtu == 0` 兜底值仍残留 `9000`）。 |
| **`PERF-9`** | 四大列表虚拟滚动 + 排序防抖 | ⚠️ **存在越界与断连 Bug** | 350ms 排序防抖已生效；但网格列数计算偏差、>80 行拖拽卸载中断、多行日志固定 22px 高度存在明显渲染缺陷（见 `[NEW-P1-10]`）。 |
| **`1.5` 兼容包** | SS2022/Hy2 跳端口/WS `?ed`/Mux/WG/10MiB/热重载 | ⚠️ **核心完成但有 4 处硬伤** | SS2022、Hy2 端口跳跃、WS `?ed` 已打通；但 **(1)** Clash/JSON 数组型 HTTP `headers` 100% 被拒；**(2)** Clash WireGuard `peers` 被丢弃；**(3)** 订阅 URL 含 `#名称` 片段被拒；**(4)** 远程域名 DoH 引导写死明文 `udp://223.5.5.5` 被污染；**(5)** `spec.MaxBytes` 与 `ipc.MaxBodySize` 仍卡在 `1 MiB`。 |
| **`1.6` 文档** | 清理过时文档说明 | ⚠️ **部分完成** | `README.md`、`PLAN.md`、`.keys/README-KEYS.md` 已修；[api.md](file:///d:/do/singbox-gui/docs/plan/api.md#L141-L145) 仍残留多处过时限制描述。 |

### 1.2 原第二、三、四部分（UI 重构、动效打磨与六大自定义玩法工坊）核验

| 模块 / 工坊特性 | 真实状态 | 一手源码核验结论 |
| :--- | :---: | :--- |
| **`2.1` 前端交互修复（7 项）** | ⚠️ **5 完 / 2 未闭环** | 语言即时保存、首导带自定义 UA、运行态解锁订阅页、危险操作二次确认均已完成。**但设置页未改为自动应用（[SettingsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SettingsPage.svelte#L244-L255) 仍保留 `SaveBar`，子弹窗点 `[完成]` 切页直接静默丢数据）**；连接页漏做「总流量」排序列。 |
| **`2.2` 视觉重构（6 页面 + 对比度 + 壳层）** | ❌ **概览 Top 5 卡片 100% 死 UI** | WCAG AA 对比度、Win11 40px 壳层、贝塞尔 `Sparkline`、节点多列网格/地区码均已落地；**唯独概览页新增的 [TopAppsCard.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/TopAppsCard.svelte#L16-L18) 读取在非连接页恒为空数组的 `conns.list`，实机永远显示“暂无活跃应用连接”**（见 `[NEW-P0-5]`）。 |
| **`2.3` 动效与微交互（9 项）** | ✅ **7 完 / 2 微瑕** | `prefers-reduced-motion` 防频闪、按钮/开关微弹性、`Ctrl+1..7` 免位移动画、`Segmented` 滑块、弹窗不对称退场、Toast 悬停暂停均已落地（仅 `ImportTiles` 缺 `:active` 缩放）。 |
| **工坊 1：订阅正则清洗 + 动态正则组** | ❌ **存在永久删节点缺陷** | [subs_filter.go](file:///d:/do/singbox-gui/internal/app/subs_filter.go#L135-L146) 直接在 `Config.Nodes` 原地覆写删除节点、叠加改名前缀；[GroupDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/nodes/GroupDialog.svelte#L179-L188) 漏做 `sourceSubIds` 界面且编辑保存会静默清空该字段（见 `[NEW-P0-4]`）。 |
| **工坊 2：粘性故障转移组 (`fallback`)** | ❌ **内核语义失真** | [outbound.go](file:///d:/do/singbox-gui/internal/core/compile/outbound.go#L118-L135) 编译为 `sing-box` `urltest (tolerance: 5000)`：主节点闪断切走后即使恢复健康也**永不回切主节点**，且多节点同时故障时按最低延迟乱序挑节点而非按用户排定顺序（见 `[NEW-P1-1]`）。 |
| **工坊 3：单节点工坊 / 克隆 / 别名** | ⚠️ **存在丢配置与漏重载** | 表单 + 安全 JSON 双视图可用；但 [NodeEditorDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/nodes/NodeEditorDialog.svelte#L46-L50) 编辑节点会静默抹除指向策略组的 `detour`，`Nodes.SetAlias` 未触发运行态 `reconfigure`。 |
| **工坊 4：直连 `TLS Fragment` + `Hosts`** | ❌ **实网因 QUIC 与 DNS 污染失效** | [build.go](file:///d:/do/singbox-gui/internal/routing/build.go#L31-L33) 仅设 `tls_fragment: true`（未设性能更好的 `tls_record_fragment`），未拦截 UDP 443（浏览器走 QUIC 明文 SNI 直撞墙），且走 `__dns_direct` (`223.5.5.5`) 拿到 GFW 污染假 IP（见 `[NEW-P1-2]`）。 |
| **工坊 5：`.ferry-pack.json` 配置包** | ✅ **基本完成（含边缘瑕疵）** | 导入导出与预览闭环可用；需补齐 `wails.ts` 运行时类型校验与同 ID 自定义 DNS 服务器合并提示。 |
| **工坊 6：TCP/HTTP 测速 + 清理超时 + 出口体检** | ❌ **触发误删全部 QUIC/WG 节点** | TCP 测速对纯 UDP 协议（`Hysteria2`/`TUIC`/`WireGuard`）、端口跳跃及链式落地节点全部判 `-1 (timeout)`，点「清理超时」直接永久删光主力节点（见 `[NEW-P0-3]`）。 |

---

## 第二部分：版本更新过程中新出现的重大问题清单（Urgent Regressions）

### 2.1 P0 级阻断、安全绕过与数据丢失问题（必须最优先止血）

#### `[NEW-P0-1]` 本地代理拉取通道绕过 `Dialer.Control`，引发 `LocalSystem` 服务与订阅内网 SSRF
- **位置**：[download.go](file:///d:/do/singbox-gui/internal/core/rulesets/download.go#L82-L126)、[subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L61-L92)
- **具体示例**：
  ```go
  // internal/core/rulesets/download.go:83-85 & 121-125
  if port := m.proxyPortForFetch(); port > 0 {
      data, err := m.fetchViaClient(proxyCtx, address, custom, proxyDownloadClient(port, custom)) // 无 safeDialControl!
  }
  // internal/app/subs_fetch.go:67
  if !publicOrigin || !redirected.Load() || usedProxy.Load() { return nil }
  ```
- **根因分析**：
  1. `v0.5.0` 为解决“挂代理拉取订阅/规则集”新增了 `127.0.0.1:MixedPort` 优先通道。当 `FerryCore`（`NT AUTHORITY\SYSTEM`）运行时，恶意 `.ferry-pack.json` 或自定义规则集传入绑定了 `127.0.0.1` / `169.254.169.254` / `192.168.1.1` 的公网域名（如 `rebind.evil.com`），请求进入 `sing-box` `MixedPort` 后命中内置局域网直连规则（`ip_is_private -> __direct`）或全局 `direct` 模式，由 `SYSTEM` 进程直接向本机管理口/内网发起请求，完全绕过了 `SEC-2` 的 `safeDialControl`！
  2. 在直连路径下，[subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L67) 写了 `!redirected.Load()` 直接放行——意味着首跳无 302 重定向的恶意域名（如 `ferry://` 深链传入 `http://127.0.0.1.nip.io:8080/sub`）同样直通本机环回口！
- **修复建议**：
  1. 删除 [subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L67) 中的 `!redirected.Load()` 豁免：只要 `publicOrigin == true && !usedProxy.Load()`，首跳与重定向均强制拦截非公网 IP；
  2. 走本地 `MixedPort` 前：当 `s.Mode == "direct"` 时跳过本地代理通道；对自定义 `.srs` 与公网订阅每跳 URL 主机预先经安全解析器核验无非公网 A/AAAA 记录（或在内核为内部拉取入站配置禁止路由至 `__direct` 私网/环回的保护规则）。

#### `[NEW-P0-2]` 生产环境自动更新签名明文私钥仍留存在开发目录 `.keys/`
- **位置**：[release-ed25519.key](file:///d:/do/singbox-gui/.keys/release-ed25519.key) 与 [update.go](file:///d:/do/singbox-gui/internal/release/update.go#L13-L18)
- **根因分析**：`v0.4.0` 虽编写了 `keybox.go` 加密工具，但并未加密或移除工作区内的 89 字节原始明文私钥文件，且该私钥对应的公钥仍硬编码在客户端 `updatePublicKey` 中用于校验提权安装包（`RequestExecutionLevel admin`）。
- **修复建议**：立即轮换生成新 Ed25519 密钥对（直接使用 `sign-release.go -encrypt-out` 保存加密格式并更新 GitHub Secret `FERRY_RELEASE_ED25519_KEY`），同步替换 [update.go](file:///d:/do/singbox-gui/internal/release/update.go#L17) 公钥，彻底删除工作区内的明文 `.key` 文件。

#### `[NEW-P0-3]` TCP 测速模式将全部 `Hysteria2` / `TUIC` / `WireGuard` 与链式节点判为超时，「清理超时」一键永久误删主力节点
- **位置**：[inspection_modes.go](file:///d:/do/singbox-gui/internal/app/inspection_modes.go#L47-L149)
- **具体示例**：
  ```go
  // internal/app/inspection_modes.go:63-69
  var ep struct { Server string `json:"server"`; Port uint16 `json:"server_port"` }
  if json.Unmarshal(node.Outbound, &ep) == nil && ep.Server != "" && ep.Port > 0 {
      targets[id] = net.JoinHostPort(ep.Server, strconv.Itoa(int(ep.Port)))
  } // Hysteria2/TUIC/WireGuard 服务端不开 TCP 端口，且 server_ports 跳跃节点 Port==0 -> 100% 返回 -1 ("timeout")！
  ```
- **根因分析**：`Hysteria2`、`TUIC`、`WireGuard` 均为纯 UDP 协议（端口跳跃节点甚至没有 `server_port` 字段），且挂载了 `Detour` 前置代理的住宅落地节点本机根本无法直连 TCP。用户在节点页切到 `TCP` 测速后，所有高速 QUIC/WG/链式节点全部变红标为 `"timeout"`，紧接着点击工具栏新高亮的 **`[清理超时 (N)]`**，这些主力节点会被从 `state.dat` 中**永久物理删除**！
- **修复建议**：在 `resolveTCPTargets` 中识别纯 UDP 协议（`hysteria2`、`tuic`、`wireguard`）及 `Detour != ""` 的节点，不纳入裸 TCP 拨号且保持原状态（返回明确提示“纯 UDP/链式节点请启动内核使用 HTTP 真连接测速”）；同时在 `latencyEntry` 记录测速来源，限制 `PruneTimedOut` 仅允许清理 `HTTP` 真连接测速确认超时的节点。

#### `[NEW-P0-4]` `Subs.SetFilter` 原地物理删除订阅节点并破坏原始 `Tag`，造成不可逆节点丢失与前缀无限叠加
- **位置**：[subs_filter.go](file:///d:/do/singbox-gui/internal/app/subs_filter.go#L108-L179)
- **根因分析**：
  1. `SetFilter` 未保存订阅原始节点快照，直接对当前剩余的 `Config.Nodes` 执行过滤并覆写 `sub.NodeIDs = nodeIDs(kept)`。用户先填 `IncludeRegex: "HK"` 保存后再清空过滤条件，此前被滤掉的美/日/新节点已彻底消失（对粘贴/扫码/本地文件订阅**永久不可恢复**）！
  2. 修改 `RenamePrefix` 直接原地篡改 `node.Tag`，改两次前缀就变成 `[新前缀] [旧前缀] 香港 01`，且下次 `Subs.Update` 时因 `Tag` 已变导致 [subs_migrate.go](file:///d:/do/singbox-gui/internal/app/subs_migrate.go#L17-L51) 按 `(subID, Tag)` 匹配全部失效，清空用户收藏与前置代理。
  3. `pruneRemovedNodeRefs` 漏清理 `Detour`、`Rules.TargetID` 与 `ExtraInbounds.Target`，一旦被过滤节点曾被规则引用即报错卡死保存。
- **修复建议**：在 `subscription` 持久化记录中保存原始 `RawNodes`（或在 `spec.Node` 保留不可变的 `OriginTag`），每次修改 `SubFilter` 均基于原始节点无损重算派生列表，并使用统一的引用解绑/保护逻辑。

#### `[NEW-P0-5]` 概览页新增核心卖点「活跃应用 Top 5」卡片（`TopAppsCard.svelte`）实机 100% 死 UI
- **位置**：[TopAppsCard.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/TopAppsCard.svelte#L16-L18)、[conns.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/conns.svelte.ts#L74-L84)
- **根因分析**：`TopAppsCard` 直接从 `conns.list` 聚合进程流量，但 `ConnsStore` 仅在 `ConnsView.svelte` 挂载时 `activate()`，一旦离开「连接页」执行 `deactivate()` 就立即清空 `this.list = []`（第 228 行）。由于 `App.svelte` 中「概览页」与「连接页」互斥渲染，用户在概览页时 `conns.list` **永远是空数组**，永远只显示“当前暂无活跃应用连接”！
- **修复建议**：在 Go 侧 1Hz `Traffic` 快照（`internal/core/host/traffic.go`，已持有 450ms 缓存的 `/connections` 数据，零额外请求开销！）直接计算好 `TopApps []AppUsage` 推给前端概览页，既彻底救活卡片，又避免在概览页向前端序列化数百条完整连接明细。

#### `[NEW-P0-6]` Clash `http-opts.headers` 数组头 100% 被拒 + Clash 多 Peer WireGuard 静默丢配置 + 订阅 `#名称` URL 被拒
- **位置**：[transport.go](file:///d:/do/singbox-gui/internal/spec/policy/transport.go#L171-L185)、[wireguard.go](file:///d:/do/singbox-gui/internal/convert/wireguard.go#L146-L185)、[subs_fetch.go](file:///d:/do/singbox-gui/internal/app/subs_fetch.go#L94-L100)、[outbound.go](file:///d:/do/singbox-gui/internal/spec/policy/outbound.go#L114-L116)
- **根因分析**：
  1. Clash 标准写法 `http-opts: { headers: { Host: ["a.com"] } }` 解析为 `[]any`，而 `validHeaders` 只收 `string`，导致所有带自定义 Header 的 HTTP 传输节点 100% 校验失败；
  2. `clashWireGuard` 完全未读取 `raw["peers"]`，导入多 Peer WireGuard 配置时直接丢弃 `peers`；
  3. `subscriptionURL` 拒绝 `u.Fragment != ""`（第 96 行），而主流机场面板（V2Board / Xboard / SSPanel）与 **Sub-Store** 生成的订阅链接普遍形如 `https://.../subscribe?token=xxx#机场名称`，导致用户粘贴即报错；
  4. `anytls` 白名单仅允许 `"password tls"`，100% 拒收带 `idle-session-*` 会话池参数的真实 Mihomo / `sing-box` AnyTLS 节点！
- **修复建议**：`validHeaders` 兼容 `string` 与 `[]string`/`[]any`；`clashWireGuard` 与导出器补齐 `peers` 读写；`subscriptionURL` 提取 URL 解码后的 `#fragment` 作为默认订阅名并在发 HTTP 请求前剥离；补齐 `anytls` 会话池字段与 `hysteria2` `1.14` 新增字段（`disable_chrome_parrot`、`hop_interval_max`、`bbr_profile`）。

---

### 2.2 P1 级内核语义失真、安装升级损坏与前端状态断层

1. **`[NEW-P1-1]` 粘性故障转移组（`fallback`）编译为 `urltest (tolerance: 5000)` 违背主备优先级语义**（[outbound.go](file:///d:/do/singbox-gui/internal/core/compile/outbound.go#L118-L135)）：
   - **根因**：`sing-box` 的 `urltest` 没有主备顺序概念。当 1 号静态住宅节点（220ms）偶发抖动切到备份节点后，恢复正常时因不满足 `minDelay > history.Delay + 5000` **永远不会切回 1 号主节点**；若用户把 `tolerance` 调小（如 `100ms`），冷启动直接切到延迟最低的香港节点，引发 ChatGPT / Claude 跨区封号。
   - **修复**：将 `fallback` 编译为 `sing-box` 的 `"type": "selector"`，由 `ferry-core` 的 `Host` 层运行轻量有序健康探针，严格按 `Members[0] -> Members[1] -> ...` 顺序故障转移并在主节点连续健康达标后平滑回切（或可选“粘性不回切但严格按序递补”）。
2. **`[NEW-P1-2]` `direct_fragment` 规则漏拦 QUIC (`UDP 443`)、漏配 `tls_record_fragment` 且直连拨号命中污染 DNS**（[build.go](file:///d:/do/singbox-gui/internal/routing/build.go#L31-L33)、[routing.go](file:///d:/do/singbox-gui/internal/core/compile/routing.go#L42)）：
   - **根因**：(1) 未阻断同域名的 `UDP 443`，Chrome 默认发 HTTP/3 QUIC 包暴露明文 SNI 直接被阻断；(2) 上游文档明确指出 Windows 非提权下 `tls_fragment` 有 500ms 回退延迟，应优先同时启用 `tls_record_fragment: true`；(3) `__direct` 使用 `default_domain_resolver: "__dns_direct"` (`223.5.5.5`) 解析 `steamcommunity.com` / `discord.com` 会拿到 GFW 投毒的假 IP！
   - **修复**：编译 `direct_fragment` 规则时自动前置生成同匹配条件的 `UDP 443 -> reject` 规则迫使浏览器毫秒级回退 TCP；同时开启 `tls_record_fragment: true`，并为 `direct_fragment` 域名生成前置 `action: "resolve", server: "__dns_remote"` 规则获取纯净真实 IP 后直连分片发出。
3. **`[NEW-P1-3]` NSIS 安装脚本 `IfFileExists ... +2` 跨插件宏跳错指令栈 + `--quit` 竞态强杀 + 残留 `cache.db`**（[installer.nsi](file:///d:/do/singbox-gui/build/installer.nsi#L46-L48)）：
   - **根因**：`nsExec::ExecToLog` 编译后展开为多条 NSIS 指令，全新安装时 `$INSTDIR\Ferry.exe` 不存在，`+2` 会跳进插件宏半截导致栈错乱；且发送 `--quit` 后未等进程退出即立即执行 `taskkill`；卸载时漏删 `$APPDATA\Ferry\cache.db` 导致 `C:\ProgramData\Ferry` 无法删空。
   - **修复**：全部改用具名标签跳转（`IfFileExists ... 0 ${PREFIX}_skip_quit`）；发出 `--quit` 后先轮询等待 2–3 秒再调 `taskkill`；卸载补齐删除 `$APPDATA\Ferry\cache.db`。
4. **`[NEW-P1-4]` `bbolt` `cache.db` 的 `LoadSelected` 覆盖 Ferry 默认分组首节点，引发 UI 与内核实际节点脱节**（[instance.go](file:///d:/do/singbox-gui/internal/core/host/instance.go#L123-L127)）：
   - **根因**：`sing-box` 的 `Selector.Start()` 优先从 `cache.db` 恢复上次选中的节点。当用户未手动点选过某分组（`s.selected[groupID]` 为空，如刚恢复备份、重排分组或开发者导入配置）时，Ferry UI 高亮显示 `Members[0]`，内核实际却跑在 `cache.db` 残留的旧节点上！
   - **修复**：启动或热重载恢复选择时，对所有 `select` 分组显式同步 `s.selected[id]`（为空则同步 `Members[0]`）至 Clash API。
5. **`[NEW-P1-5]` Beta 更新通道“死胡同”（收不到正式版）与滚动资产非原子替换**（[release.yml](file:///d:/do/singbox-gui/.github/workflows/release.yml#L112-L122)、[updater.go](file:///d:/do/singbox-gui/internal/app/updater.go#L289-L292)）：
   - **根因**：选了 Beta 通道的用户只查 `manifest-beta.json`，而发布 `v0.5.0` 正式版时不更新 `manifest-beta`，导致 Beta 用户永远停留在 `v0.5.0-beta.x`。
   - **修复**：`CheckUpdate(ctx, "beta")` 同时并发检查 `ManifestURL` 与 `BetaManifestURL`，经签名校验后取 SemVer 更高者提示更新。
6. **`[NEW-P1-6]` 设置页“弹窗 `[完成]` + 底部 `SaveBar`”双重草稿陷阱 & 缺失 `isIntranet` 开关**（[SettingsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SettingsPage.svelte#L244-L255)、[DnsRows.svelte](file:///d:/do/singbox-gui/frontend/src/pages/settings/DnsRows.svelte#L62-L89)）：
   - **修复**：子管理弹窗点击确认时直接调用 `settings.save(...)` 落盘热重载，将页面级 `SaveBar` 仅缩减服务于基础行内数值框（或失焦/防抖自动保存）；在 `DnsRows.svelte` 补上「标记为内网 DNS（随网络场景自动启停）」复选框。
7. **`[NEW-P1-7]` 机场下线旧节点阻塞后续 `Subs.Update` + `GroupDialog` / `NodeEditorDialog` 静默抹除字段**（[subs_migrate.go](file:///d:/do/singbox-gui/internal/app/subs_migrate.go#L101-L112)、[GroupDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/nodes/GroupDialog.svelte#L179-L188)、[NodeEditorDialog.svelte](file:///d:/do/singbox-gui/frontend/src/pages/nodes/NodeEditorDialog.svelte#L46-L50)）：
   - **修复**：`subs_migrate.go` 发现被规则/前置引用的订阅节点已下线时自动回退为 `"proxy"` / 清空失效 `Detour` 并写入订阅 `Warnings`；`GroupDialog` 补齐「限定来源订阅（`sourceSubIds`）」多选器；`NodeEditorDialog` 的前置代理下拉框纳入自定义策略组；`Nodes.SetAlias` 在动态组成员变动时调用 `reconfigure`。
8. **`[NEW-P1-8]` 编译产物含多项 `sing-box 1.14.0` 已废弃字段 + 自定义 IP 规则集触发 FakeIP 启动崩溃隐患**：
   - **一手核验**：经 `go doc github.com/sagernet/sing-box/experimental/deprecated` 实测确认，Ferry 刚加上的 `"independent_cache": true`（`OptionIndependentDNSCache`）、`StoreRDRC: true`（`OptionStoreRDRC`）以及出站 `"domain_strategy"`（`OptionLegacyDomainStrategyOptions`）均已被 `sing-box 1.14` 列为废弃（计划 `1.16` 移除）；且在 FakeIP 模式下若用户在 `DNS.Rules` 引用了纯 `ip_cidr` 的自定义 `.srs` 规则集，`sing-box 1.14.4` 会因 `query_type` 规则混入无 `match_response` 的 IP 项直接拒绝启动！
   - **修复**：移除 `"independent_cache": true`，将 `StoreRDRC: true` 升级为 `StoreDNS: true`，将出站 `domain_strategy` 迁移为 `domain_resolver`；在 `dns_validate.go` / `host/rulesets.go` 拦截将纯 IP 规则集用于域名侧 DNS 规则。
9. **`[NEW-P1-9]` 远程加密 DNS 引导固定使用明文 `udp://223.5.5.5` 遭污染 + `ipv4_only` 双栈宿主 IPv6 旁路泄漏**（[dns.go](file:///d:/do/singbox-gui/internal/core/compile/dns.go#L66-L68)、[compile.go](file:///d:/do/singbox-gui/internal/core/compile/compile.go#L88-L91)）：
   - **修复**：当 `s.DNS.Direct` 本身为 IP 型加密 DoH（如默认 `https://223.5.5.5/dns-query`）时，直接复用 `__dns_direct` 作为 `domain_resolver` 而非退化到明文 UDP 53；`ipv4_only` 模式下保留 TUN `fdfe:dcba:9876::1/126` 接管路由并在路由规则首部 `reject` IPv6 流量，防止双栈宽带下 WebRTC/BT 直连漏出真实 IPv6。
10. **`[NEW-P1-10]` 虚拟列表三处交互缺陷 + 关机 `RestoreSystemProxy` 锁竞争 + `FerryTun` 销毁事件误判**：
    - **修复**：`GroupSection` 用 CSS 变量 `--grid-cols: {cols}` 强制统一 JS 与 CSS 列数；`RulesPage.jumpToRule` 先按行索引滚动容器再高亮；`RestoreSystemProxy` 免锁优先执行；缓存已知 `FerryTun` 的 `NET_LUID` 过滤网卡删除事件，`isCoreResponsive` 改调轻量 `Status()`。
11. **`[NEW-P1-11]` 多订阅容量墙：`spec.MaxBytes` 与 `ipc.MaxBodySize` 仍锁死 `1 MiB`**（[spec/types.go](file:///d:/do/singbox-gui/internal/spec/types.go#L8)、[ipc/types.go](file:///d:/do/singbox-gui/internal/ipc/types.go#L12)）：
    - **修复**：同步上调至 `4 MiB`，避免导入 600+ 现代 Reality/WG 节点时在序列化/IPC 阶段撞墙报错。

---

## 第三部分：2025–2026 科学上网前沿动态调研与版本演进路线图

### 3.1 2025–2026 科学上网与 `sing-box` 生态关键情报汇总（支撑产品决策）

1. **TLS-in-TLS 识别常态化与 `AnyTLS` / `NaiveProxy` 崛起**：
   - GFW 对传统 TLS 隧道（Trojan、VMess-TLS）内嵌握手的包长时序特征识别日趋成熟。**AnyTLS**（通过可变分阶段填充消除握手包长指纹并复用长连接池）已成为 2025–2026 主流机场与自建面板标配（[sing-box AnyTLS 文档](https://sing-box.sagernet.org/configuration/outbound/anytls/)、[Mihomo AnyTLS 文档](https://wiki.metacubex.one/config/proxies/anytls/)）。注意 2026 年 8 月 `sing-box 1.13.16+` 因部分机场恶意识别阻断客户端版本帧，已默认清空 `client_metadata`（[AnyTLS Client Metadata 说明](https://sing-box.sagernet.org/manual/misc/anytls-client-metadata/)）。
   - 同时，`sing-box` 官方文档已将 `uTLS` 标记为不推荐，主推调用真实 Chromium 网络栈的 **`naive` 出站**（[Naive Outbound](https://sing-box.sagernet.org/configuration/outbound/naive/)）以及 `1.14.0` 新增的 **Windows 原生系统 TLS 引擎（`tls.engine: "windows"`）**（[TLS Engine](https://sing-box.sagernet.org/configuration/shared/tls/#engine)）。
2. **Xray `XHTTP (SplitHTTP)` 席卷 CDN 节点 vs `sing-box` 官方拒收策略**：
   - Xray 推出的 **XHTTP / SplitHTTP + XMUX**（上下行流量分离、支持 CDN QUIC 上行 + Reality TCP 下行非对称组合、穿透禁 WebSocket 的免费 CDN/WAF）在机场与自建圈普及极快（[Xray SplitHTTP 文档](https://xtls.github.io/config/transports/splithttp.html)）。
   - 上游 `SagerNet/sing-box` 明确拒绝合入 Xray 私有 `xhttp` 协议。主流客户端分化为三条路线：Mihomo 原生实现、Hiddify 硬分叉内核（升级滞后严重）、v2rayN 采用 `sing-box` TUN + 本地 `xray-core` 辅核桥接（[v2rayN 仓库](https://github.com/2dust/v2rayN)）。**Ferry 切忌硬分叉 `sing-box`**，短期应在 Clash YAML 导入器中精准识别 `network: xhttp` 优雅跳过并提示，中远期可支持可选外部 `xray.exe` 本地端口桥接。
3. **运营商 UDP QoS 限速与 `Hysteria2` / `MASQUE` 演进**：
   - 国内三大运营商对固定五元组大流量 UDP 普遍实施数分钟后降速/丢包。`Hysteria2` 依靠 `salamander` 混淆 + 动态端口跳跃（`1.14.0` 新增 `hop_interval_max` 随机抖动与默认 Chrome QUIC 握手模仿，[Hysteria2 文档](https://sing-box.sagernet.org/configuration/outbound/hysteria2/)）稳居高速主力；而 **Cloudflare WARP 已由 WireGuard 全面转向基于 HTTP/3 的 `MASQUE` 协议**以规避 WireGuard 特征封锁（`sing-box` 已内置 `type: "masque"`，[MASQUE 文档](https://sing-box.sagernet.org/configuration/outbound/masque/)）。
4. **AI 服务强风控、AI IDE（Cursor / Antigravity / Claude Code）断流与政企办公 VPN 冲突**：
   - **AI 锁区与链式住宅代理**：Claude 与 ChatGPT 对机房 IP 跳变极度敏感，Google Gemini / AI Studio 封锁香港出口；「机场低延迟中转 -> `detour` -> 静态美/新住宅原生 IP + 粘性固定出口组」是当前硬刚需。同时 AI IDE 的子进程在丢包 UDP 节点上常因 HTTP/3 QUIC 卡死，**“一键屏蔽代理/AI 流量的 UDP 443（强制秒回退 TCP H2）”** 是立竿见影的提速开关。
   - **政企办公共存痛点**：国内开发者高频同时运行深信服 `EasyConnect`/`aTrust`、思科 `AnyConnect`、`Tailscale` 与 `WSL2`。`sing-box 1.14` 默认 `tun.dns_mode: "hijack"` 配合 WFP 防泄漏（[TUN `dns_mode`](https://sing-box.sagernet.org/configuration/inbound/tun/#dns_mode)），以及 `1.15.0` 正式移除 `with_gvisor` / `tun.stack` 切换至自研低内存原生 `sing-tun` 栈并新增 `dns_server_address` / `dns_search_domain` 路由规则（[sing-box 1.15 Changelog](https://sing-box.sagernet.org/changelog/)），为彻底解决企业内网 VPN 共存提供了官方利器。

---

### 3.2 Ferry 后续四阶段版本迭代路线图（`v0.5.1` → `v0.9.0`）

```mermaid
flowchart LR
    V051["v0.5.1 紧急止血补丁<br/>修复 6 项 P0 + NSIS + Top5 卡片"] --> V060["v0.6.0 内核纯净化与全兼容<br/>清理 1.14 废弃项 + AnyTLS/MASQUE + 真 Fallback"]
    V060 --> V070["v0.7.0 AI 生产力与政企共存<br/>Gemini/IDE 专属增强 + VPN 共存 + 隐私防漏盾"]
    V070 --> V080["v0.8.0–v0.9.0 次世代架构<br/>升级 sing-box 1.15 去 gVisor + 可选多核工坊"]
```

#### 阶段一：`v0.5.1` — 紧急安全与数据无损止血版（建议立即执行）
1. **安全封堵**：修复 `proxyDownloadClient` 与 `subs_fetch.go` 首跳/代理通道 SSRF 绕过（`[NEW-P0-1]`）；轮换发布签名密钥对并彻底移除工作区明文 `.keys/release-ed25519.key`（`[NEW-P0-2]`）；锁定 `ci.yml` Action 40 位 SHA。
2. **消灭两处删节点/丢配置隐患**：
   - 修复 TCP 测速误标 `Hysteria2`/`TUIC`/`WireGuard`/链式节点超时及 `PruneTimedOut` 误删问题（`[NEW-P0-3]`）；
   - 将 `Subs.SetFilter` 改造为基于原始节点快照的无损可逆过滤与原始 `Tag` 映射（`[NEW-P0-4]`）；
   - 修复 `subs_migrate.go` 下线节点悬空引用拒更、`GroupDialog` 丢失 `sourceSubIds`、`NodeEditorDialog` 抹除策略组 `detour`、`Nodes.SetAlias` 漏调 `reconfigure`。
3. **救活死 UI 与安装器**：
   - 由后端 `Traffic` 快照直接供给 Top 5 活跃应用统计，救活概览页 `TopAppsCard.svelte`（`[NEW-P0-5]`）；
   - 修复设置页子弹窗点 `[完成]` 不自动保存的心智陷阱，补齐 `DnsRows.svelte` 的 `isIntranet` 开关与连接页「总流量」排序列；
   - 修复 `build/installer.nsi` 的 `+2` 跳转损坏、`--quit` 竞态与卸载残留 `cache.db`；修复 `cache.db` `LoadSelected` 节点错位与 Beta 更新通道同时比对正式版清单。

#### 阶段二：`v0.6.0` — `sing-box 1.14` 纯净化、真粘性故障转移与协议深水区兼容
1. **`sing-box 1.14.4` 零废弃字段对齐**：
   - 移除 `compile/dns.go` 中已废弃的 `"independent_cache": true`（可选支持 `1.14` `"optimistic": true` 乐观缓存）；
   - 将 `instance.go` 中的 `StoreRDRC: true` 升级为 `StoreDNS: true`；
   - 将出站 `domain_strategy` 升级为 `domain_resolver` 结构，拦截纯 IP `.srs` 用于域名 DNS 规则，并将 `spec.MaxBytes` / `ipc.MaxBodySize` 扩容至 `4 MiB`。
2. **打通真实机场最后 5% 协议与订阅盲区**：
   - 支持带 `#订阅名` 片段的 URL 导入，补齐 `profile-web-page-url`（机场官网/续费快捷入口）、`support-url`、`announce`（机场公告提示）与 `Content-Disposition` 文件名解析；
   - 修复 Clash/JSON 数组型 HTTP `headers` 与多 Peer WireGuard 导入导出；允许同订阅重名节点自动加序号去重而非整包拒收；
   - 完整开放 **`AnyTLS`** 全参数（`idle_session_*`、`udp_over_tcp`、`client_metadata`）、`Hysteria2` `1.14` 新参数（`disable_chrome_parrot` 救活 Ed25519 自建服务端、`hop_interval_max` 抗运营商固定周期 QoS）、注册 `go.mod` 已内置的 **`ShadowTLS v3`**、**`Snell`** 与 Cloudflare WARP 新一代 **`MASQUE`** 出站；在 `clash.go` 对 `network: xhttp` 给出精准中文跳过提示。
3. **重做“真·有序粘性故障转移组（True Sticky Fallback）”与实网可用 `direct_fragment`**：
   - 将 `fallback` 组底层改为 `selector` + `ferry-core` 有序健康探针控制器（严格按用户排定顺序故障递补，支持切换“主节点恢复自动回切”与“粘性保持直至当前节点断连”两种策略）；
   - 为 `direct_fragment` 自动前置生成 `UDP 443 -> reject` + `__dns_remote` 干净解析 + `tls_record_fragment: true`（在 `FerryCore` 服务态下可选开启 `1.14` 原生 `tls_spoof` 伪造白名单包抗深度 SNI 阻断）。

#### 阶段三：`v0.7.0` — AI 生产力护航、Windows 隐私防漏盾与政企办公零冲突
1. **AI 工作流专属增强包（AI & Developer Pack）**：
   - 分流预设扩充 **Google Gemini / AI Studio (`gemini.srs`)**、**Cursor / Windsurf / Claude Code**、**Perplexity** 与 **xAI** 规则集，支持一键创建「AI 专属固定地区策略组（自动排除香港/大陆出口）」；
   - 新增 **「代理流量屏蔽 QUIC (`UDP 443`)」** 快捷开关，彻底根治 Electron 系 AI IDE 与浏览器流式响应卡顿。
2. **Windows 系统级防漏盾与实用工具箱**：
   - **一键隐私泄漏自检（Leak Inspector）**：在客户端内并发检测直连与代理通道的 IPv4、IPv6、DNS 出口 ISP 与 WebRTC STUN 暴露情况（可视化绿灯/告警报告）；
   - 修复 `ipv4_only` 模式下双栈网络 IPv6 旁路漏出问题，新增可选「屏蔽 WebRTC STUN 泄漏」开关；
   - **纯 Go 原生 UWP 回环豁免工具**：调用 Win32 `NetworkIsolationSetAppContainerConfig`，让不开 TUN 的系统代理用户也能正常使用 Microsoft Store、Windows Copilot 与 Xbox；
   - **按安装目录（Folder Glob）分流**：在规则与应用组支持直接选择游戏/软件文件夹（如 `D:\SteamLibrary\*`），彻底免除软件自动升级改版本号路径后规则失效的烦恼；同时解决 Windows `svchost.exe` (`Dnscache`) 导致直连应用拿 FakeIP 的痛点（提供常见即时通讯/国服游戏域名免 FakeIP 排除列表 `fakeip-filter`）。
3. **政企办公 VPN 与多虚拟网卡无感共存**：
   - 在 `netmon.ClassifyVirtualAdapter` 补齐 `Cisco AnyConnect`、深信服 `EasyConnect`/`aTrust`、`GlobalProtect`、`FortiClient` 识别；
   - 开放「物理出口网卡显式绑定（`auto` / 指定物理网卡）」与 TUN `dns_mode`（`hijack` / `native`）切换，彻底消除企业 VPN 开启时的路由死循环与内网域名解析冲突。

#### 阶段四：`v0.8.0–v0.9.0` — 拥抱 `sing-box 1.15+` 原生轻量化与高阶生态扩展
1. **升级 `sing-box 1.15.x` 移除 `gVisor` 重包袱**：
   - 跟进上游 `1.15.0` 正式移除 `with_gvisor` 构建标签与 `tun.stack` 历史包袱，全面切换至 `sing-tun` 新一代原生用户态/系统栈，预计可显著缩减 `ferry-core.exe` 体积并降低高速下载时的内存与 CPU 占用；
   - 接入 `1.15.0` 新增的 `dns_server_address` 与 `dns_search_domain` 路由匹配器，实现连入公司 Wi-Fi/VPN 后**零手动配置自动按 DHCP 下发后缀分流内网 DNS**。
2. **可选外置插件仓（保持主包纯粹与安全边界）**：
   - 支持按需下载独立签名的 `libcronet.dll` 扩展启用 **`NaiveProxy`** 真实浏览器指纹出站；
   - 若社区对 Xray 专属 `XHTTP` / `VLESS-encryption` 节点需求强烈，提供受沙箱与 SHA-256 锁定保护的「可选本地 `xray-core` 桥接辅核」模式（仅作为本地 SOCKS5 前置由 `sing-box` 统一接管分流与 TUN，绝不污染主内核代码树）。

---

## 第四部分：教训总结（Lessons Learned）与待你确认的决策事项

### 4.1 为什么 `v0.5.0` 215 项测试全绿仍漏掉上述问题？（工程防线升级）

1. **教训一：纯函数单测无法替代“跨页面 Store 挂载契约测试”**（如 `TopAppsCard` 依赖只在 `ConnsPage` 激活的 `conns.list`）。
   - **新增防线**：在无头 Chromium 冒烟测试（`frontend/tests/smoke/`）中，增加“启动模拟流量 -> 停留在概览页不进连接页 -> 断言 `TopAppsCard` 渲染出非空进程条目”与“设置页弹窗点完成后直接切侧栏是否有未保存拦截或已自动落盘”的真实用户路径断言。
2. **教训二：引入“经由本地代理转发”或“原地数组裁剪”时，极易击穿原有的直连安全边界与数据可逆性**（如 `proxyDownloadClient` 绕过 `safeDialControl`、`Subs.SetFilter` 物理删节点）。
   - **新增防线**：凡内部组件自调用本地代理端口，必须验证目标域名解析不含私网/环回地址；凡用户可随时开关/修改的过滤与重命名视图，底层存储必须保留不可变的原始输入（Immutable Source + Derived View）。
3. **教训三：切勿盲信旧经验参数，每次调整内核配置生成逻辑必须对照当前锁定版本的 `experimental/deprecated` 清单**。
   - **新增防线**：在 `internal/core/compile` 单测中挂载自定义的 `deprecated.Manager` 收集器——只要 `box.New` 触发任何 `sing-box` 废弃警告，单测立即红灯失败，从根源杜绝写入即将被上游删除的配置项！

### 4.2 待验证与需你拍板的事项（Unresolved & Decisions Needed）

1. **更新签名密钥轮换确认**：由于 `.keys/release-ed25519.key` 明文存在于本地工作区，若此前已向外部测试用户分发过 `v0.1.0–v0.5.0` 安装包，直接替换 `updatePublicKey` 会使旧版客户端无法自动在线升级至新版（需发一次过渡双签或通知手动覆盖安装一次）；若目前仅自用/尚未公开发布，建议在 `v0.5.1` 立即一步到位轮换新加密密钥并删除明文私钥。
2. **设置页交互模型拍板**：针对 `[NEW-P1-6]`，你更倾向于 **(A) 子弹窗点击 `[保存]` 直接落盘并热重载内核（彻底告别“点了完成却没生效”的割裂感）**，还是 **(B) 保留页面级统一 `SaveBar`，但将子弹窗按钮文案改为 `[暂存草稿]` 并在切换侧栏页面时弹出“有未保存修改，是否保存？”拦截确认框**？（推荐方案 A）。
3. **`fallback` 故障转移组回切策略默认项**：针对 ChatGPT / Claude 锁区场景，当 1 号主住宅节点短暂断连切到 2 号备份住宅节点、随后 1 号恢复健康时，你希望默认采用 **「严格主备（主节点连续 3 次健康即切回 1 号）」**，还是 **「强粘性（只要 2 号没挂就一直固定在 2 号，避免对话中途二次换 IP，并提供选项切换）」**？
4. **下一步行动指令**：确认后，我可以立即按 `v0.5.1` 止血清单通过 TDD 流程逐项修复上述 P0/P1 缺陷。
