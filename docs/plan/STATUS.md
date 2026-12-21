# Ferry 实施状态与待办盘点（2026-12-21 — `v1.2.0` 正式版）

## 已完成能力概览

1. **双进程安全、~20 MB 内存治理与瘦身内核（P0 / P2 / v1.0.0）**
   - `Ferry.exe`（Wails 3.1 + Svelte 5）与 `ferry-core.exe`（内嵌 `sing-box` 1.14.9，默认随包附带 SHA-256 锁定 `oh-my-hysteria` v1.4.1 辅核）独立编译运行；`internal/core/boxinclude` 仅注册客户端白名单协议，剔除服务端入站、Tor、SSH、ACME 与 gRPC 守护服务；配合 `internal/memctl` 软内存上限、`.srs` 单遍加载与默认真轻量 WebView2 销毁生命周期，托盘驻留双进程总工作集保持在 **~20 MB 以内**。
   - 支持用户态子进程模式（随机命名管道 + 匿名 stdin 传递 256 位令牌）与 `FerryCore` Windows 服务模式（一次性 UAC 安装至管理员独占 `ProgramData\Ferry\service` 目录，双向核验进程 PID、授权用户 SID、句柄锁定 SHA-256 与 256 位令牌，支持可选 SPKI 签名叠加校验）。
2. **订阅、自定义策略组、链式代理与分享互操作（P1 / P4 / v0.4.0）**
   - 支持 VLESS、VMess、Trojan、Shadowsocks、Hysteria2、TUIC、AnyTLS、WireGuard、SOCKS、HTTP 节点的受限白名单解析、编译与双向导出（URI / Base64 / Clash YAML / sing-box JSON / SIP008）。
   - 支持 URL 订阅定时更新、**单订阅独立 `User-Agent` 覆盖与继承**、**自定义策略分组（`select` / `urltest`）可视化增删改与防环/引用校验**、节点延迟测试、二维码生成与图片/屏幕二维码识别、一次性令牌局域网分享，以及 `ferry://` / `clash://` / `sing-box://` 深链确认导入与**便携版免 UAC 当前用户（`HKCU\Software\Classes\ferry`）深链协议注册开关**。
   - **v0.4.0 出站链式代理（`detour`）**：支持为节点指定前置中转节点或策略组（最大 4 跳、完整有向图含分组间接环检测、禁指 `direct`/`block`/自身）；支持 Clash YAML（`dialer-proxy`）与 sing-box JSON（`detour`，含 WireGuard endpoint）双向映射与缺失目标跳过告警；节点页提供自动过滤成环候选的前置代理选择器与 `经由: <名称>` 标识。
3. **规则系统、分流 DNS、多入站端口与遥测（P1 / P3 / v0.3.0 / v0.4.0）**
   - 支持应用/域名/IP/端口/网络匹配规则 CRUD、批量事务导入（Clash / sing-box / Proxifier PPX）、应用分组（`@group:id`）、离线规则测试器，以及 4 个内置 `geosite` / `geoip` SRS 规则集下载校验与后台自动刷新。
   - **v0.3.0 扩展**：新增自定义远程 HTTPS `.srs` 规则集与社区预设、自定义/内网分流 DNS 服务器与域名/规则集 DNS 规则、一键懒人分流预设、实时连接规则命中溯源与快速加规则/加应用组、纯 IPv4 宿主机 TUN 路由修复，以及概览页仅统计代理流量的会话下载计数。
   - **v0.4.0 多入站端口绑定（`ExtraInbounds`）**：保留主 `MixedPort` 不变，支持最多 16 条独立 `mixed` 端口绑定（`1024–65535`，防冲突校验，可绑节点/策略组/`direct`/`block`），路由前部自动注入 `inbound -> outbound` 规则并与连接溯源和代理流量统计对齐，前端支持增删改、启停与一键复制 `http://` / `socks5://` 地址。
   - 支持实时流量、连接差量快照与关闭、日志环形缓冲与明文导出、系统代理读写与异常恢复、开机自启、最小化启动、本地 DPAPI 备份与脱敏诊断包导出。
4. **TUN 复杂网络自愈、网络场景自动切换与跨机加密备份（v0.4.0）**
   - **TUN 排除预设与休眠/切网自愈**：设置页提供分类一键预设（局域网与保留网段、Docker Desktop）以及基于 Windows IP Helper API 只读探测本机 WSL / Hyper-V / Docker / Tailscale / ZeroTier 虚拟网卡真实 CIDR；纯 Go 零 CGO 监听 `WM_POWERBROADCAST` 休眠唤醒与 `NotifyIpInterfaceChange`/`NotifyRouteChange2` 接口路由变更，带 2.5s 防抖、15s 冷却与连续失败 5 分钟退避保护，并在遥测日志记录触发原因与恢复耗时。
   - **按网络环境自动切换场景**：纯 Go `wlanapi.dll` 获取 Wi-Fi SSID 并结合默认路由网卡子网/网关实现有线/无线统一指纹识别；支持多场景顺序匹配与默认兜底场景，可覆盖代理模式、默认出口、规则集与内网 DNS，具备 3s 防抖与手动覆盖保护，概览页状态栏展示当前命中场景并支持一键暂停/恢复。
   - **跨机可移植加密备份（`ferry-portable-v1`）**：在完整保留旧 Windows 账户 DPAPI 备份自动识别与兼容的基础上，新增基于 Argon2id（`t=3, m=64 MiB, p=4`）+ AES-256-GCM（元信息 AAD 认证防篡改）的口令加密备份，口令不落盘不打印并用后清零密钥切片，恢复前严格校验并自动留存恢复前 DPAPI 快照。
5. **真轻量 WebView2 销毁重建、应用内更新闭环与全量双语国际化（P5）**
   - **轻量模式（`Lightweight`）**：支持 `DisableQuitOnLastWindowClosed` 下的窗口控制器生命周期管理；最小化启动且开启轻量模式时不提前创建 WebView2，关闭主窗口或隐藏状态下开启轻量模式时真实销毁 WebView2 进程释放内存，托盘点击或深链唤醒时按需重建。
   - **应用内更新闭环**：支持 `ed25519` 签名清单校验、SHA-256 校验下载暂存（保留 `.exe` / `.zip` 扩展名），以及 `System.InstallUpdate` 启动前二次大小与常量时间 SHA-256 防篡改复核、静默拉起安装器（`/S`）与优雅退出。
   - **全量中英文双语（`zh-CN` / `en-US`）与 `v1.0.0` 效率增强**：覆盖全部页面组件、对话框、纯 TS 视图辅助模块以及动态系统托盘菜单（免开窗切换规则/全局/直连模式、系统代理、TUN 透明接管、重启内核与一键复制终端代理命令），支持启动自动运行内核（`autoStartCore`）与可选低完整性沙箱化 `xray-core` 桥接辅核。

## 发行配置与后续实机验收说明

1. **在线更新源与签名公钥已配置（`stable` / `beta` / `alpha` 三通道 + `Releases + Pre-release` 并存）**：
   - `internal/release/update.go` 已配置稳定版更新源（`/releases/latest/download/manifest-stable.json`）、测试版滚动更新源（`/releases/download/manifest-beta/manifest-beta.json`）、内测版滚动更新源（`/releases/download/manifest-alpha/manifest-alpha.json`）与项目专属 `ed25519` 公钥（`Nw03fbVL3Yyy1b5YFUZUCJNUa6re558iL0NFjj+aSdU=`）。
   - 配套签名脚本 `scripts/sign-release.go` 支持为 `stable` / `beta` / `alpha` 一键生成 `manifest-<channel>.json` 与 `.sig` 分离签名文件；对应私钥仅离线保存在本地 `.keys/`（已排除于 Git 与源码归档之外）。
2. **安装包、实机稳定性闭环与自动化流水线已就绪**：
   - `scripts/build.ps1` 统一通过 `-ldflags` 向 `internal/release.Version` 注入版本号；`scripts/test.ps1` 完整串联前端检查/单测/无头冒烟测试、Go 源码规范、双标签单测与真实子进程崩溃恢复验证；`scripts/verify-machine.ps1` 提供实机一键自检。
   - `Router` 支持退出时优雅停机服务态内核、服务 PID 变更触发自动恢复与跨模式连续日志游标；二次启动直接唤醒已驻留托盘窗口；应用内更新通过 `ShellExecuteW` 拉起管理员安装包，NSIS 安装脚本自动停旧进程并调用 `ferry-core.exe refresh-installed-service` 同步服务二进制与 GUI 哈希。
   - `.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 已配置 `windows-latest` 自动构建、全量测试、打包与 `ed25519` 签名发布流水线。
3. **日常发版人工核对**：
   - 每次大版本发布前建议在实机核对 `FerryCore` 系统服务 + TUN 网卡接管及第三方客户端配置互导。
