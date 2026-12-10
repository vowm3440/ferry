纯ai产物，试验产品，仅自用
# Ferry（渡）

Windows 专用轻量代理客户端（**v1.1.0-alpha.1**，`alpha` 预览分支；稳定版位于 `main` 分支与 GitHub Latest Release），采用 Go 1.26 + Wails 3.1 + Svelte 5 架构，通过独立内核宿主进程内嵌 `sing-box` 1.14.7（并可选挂载 SHA-256 锁定、低完整性受限令牌与 Windows Job 沙箱隔离的本地 `xray-core` 桥接辅核）。后台托盘驻留态双进程总工作集稳定保持在 **~20 MB 以内**。本项目按 `GPL-3.0-or-later` 开源，与 `sing-box` 官方无隶属关系。

完整架构设计见 [PLAN.md](docs/plan/PLAN.md)，前后端绑定契约见 [api.md](docs/plan/api.md)，工程质量铁律见 [ENGINEERING_RULES.md](docs/ENGINEERING_RULES.md)，当前实施与验收状态见 [STATUS.md](docs/plan/STATUS.md)。

## 构建与验证

环境要求：Windows 10/11 x64、Go 1.26.2、Node.js 24、pnpm 9+（锁文件 `lockfileVersion: '9.0'`），以及系统 WebView2（无需 CGO / C 编译器）。

```powershell
go mod download
.\scripts\build.ps1
.\scripts\test.ps1
.\bin\Ferry.exe
```

- `scripts\build.ps1`：构建前端静态资源（自动剔除仅浏览器调试使用的演示 chunk），注入版本号（`-Version`）并编译精简版 `bin\ferry-core.exe`（仅注册客户端所需协议）与 `bin\Ferry.exe`（零内核依赖）。
- `scripts\test.ps1` 执行前端构建与测试、Go 源码检查、`go vet`、完整标签与默认标签测试、单独 QUIC 标签测试、独立 uTLS Reality 构造测试、真实子进程稳定性验证，以及 GUI 的依赖检查。传 `-Isolated` 可从包含未提交、未跟踪源码的临时副本执行。需要保留二进制时，用 `-BinDir` 指定仓库外的输出目录。
- `scripts\verify-machine.ps1 -ArtifactOnly -BinDir <目录> -ExpectedVersion <版本>` 检查二进制版本、真实子进程崩溃恢复、端口释放和 TUN 回归。默认模式还检查本机代理与服务状态。在专用实机上启用 TUN 后，单独运行 `scripts\verify-machine.ps1 -CheckTunIdle`，通过安装时授权的 GUI 读取 10 秒前后的服务 PID、活动适配器标识、内核实例 ID 和重启次数，并核对重启增量为零。
- `scripts\bench-webview-mem.ps1 -TargetPid <PID>` 输出该进程所拥有的 WebView2 内存。专用机器上可用 `-Scenario All -ExpectedExe <Ferry-devtools.exe 完整路径> -CdpPort <端口>` 依次记录冷启动、失焦、200 条实时连接、最小化还原和托盘重开。按提示操作窗口、准备测试流量，脚本核对窗口和页面状态。
- `scripts\package.ps1 -Version 1.1.0-alpha.1`：执行全量测试门禁后自动调用 NSIS（`makensis`）编译 `Ferry-1.1.0-alpha.1-windows-amd64-setup.exe` 安装程序（覆盖升级时自动停旧进程并同步刷新已安装的 `FerryCore` 服务），同时生成便携版压缩包、GPL 对应源码归档与 SHA-256 校验文件。
- `go run .\scripts\sign-release.go` 与 `.github\workflows\{ci,release}.yml`：支持本地签名与 GitHub Actions 自动 CI 验证及 tag 自动打包发布；正式版标签（如 `v1.0.0`）发布为 `Latest Release`（`stable` 通道），`v*-alpha.*` / `v*-beta.*` 预发布标签发布为 `Pre-release`（不覆盖 `Latest`），并分别维护滚动 `manifest-alpha` / `manifest-beta` 清单，实现正式版与内测/测试版并存。

## 核心特性

- **双进程隔离、~20 MB 内存治理与真轻量模式**：`Ferry.exe` 运行于普通用户权限，通过命名管道控制 `ferry-core.exe`（`cmd/ferry` 不链接任何 `sing-box` 代码）；默认开启真轻量模式，关闭主窗口后真实销毁 WebView2 渲染树并释放后台遥测缓存，配合 `internal/memctl`（`GOMEMLIMIT` 软上限、规则集单遍零冗余加载与 Win32 工作集定期裁剪），后台驻留总内存稳定控制在 **~15–20 MB**；支持启动自动运行内核（`autoStartCore`）、动态系统托盘免开窗切换规则/全局/直连模式、系统代理、TUN 透明接管及一键复制终端代理命令（PowerShell / CMD / Bash）。
- **协议、订阅与自定义玩法工坊**：支持 VLESS（含 Reality / uTLS / Windows 原生 TLS 引擎 / WS Early-Data / gRPC / HTTPUpgrade）、VMess、Trojan、Shadowsocks 2022 & UoT/插件、ShadowTLS v1–v3、Snell v4/v6、Hysteria2（端口跳跃与带宽单位）、TUIC、AnyTLS、WireGuard（多 Peer 与 Base64 reserved）、Multiplex 与 ECH/TLS Fragment；提供受 **SHA-256 锁定 + 低完整性受限令牌（防 `LocalSystem` 提权）+ Windows Job 64 MiB 内存/进程沙箱 + Stdin 无落盘凭据 + TUN 进程防环豁免**保护的可选本地 `xray-core` 辅核桥接（无缝兼容 `XHTTP / SplitHTTP` 与 `VLESS-Encryption` 节点）；支持**订阅节点正则过滤/重命名流水线**、**动态正则策略组**与**真·有序粘性故障转移组（True Sticky Fallback）**、**机场官网/客服/公告元信息**、**单节点工坊**、**TCP/HTTP 双模测速**、**批量清理超时节点**及**单节点真实落地出口 IP/ASN 体检**。
- **隐私防护盾、AI/开发者增强与企业 VPN 共存**：一键**隐私泄漏自检**（并发检测直连/代理 IPv4 & IPv6 与 DNS/TUN/QUIC/WebRTC 态势）、**代理屏蔽 QUIC (`UDP 443`) / WebRTC STUN**、**纯 Go 零 CGO UWP 应用回环豁免工具**、**目录路径通配符（Folder Glob）**、**FakeIP 排除列表**、**自动 DHCP 内网分流 DNS**、**物理出口网卡绑定**与 **TUN `dns_mode`**；分流预设覆盖 OpenAI / Anthropic / Gemini / Perplexity / xAI 与 Cursor / Windsurf / Antigravity / Claude Code，并支持一键创建 AI 专属固定地区粘性分组。
- **规则与分流**：Proxifier 风格规则编辑与拖拽排序、**「直连 + TLS 分片（`direct_fragment`）」抗 SNI 阻断动作**、应用分组（`@group:id`）、离线规则测试器、Clash / sing-box / PPX 规则导入预览、**分流预设方案**与无凭据 **`.ferry-pack.json` 配置包导入导出**；支持内置 `geosite` / `geoip`、**自定义远程 HTTPS `.srs` 规则集**与可选 **GitHub 公网 HTTPS 加速镜像**。
- **分流 DNS、静态 Hosts、代理流量统计与实时连接溯源**：支持自定义/公司内网 DNS 上游（含 DoQ/DoH3/`local` 与域名 DoH 自动 bootstrap）、**静态 `Hosts` 映射表**与域名/规则集级分流 DNS；纯 IPv4 宿主机 TUN 模式自动屏蔽虚假 IPv6 路由与 `AAAA` 响应；主页上下行总流量统一统计代理流量；实时连接页支持多列排序、悬停防跳行与规则命中溯源。
- **系统代理与服务模式 TUN**：WinINet 系统代理接管与崩溃自动恢复；支持一次性 UAC 安装 `FerryCore` 系统服务（ProgramData 受保护目录 + 句柄锁定 SHA-256 + 256 位随机密钥 + 用户 SID/PID 双向管道校验），免 UAC 切换 TUN 并支持可视化编辑 `tun.excludes` 排除网段。
- **安全存储、应用内更新与双语界面**：配置与凭据使用当前 Windows 账户 DPAPI 加密落盘；支持 `ed25519` + SHA-256 双重校验的应用内更新安装闭环、同账户加密备份恢复、脱敏诊断导出，以及全界面与系统托盘的简体中文 / English 即时切换。
