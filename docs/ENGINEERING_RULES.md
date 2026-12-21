# Ferry 工程铁律与质量防线（Engineering Rules）

本文档沉淀自 Ferry（渡）全量安全与稳定性审计的教训总结（[ferry_audit_and_roadmap.md](file:///d:/do/singbox-gui/ferry_audit_and_roadmap.md) 第四部分），作为本仓库所有后续开发、代码评审与发布验收的强制工程准则。

---

## 铁律一：部分视图回写核心状态禁止字面量全量覆写

- **背景教训**：`SettingsValue`、`NetworkScene`、`FerryPack` 仅暴露 `spec.RunSpec` 的子集字段。历史上直接构造 `spec.Tun{...}` 字面量曾静默抹除 `Tun.Enabled`，全量遍历 `DNS.Rules` 曾误关国内分流 DNS。
- **强制规范**：
  1. 凡从视图结构体回写 `spec.RunSpec` 的函数，**禁止用新结构体字面量覆写整个子结构**，必须先拷贝原结构体（如 `tun := config.Inbound.Tun`）再逐字段赋值。
  2. 涉及按类别切换（如内网 DNS 规则）时，必须通过显式标签（`IsIntranet`）或私有地址特征精准匹配，严禁无条件批量覆写用户其它规则。
  3. 每次新增 `RunSpec` 子字段，必须同步在 [roundtrip_property_test.go](file:///d:/do/singbox-gui/internal/app/roundtrip_property_test.go) 中补充跨接口往返不变性断言（`Settings.Set` / `EvaluateScene` / `Subs.Update` / `ImportPack` 均不得静默丢失既有字段）。

---

## 铁律二：系统级监听与自愈必须具备因果幂等与零误重启门禁

- **背景教训**：Win32 `HWND_MESSAGE` 静默丢弃 `WM_POWERBROADCAST` 广播；未过滤 `FerryTun` 自身路由变更会引发 TUN 启动后 2.5s 自杀重启及后台 DHCP/WSL 路由波动断流；只读轮询盲目唤醒 Windows 服务会与卸载/修复竞争。
- **强制规范**：
  1. 所有 Windows 系统级事件监听必须验证真实 OS 广播语义（隐藏顶层工具窗口 + `RegisterSuspendResumeNotification` 捕获 S0ix/S3 唤醒；`WM_QUERYENDSESSION`/`WM_ENDSESSION` 同步还原系统代理）。
  2. 包级 Win32 回调必须用 `sync.Once` 单例复用，严禁按调用次数泄漏 `syscall.NewCallback` 槽位。
  3. 任何 TUN/内核自愈动作必须具备**因果幂等判定**：先过滤 `FerryTun` 自身接口事件、合并场景与自愈防抖定时器、优先执行场景评估；仅在「电源唤醒」「真实物理网卡指纹变更」「`FerryTun` 接口丢失」或「Clash API 无响应」时按需重启内核。
  4. 只读状态/遥测轮询严禁自动唤醒已停止的 `FerryCore` 系统服务。
  5. 发布门禁 `scripts/verify-machine.ps1 -CheckTunIdle` 在 10 秒前后读取运行中的服务 PID、Up 状态的 FerryTun 接口 GUID 与索引、`coreInstanceId` 和 `restartCount`。两次身份须一致，重启次数的增量须为零。在实机 S0ix/S3 笔记本上另行完成合盖唤醒核验。

---

## 铁律三：安全边界净化与生态互操作元数据严格分离

- **背景教训**：将 Clash 的 `icon`、`lazy`、`tolerance`、单个废弃协议节点或文档级 `rules` 提示一刀切视为致命错误，曾导致主流机场订阅导入失败或 100% 更新失败。
- **强制规范**：
  1. **安全边界字段（100% 拒绝）**：任意本地文件路径、外部命令/插件路径、非公网 SSRF 拨号目标（`127.0.0.0/8`、`::1`、`169.254.169.254`、内网段等）、不安全 `ProgramData` 目录属主与非常规 ACE，必须零容忍拦截。
  2. **生态互操作元字段（安全忽略或局部降级）**：第三方客户端展示属性（`icon`、`hidden`、`lazy`）、URL 重复同值参数、文档级非节点配置提示（`Warnings`）或混入的少量不支持节点（`Skipped`），应局部跳过并向用户透明展示，绝不拒绝整份订阅或阻断更新。
  3. [internal/convert/testdata/](file:///d:/do/singbox-gui/internal/convert/testdata/) 下的六大客户端脱敏样本（v2rayN、3x-ui、Sub-Store、Mihomo、Shadowrocket、Hiddify）与 [golden_compat_test.go](file:///d:/do/singbox-gui/internal/convert/golden_compat_test.go) 作为不可回退的兼容性锁死基线。

---

## 铁律四：前端 UI 容器收敛、大列表虚拟化与 WCAG AA 对比度门禁

- **背景教训**：功能叠加期把复杂 CRUD 表单直接塞进设置行会引发套娃边框；未虚拟化的节点/连接/日志列表在大量数据时严重卡顿；暗色主按钮与辅助字色对比度曾跌破 3:1。
- **强制规范**：
  1. **容器收敛**：超过 3 个输入控件的复杂子配置（额外入站、分流 DNS、静态 Hosts、网络场景、TUN 排除网段、单节点工坊、配置包）一律采用「摘要行 / 按钮 + 独立 `Dialog`」收纳。
  2. **列表虚拟化**：任何可能超过 50 项的列表（节点大分组、实时连接、实时日志、规则表）必须接入 [virtual.ts](file:///d:/do/singbox-gui/frontend/src/lib/virtual.ts) 窗口化虚拟滚动。
  3. **可访问性与色彩门禁**：亮/暗双色主题的 `--btn-primary-bg` 与 `--text-3` 必须在 [audit-fixes.test.mjs](file:///d:/do/singbox-gui/frontend/tests/audit-fixes.test.mjs) 中通过 WCAG AA（≥ 4.5:1）数学对比度断言；`prefers-reduced-motion: reduce` 禁止使用 `0.01ms` 叠加 `infinite` 旋转动画。
  4. **高危操作确认**：删除分组、删除节点、卸载系统服务、清空排除网段、清理超时节点均须经过 `ConfirmDialog` 二次确认。

---

## 铁律五：跨页运行态契约、代理通道零 SSRF 与 `sing-box` 零废弃门禁（`v0.5.1` 增补）

- **背景教训**：`v0.5.0` 虽然 215 项前端纯函数单测全绿，但仍出现概览页 Top 5 卡片依赖仅在连接页挂载的 `conns.list` 导致实机恒空、本地代理拉取通道绕过 `Dialer.Control` 引发 SSRF、`Subs.SetFilter` 原地物理删节点与前缀叠加、以及写入 `sing-box 1.14` 已废弃的 `independent_cache` / `StoreRDRC` 字段等问题。
- **强制规范**：
  1. **跨页面运行态契约**：概览页等常驻组件禁止依赖仅在其它互斥页面挂载时才激活的 Store；跨页统计（如 Top 5 活跃应用）统一由后端 `Traffic` 快照直接供给，并在无头 Chromium 冒烟测试中验证“不访问连接页也能直接渲染非空排行”。
  2. **本地代理转发与无损派生视图**：凡内部组件经本地 `MixedPort` 拉取外部 URL（自定义规则集、公网订阅），必须在 `direct` 模式下禁用本地代理通道，并在首跳与每次重定向前校验主机 DNS 不解析至环回/私网/链路本地/CGNAT 地址；凡用户可随时编辑的过滤与重命名规则（`SubFilter`），必须保留不可变的原始节点快照（Immutable Source + Derived View）。
  3. **`sing-box` 零废弃警告门禁**：[deprecated_gate_test.go](file:///d:/do/singbox-gui/internal/core/compile/deprecated_gate_test.go) 在 `box.New` 挂载自定义 `deprecated.Manager` 收集器，凡触发上游废弃警告单测即红灯失败；任何配置项变更均不得引入新的上游废弃字段。

---

## 铁律六：固定 Windows 七维验收矩阵与三大发版红线

- **背景教训**：单测全绿不能证明安装升级、便携目录、服务切换、TUN 路由退出、休眠唤醒和真实网络切换均可用。尤其不能把非提权核心测试或模拟事件写成宿主机/虚拟机验收通过。
- **强制规范**：
  1. **矩阵版本化**：所有候选版本必须遵循 [WINDOWS_ACCEPTANCE.md](testing/WINDOWS_ACCEPTANCE.md) 的 `schemaVersion: 1` 七维验收矩阵；报告同时输出 JSON 和 Markdown，记录版本、提交、Windows build、产物 SHA-256、证据、隔离模式与 `PASS` / `FAIL` / `SKIP` / `NOT_RUN` 状态。
  2. **三大发版门槛**：Gate 1 `TestReleaseGateZeroConfigLoss` 验证原子持久化、部分视图往返、迁移快照和便携配置隔离；Gate 2 `TestReleaseGateProxyFaultRecovery` 与 `TestReleaseGateSysProxyJournalRecovery` 验证真实本地代理故障恢复及 fake-registry 系统代理恢复；Gate 3 `TestReleaseGateTunExitClean`、`TestTunZeroSpuriousRestartOnRouteChatter` 和 TUN 快照 fixture 验证核心退出状态与零误重启。任何自动化失败均阻断 CI 打包与发布。
  3. **隔离边界**：构建、解压、配置、报告和测试核心必须使用系统临时目录或调用方指定的仓库外目录；`package.ps1 -OutDir` 必须让所有最终产物写入该目录。默认 `test.ps1 -Isolated` 和 `acceptance.ps1` 严禁覆盖仓库 `bin/`、`dist/`。
  4. **宿主机只读**：可选宿主机验收只读检查服务、网卡、路由与 DNS；不得启停 FerryCore、修改 FerryTun/路由、写入 HKCU WinINet，亦不得按进程名终止 Ferry 或其辅助核心。
  5. **VM / 实机证据独立**：安装器实装、跨版本升级、服务装卸、TUN 退出零残留、S0ix/S3 合盖唤醒和物理网络切换必须记录为 `vm` 或 `manual-hardware`。未执行一律 `NOT_RUN`，单测、离线快照 fixture 和只读宿主检查不得代替真实证据；TUN 退出检查只比较快照，绝不自动删除路由或网卡状态。
  6. **Windows PowerShell 兼容**：验收脚本必须兼容 Windows PowerShell 5.1 与 PowerShell 7+，禁止使用 `??`、`&&`、`||` 等 PS 7-only 语法。

---

## 基础仓库不变量（CI 强制门禁）

- **进程与依赖隔离**：`cmd/ferry`、`internal/app`、`internal/spec`、`internal/ipc` 严禁引入任何 `github.com/sagernet/sing-box` 依赖；纯 Go 构建 `CGO_ENABLED=0`。
- **源码体量限制**：[check-source.go](file:///d:/do/singbox-gui/scripts/check-source.go) 强制 `cmd/` 与 `internal/` 下所有非测试 `.go` 文件 ≤ 800 行、单个函数 ≤ 50 行。
- **构建标签与隔离门禁**：`scripts/test.ps1 -Isolated` 在临时工作树执行默认、单 `with_quic`、五联标签三组全包 Go 测试及单 `with_utls` Reality 构造正例。门禁还覆盖五联标签 `go vet`、源码体量、GUI 依赖边界、前端类型检查、单测、生产构建及无头 Chromium 冒烟测试。
