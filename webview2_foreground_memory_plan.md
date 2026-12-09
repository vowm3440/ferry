# Ferry 前台驻留态 WebView2 内存优化方案（Implementation Plan）

已实施的窗口、迁移与遥测契约见第 6 节。下列实机基线采自优化前的构建。

## 1. 实机内存基线画像（Empirical Baseline）

当前 Ferry 在**关闭主窗口退居托盘**时（真轻量模式）会销毁 WebView2，双进程工作集已稳定在 `~15–20 MB`；但当用户**打开 Ferry 挂在前台（桌面常驻 / 副屏监控 / 失焦挂机 / 最小化至任务栏）**时，WebView2 进程树长期驻留，成为绝对的内存大头。

对当前本机正在前台运行的 `Ferry.exe`（`EdgeWebView2 158.0.4370.61`，`1.5x` DPI）进行无侵入进程树采样，实测基线如下：

| 进程角色 | 实测 PID | 任务管理器「内存」<br>(`WorkingSetPrivate`) | 总工作集<br>(`WorkingSet`) | 私有提交内存<br>(`PrivateBytes`) | 占比（按任务管理器口径） | 核心膨胀特征 |
| :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| **Renderer** (`--type=renderer`) | `192368` | **68.01 MiB** | 142.74 MiB | 93.40 MiB | **51.6%** | 545 KB 单包全量解析、1Hz `ExecuteScript`/`fetch` 编译缓存与 JSON 分配抖动、4 光栅线程 |
| **GPU Process** (`--type=gpu-process`) | `190576` | **33.90 MiB** | 85.30 MiB | **185.57 MiB** | **25.7%** | 1Hz 复杂贝塞尔 `<svg>` + `<linearGradient>` + `non-scaling-stroke` 持续挤满 Skia GPU 纹理缓存 |
| **Browser** (`msedgewebview2.exe` 根进程) | `72996` | **20.97 MiB** | 115.43 MiB | 33.00 MiB | **15.9%** | `msSmartScreenProtection` 被覆盖失效、全量 `*` 资源拦截流、82+ MiB 启动冷页常驻 |
| **NetworkService** (`network.mojom`) | `196152` | **5.11 MiB** | 38.76 MiB | 10.81 MiB | **3.9%** | `> 8 KB` 事件触发每秒 HTTP `fetch('/wails/eventpayload/...')` 持续唤醒网络栈 |
| **StorageService** (`storage.mojom`) | `195192` | **2.63 MiB** | 21.39 MiB | 7.40 MiB | **2.0%** | 旧界面通过 `localStorage` 读写 `ferry.theme` / `ferry.language` 时会使用此进程及其 LevelDB 存储。 |
| **Crashpad** (`--type=crashpad-handler`) | `196804` | **1.21 MiB** | 13.21 MiB | 2.98 MiB | **0.9%** | ~12 MiB 启动映射冷页未裁剪 |
| **WebView2 子树合计（6 进程）** | — | **131.83 MiB** | **416.83 MiB** | **333.16 MiB** | **100%** | 同机另一 WebView2 应用（`GameViewer.exe`）7 进程总工作集仅 `105.27 MiB`（Ferry 为其 **3.96 倍**） |
| *(参照：`Ferry.exe` + `ferry-core.exe`)* | `42760` / `42672` | *28.06 MiB* | *46.04 MiB* | *174.99 MiB* | — | Go 双进程经 `memctl` 治理后仅占总工作集的 **9.9%**，WebView2 占 **90.1%** |

---

## 2. 六大源码级根因定位（Root-Cause Analysis）

### RC-1：非活动页面仍每秒盲推 `connections:snapshot` 与 `logs:entry`，触发 Wails `ExecuteScript` / HTTP `fetch` 持续制造 V8 堆垃圾
- **证据位置**：[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go#L212-L232)、[connections.go](file:///d:/do/singbox-gui/internal/app/connections.go#L60-L96)、[logs.go](file:///d:/do/singbox-gui/internal/app/logs.go#L37-L70)、[parse-inspect.ts](file:///d:/do/singbox-gui/frontend/src/lib/api/parse-inspect.ts#L62-L65)。
- **机制剖析**：
  1. 前端 [conns.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/conns.svelte.ts#L159-L169) 与 [logs.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/logs.svelte.ts#L143-L154) 仅在挂载对应页面时才注册 `Events.On`；离开页面时甚至主动调用 `connsPause(false)` / `logsPause(false)` 恢复后端推送。但 `@wailsio/runtime` 的 `eventListeners` 纯驻留于 JS 侧，Go 后端对此毫不知情，`connectionsPaused` 与 `logsPaused` 默认恒为 `false`。
  2. 用户挂在默认的**概览页**（或节点/订阅/规则/设置页）时，Go 后端每秒仍在拉取全部连接并构造 `connectionDelta{Items, Added, Updated, Removed}`——不仅**将活动连接在 `Items` 和 `Updated` 中双倍序列化**（前端 [parse-inspect.ts](file:///d:/do/singbox-gui/frontend/src/lib/api/parse-inspect.ts#L62) 明文注释忽略了 `added/updated/removed`），而且即使连接列表零变化，只要 `len(items) > 0` 就每秒调用 `desktop.Event.Emit`。
  3. Wails v3.1.0 的 `DispatchWailsEvent` 对 `<= 8192 B` 负载使用 `inlineEventJS`（内部把 JSON 字符串通过 `%s` 和 `%[1]s` **拼接两遍**后调用 `ExecuteScript`，每次都是全新的脚本源码，直接击穿并污染 V8 内存 `CompilationCache`）；对 `> 8192 B` 负载（约 15+ 条活动连接即触发）走 `refEventJS`，每秒发起 `fetch('/wails/eventpayload/<id>', {cache:'no-store'})`，穿透 **Renderer → NetworkService → Browser `WebResourceRequested` COM 拦截 → Go `IStream` 分配 → Blink JSON 解析 → `dispatchWailsEvent`**，最终在 JS 侧命中 `if (!listeners) return;` 全部沦为年轻代/老生代垃圾，迫使 V8 动态调大 NewSpace Semi-Space 与 OldSpace GC 水位线。

### RC-2：窗口状态盲区（最小化至任务栏 ≠ 隐藏）与无差别 1Hz `traffic` 推送
- **证据位置**：[window_windows.go](file:///d:/do/singbox-gui/cmd/ferry/window_windows.go#L33-L101)、[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go#L188-L216)、[core.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/core.svelte.ts#L70)。
- **机制剖析**：
  1. `windowController.hidden` 仅在点 `×` 触发 `handleClosing` 时置为 `true`。用户点击标题栏 `—` **最小化到任务栏**时，`winCtrl.IsHidden()` 仍为 `false`！此时 Wails 虽在 `WM_SIZE == SIZE_MINIMIZED` 时隐藏了控制器，但 Go 后端仍以 1Hz 高频调用 `ExecuteScript` 灌入 `traffic` / `connections` / `logs`，持续唤醒已最小化的渲染与网络进程，打断 Chromium 后台空闲 GC。
  2. 即便挂在概览页前台，当处于**零流量静置期**（60 秒曲线已全为 `0` 且连接数未变）或切到**非概览页**（侧栏仅需 `activeConns` 与 `memoryBytes`，根本不消费 120 个历史速率点与 `topApps`）或**窗口未聚焦挂在副屏**时，后端仍每秒全量推送完整 `Traffic` 数组，前端 [core.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/core.svelte.ts#L70) 也无视 `uptimeMs >= 1h` 时 UI 只显示到「小时 + 分钟」（[format.ts](file:///d:/do/singbox-gui/frontend/src/lib/format.ts#L78)）而每秒触发响应式重算。

### RC-3：1Hz 动态贝塞尔 SVG + 渐变遮罩持续冲刷 Skia GPU 纹理缓存（GPU 提交高达 `185.6 MiB`）
- **证据位置**：[Sparkline.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Sparkline.svelte#L100-L125)、[OverviewPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/OverviewPage.svelte#L51-L57)。
- **机制剖析**：
  1. `Sparkline.svelte` 每秒重算并替换 4 条含 59 段三次贝塞尔指令的 `<path d="...">` 字符串，且同时叠加 `<linearGradient>` 面积填充与 `vector-effect="non-scaling-stroke"`。
  2. 在 Chromium / Skia D3D11 管线中，带非缩放描边与渐变填充的凹贝塞尔路径无法命中静态几何缓存，每秒都会在 GPU 进程的 Skia `GrContext` 资源池中重新三角化并分配新的 Path Mask / Atlas 纹理，几分钟内即可将 Skia 默认 GPU 资源缓存预算（96–128+ MiB）吃满，直接解释了实测 GPU 进程 `185.57 MiB` 的高额 `PrivateBytes`。
  3. 概览页高频刷新卡片（`HeroCard`、`TrafficCard`、`StatTiles`、`TopAppsCard`、侧栏 `.core-chip`）未声明 CSS `contain: content`，每秒局部文本更新会向上冒泡，扩大合成层脏矩形重绘范围。

### RC-4：首屏 `545 KB` JS + `74 KB` CSS 单包全量加载、Store 抢跑加载与休眠 Dialog 常驻挂载
- **证据位置**：[App.svelte](file:///d:/do/singbox-gui/frontend/src/App.svelte#L25-L62)、[vite.config.ts](file:///d:/do/singbox-gui/frontend/vite.config.ts#L39-L46)、[rules.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/rules.svelte.ts#L78-L84)、[NodesPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/NodesPage.svelte#L334-L371)。
- **机制剖析**：
  1. `App.svelte` 静态导入全部 7 个页面及全局弹窗，编译出单一 `544,955 B` JS 与 `74,433 B` CSS 产物。用户即使只打开概览页挂机（或从托盘轻量模式唤醒重建窗口），V8 与 Blink 也必须一次性解析编译全部 7 页 + 25+ 个复杂弹窗的 AST、`SharedFunctionInfo`、字节码与 CSS 规则表。
  2. `App.svelte` 启动即调用 `rules.attach(backend)`，在概览页抢跑拉取全量 `Rules.List()` 与 `AppGroups.List()` 常驻 V8 老生代；同时 `NodesPage`、`SettingsPage`、`RulesPage` 中多个弹窗组件始终处于挂载态（通过 `open` prop 控制内部 `{#if open}`），保留了多余的组件闭包实例。

### RC-5：重复 `--disable-features` 覆盖 Bug、2 个 5 字节键引出独立 `StorageService` 进程与未收敛的引擎参数
- **证据位置**：[devtools_off_windows.go](file:///d:/do/singbox-gui/cmd/ferry/devtools_off_windows.go#L7-L17)、[devtools_windows.go](file:///d:/do/singbox-gui/cmd/ferry/devtools_windows.go#L19-L35)、[theme-init.js](file:///d:/do/singbox-gui/frontend/public/theme-init.js#L6)、[index.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/i18n/index.svelte.ts#L24)、[theme.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/theme.svelte.ts#L37)。
- **机制剖析**：
  1. **参数覆盖 Bug（已由实机命令行证实）**：Wails v3 `setupChromium` 默认先生成 `--disable-features=msSmartScreenProtection`（合并 `WindowsOptions.DisabledFeatures`），随后才追加 `AdditionalBrowserArgs`。Ferry 在 `AdditionalBrowserArgs` 里手写了第二个 `--disable-features=Translate,...`，导致 Chromium 参数表**后值覆盖前值**，实机 PID `72996` 命令行中 `msSmartScreenProtection` 已被意外重新开启！
  2. **多余的 `StorageService` 进程（`21.39 MiB` WS）**：全仓库仅 `theme-init.js`、`theme.svelte.ts` 与 `i18n/index.svelte.ts` 读写 `localStorage`（仅存 `'dark'` 与 `'zh-CN'`），就触发 Chromium 启动独立的 `storage.mojom.StorageService` 进程及 LevelDB 实例。
  3. **默认缓存与线程冗余**：`WebviewUserDataPath` 为空导致落入 `%APPDATA%\Ferry.exe`（Roaming 漫游目录）且未限制磁盘/媒体缓存；Renderer 默认开启 `--num-raster-threads=4` 及默认 V8 Semi-Space 上限，对于纯本地嵌入式 2D 控制面板属于过度分配。

### RC-6：`internal/memctl` 仅裁剪 Go 自身进程，WebView2 启动期预读的 `~285 MiB` 冷页永久驻留
- **证据位置**：[trim_windows.go](file:///d:/do/singbox-gui/internal/memctl/trim_windows.go#L9-L12)、[memctl.go](file:///d:/do/singbox-gui/internal/memctl/memctl.go#L37-L71)。
- **机制剖析**：Edge WebView2 启动时自动附带 `--startup-read-main-dll` 与 `--ssd-no-pressure-read-main-dll`，在首屏 2 秒内将大量一次性初始化代码页（`msedge.dll` 冷段、ICU 字典、D3D 着色器编译器）预读进 6 个子进程工作集（造成 `416.8 MiB` 总工作集 vs `131.8 MiB` 私有工作集的巨大落差）。`memctl` 目前只对 `windows.CurrentProcess()`（`Ferry.exe`）执行工作集回收，从未对自身派生的 `msedgewebview2.exe` 子树做启动后冷页归还或失焦静置回收。

---

## 3. 量化优化目标（Optimization Targets）

| 前台运行子状态 | 指标口径 | 当前实测基线 | 优化目标区间 | 预期降幅 |
| :--- | :--- | :---: | :---: | :---: |
| **状态 A：前台活跃聚焦**<br>（打开概览页正常查看/操作） | 任务管理器 `WorkingSetPrivate`<br>总工作集 `WorkingSet`<br>虚拟提交 `PrivateBytes`<br>WebView2 进程数 | `131.8 MiB`<br>`416.8 MiB`<br>`333.2 MiB`<br>`6 个` | **`55 – 75 MiB`**<br>**`110 – 160 MiB`**<br>**`150 – 200 MiB`**<br>**`5 个`** | **↓ 43% – 58%**<br>**↓ 62% – 73%**<br>**↓ 40% – 55%**<br>**-1 独立进程** |
| **状态 B：前台未聚焦静置 ≥ 60s**<br>（挂在桌面/副屏常驻，焦点在其它软件） | 任务管理器 `WorkingSetPrivate`<br>总工作集 `WorkingSet`<br>后台无效 IPC 脚本执行率 | `131.8 MiB`<br>`416.8 MiB`<br>`2 – 12 次/秒` | **`30 – 48 MiB`**<br>**`65 – 95 MiB`**<br>**`0 – 0.5 次/秒`** | **↓ 64% – 77%**<br>**↓ 77% – 84%**<br>**↓ > 85%** |
| **状态 C：最小化至任务栏**<br>（点 `—` 最小化，非点 `×` 进托盘） | 任务管理器 `WorkingSetPrivate`<br>总工作集 `WorkingSet`<br>Go → WebView2 推送频率 | `131.8 MiB`<br>`416.8 MiB`<br>`2 – 12 次/秒` | **`15 – 25 MiB`**<br>**`30 – 50 MiB`**<br>**`0 次/秒`** | **↓ 81% – 88%**<br>**↓ 88% – 93%**<br>**↓ 100%** |

---

## 4. 整体治理架构（Architecture Overview）

```mermaid
flowchart TD
    subgraph WinState["四态窗口控制器 (windowController)"]
        S1["Active Focused (前台聚焦)"]
        S2["Unfocused / Idle >= 60s (前台挂机/副屏)"]
        S3["Minimized to Taskbar (任务栏最小化)"]
        S4["Closed to Tray (真轻量销毁 WebView2)"]
    end

    subgraph GoBroker["Go 按需遥测与资源调度器 (cmd/ferry + internal/app)"]
        D1["按需流门禁 (telemetry.demand)<br/>仅在页面挂载时轮询/推送 conns & logs"]
        D2["真增量连接差量<br/>零变化不发事件 · 消除 Items+Updated 双份序列化"]
        D3["Traffic 自适应节流<br/>聚焦 1Hz · 失焦降频 · 全零静置 0.1Hz · 非概览页轻量摘要 · 最小化 0Hz"]
        D4["动态 /theme-init.js + Settings.SetTheme<br/>桌面端零 localStorage 访问"]
    end

    subgraph Frontend["前端 V8 & GPU 减负层 (Svelte 5 + Vite)"]
        F1["路由与重型 Dialog 按需 import()<br/>首屏 JS 545KB -> ~135KB · modulePreload: false"]
        F2["Rules Store 懒加载 + 自适应 Uptime 计时器"]
        F3["Sparkline Canvas 2D 单缓冲原地重绘 + CSS contain: content<br/>消除 Skia 1Hz 贝塞尔渐变纹理缓存膨胀"]
    end

    subgraph EngineOS["WebView2 引擎与 OS 工作集治理 (internal/memctl)"]
        E1["修复 WindowsOptions.DisabledFeatures 合并<br/>禁用 StorageServiceOutOfProcess / SmartScreen / BFCache 等"]
        E2["--num-raster-threads=1 · 1MiB Cache 上限<br/>--js-flags=--optimize-for-size,--max-semi-space-size=2"]
        E3["受控子进程树冷页裁剪 (CreateToolhelp32Snapshot)<br/>首屏稳定后 4s 单次裁剪 + 失焦 60s 静置裁剪 + 最小化裁剪/EcoQoS"]
    end

    WinState --> GoBroker
    WinState --> EngineOS
    GoBroker --> Frontend
    Frontend --> EngineOS
```

---

## 5. 五阶段分步实施方案（Phased Implementation Plan）

> [!IMPORTANT]
> 所有改动严格遵守 [ENGINEERING_RULES.md](file:///d:/do/singbox-gui/docs/ENGINEERING_RULES.md)：`cmd/ferry`、`internal/app`、`internal/memctl` 零 `sing-box` 依赖；纯 Go `CGO_ENABLED=0`；非测试 `.go` 单文件 ≤ 800 行、单函数 ≤ 50 行；完整兼容既有 Go 单测与 7 套无头浏览器冒烟测试。

### Phase 1：按需遥测订阅与增量自适应推送治理（Go ↔ Wails IPC 层）

1. **按需遥测门禁（消除非活动页 `connections:snapshot` 与 `logs:entry` 盲推）**
   - **修改文件**：[session.go](file:///d:/do/singbox-gui/internal/app/session.go)、[connections.go](file:///d:/do/singbox-gui/internal/app/connections.go)、[logs.go](file:///d:/do/singbox-gui/internal/app/logs.go)、[system.go](file:///d:/do/singbox-gui/internal/app/system.go)、[system_tools.go](file:///d:/do/singbox-gui/internal/app/system_tools.go)、[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go)。
   - **设计细节**：
     - 在 `inspectionState` 中引入 `demandGated bool` 及 `activePage string`、`connsActive bool`、`logsActive bool`；仅在桌面宿主 `cmd/ferry/main_windows.go` 启动时调用 `session.EnableTelemetryDemandGate()` 开启门禁，并同步在 `System.Capabilities()` 中公布 `"telemetry.demand"` 能力。
     - **向后兼容保障**：纯 Go 单测（如 [inspection_flow_test.go](file:///d:/do/singbox-gui/internal/app/inspection_flow_test.go) 中的 `TestTelemetryDeltasPauseAndLogExport`）不开启 `demandGated`，原有行为 100% 不变；前端假后端冒烟测试（[flows-inspect.mjs](file:///d:/do/singbox-gui/frontend/tests/smoke/flows-inspect.mjs)）未公布 `"telemetry.demand"` 时不发起额外 RPC，`I1` 与 `I` 门禁零破坏。
     - 在 `Window` 服务新增 `SetViewState(ctx, page string, connsActive, logsActive bool) error`：
       - 当 `demandGated && !connsActive` 时：`pollConnections` 直接短路返回，且立即置 `s.inspection.previous = nil` 释放 Go 侧快照缓存，**零 IPC 序列化、零 `ExecuteScript` / `fetch`**。
       - 当 `demandGated && !logsActive` 时：停止每秒 `logs:entry` 推送（仅在 `Logs.Snapshot` / `Logs.Export` / `ResetTelemetryOnStop` 时按需拉取游标）。
2. **消除 `connections:snapshot` 双倍序列化与零变化空转推送**
   - **修改文件**：[connections.go](file:///d:/do/singbox-gui/internal/app/connections.go)、[conns.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/conns.svelte.ts)、[parse-inspect.ts](file:///d:/do/singbox-gui/frontend/src/lib/api/parse-inspect.ts)。
   - **设计细节**：
     - 当 `len(delta.Added) == 0 && len(delta.Updated) == 0 && len(delta.Removed) == 0` 时，后端**不发射** `connections:snapshot` 事件；连接持续时长由前端 `ConnsStore` 在激活且未暂停时用轻量本地秒钟驱动 `now`，无需每秒重传整表。
     - 在 `demandGated` 桌面模式下，新增纯增量事件（或在 `connectionDelta` 中省略冗余全量 `Items`，前端 `ConnsStore` 基于初始 `Connections.Snapshot()` 原地合并 `added / updated / removed`，复用未变化连接的 JS 对象引用），将 200 连接挂机时的每秒 JSON 负载从 `~80–120 KB`（触发 HTTP `fetch`）压降至 `< 2 KB`。
3. **`traffic` 事件窗口感知与静置合并**
   - **修改文件**：[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go)、[traffic.go](file:///d:/do/singbox-gui/internal/core/host/traffic.go)。
   - **设计细节**：
     - **任务栏最小化（`winCtrl.IsMinimized()`）**：等同于隐藏态，完全暂停 `emitTelemetryStep`（`0 Hz`），内核健康巡检降为 `0.2 Hz`（5 秒一次）。
     - **非概览页（`activePage != "overview"`）**：每 `3s`（或 `activeConns` / 内存变化超过 `256 KiB` 时）仅推送不含 `upHistory / downHistory / topApps` 的轻量摘要，切回概览页时立即补推一次完整 `Traffic` 快照。
     - **概览页零流量静置**：当 `up == 0 && down == 0` 持续填满 60 秒全零历史且 `activeConns` 未变时，退入静置心跳（`10s` 一次）；一旦出现任意非零速率或连接数变化，当拍立即恢复 `1 Hz`。
     - **前台未聚焦（`!winCtrl.IsFocused()`）**：推送周期从 `1s` 自适应放宽至 `2s`（可配置，见文末决策项）。

---

### Phase 2：前端首屏按需分包、Store 懒加载与 `<canvas>` 零抖动渲染（Frontend & GPU 层）

1. **路由级与重型弹窗按需 Code-Splitting（削减 ~70% 首屏 JS/CSS 编译驻留）**
   - **修改文件**：[App.svelte](file:///d:/do/singbox-gui/frontend/src/App.svelte)、[vite.config.ts](file:///d:/do/singbox-gui/frontend/vite.config.ts)，以及 [NodesPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/NodesPage.svelte)、[RulesPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/RulesPage.svelte)、[SubsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SubsPage.svelte)、[SettingsPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/SettingsPage.svelte)。
   - **设计细节**：
     - `OverviewPage` 保持首屏同步直出（零白屏、零闪烁）；其余 6 个页面（`NodesPage`、`SubsPage`、`RulesPage`、`ConnsPage`、`LogsPage`、`SettingsPage`）及全局低频弹窗（`ShareDialog`、`DeepLinkDialog`）改为按需动态 `import()` 组件加载（所有 chunk 均内嵌于 `Ferry.exe` 内存 `embed.FS`，本机加载耗时 `< 1 ms`）。
     - 在 [vite.config.ts](file:///d:/do/singbox-gui/frontend/vite.config.ts#L45) 将 `build.modulePreload` 设为 `false`，防止 Vite 在 `index.html` 注入 `<link rel="modulepreload">` 导致 WebView2 启动时仍然把所有懒加载页面的 JS/CSS 提前拉进 V8 编译缓存。
     - 各页面内的低频重型弹窗（`NodeEditorDialog`、`NodeInspectDialog`、`PrivacyLeakDialog`、`UwpLoopbackDialog`、`XrayBridgeDialog`、`LazyPresetDialog`、`PackDialog`、`ImportDialog` 等）改为 `{#if dialogOpen}` 条件挂载 + 按需加载，关闭后彻底销毁组件实例释放闭包。
2. **Store 按需懒加载与自适应计时器**
   - **修改文件**：[rules.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/rules.svelte.ts)、[core.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/core.svelte.ts)、[RulesPage.svelte](file:///d:/do/singbox-gui/frontend/src/pages/RulesPage.svelte)、[ConnsView.svelte](file:///d:/do/singbox-gui/frontend/src/pages/conns/ConnsView.svelte)。
   - **设计细节**：
     - `rules.attach(backend)` 仅绑定后端引用与 `rules:applied` 监听（已加载过才刷新），不再在概览页启动时抢跑调用 `Rules.List()` 与 `AppGroups.List()`；改为在进入 `RulesPage` 或 `ConnsPage` 时调用 `rules.ensureLoaded()` 按需拉取，离开 `RulesPage` 时释放 `rules.sets` 临时缓存。
     - `core.svelte.ts` 的 `#timer`（`uptimeMs`）：在 `!this.running`、`document.visibilityState === 'hidden'` 或不在概览页时彻底 `clearInterval` 停表（切回概览页或重新可见时按 `#uptimeBase + (Date.now() - #uptimeAt)` 即时校准）；当 `uptimeMs >= 3_600_000`（满 1 小时后 UI 文案只精确到分钟）时，自动将 tick 间隔放宽至 `15s`。
3. **`Sparkline` `<canvas>` 2D 单纹理原地绘制 + 卡片级 CSS `contain` 隔离（根治 GPU `185 MiB` 提交膨胀）**
   - **修改文件**：[Sparkline.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Sparkline.svelte)、[HeroCard.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/HeroCard.svelte)、[TrafficCard.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/TrafficCard.svelte)、[StatTiles.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/StatTiles.svelte)、[TopAppsCard.svelte](file:///d:/do/singbox-gui/frontend/src/pages/overview/TopAppsCard.svelte)、[Sidebar.svelte](file:///d:/do/singbox-gui/frontend/src/lib/components/Sidebar.svelte)。
   - **设计细节**：
     - 将 `Sparkline.svelte` 由每秒变异 4 条复杂 SVG `<path>` 升级为**固定单实例 `<canvas>` 2D 上下文原地重绘**（复用同一块位图缓冲 `ctx.clearRect` + `bezierCurveTo`，保留完全一致的 Fritsch-Carlson 单调三次贝塞尔曲线、渐变填充、虚线网格、DPR 高分屏锐度与主题色响应；经核查 `frontend/tests/` 无任何测试耦合 `<svg class="spark">` 选择器）。
     - 增加序列指纹短路：当相邻两拍 `up` / `down` 数组内容与主题色未发生变化（如全零静置期）时**跳过重绘**，彻底终结 Skia GPU Path Mask 纹理池的持续膨胀。
     - 为概览页动态卡片与侧栏底部状态芯片添加 `contain: layout paint`（或 `contain: content`），将每秒文字刷新的重排/重绘严格封闭在卡片内部矩形。

---

### Phase 3：WebView2 引擎参数修复、消除 `StorageService` 独立进程与缓存收敛（Engine 层）

1. **修复 `--disable-features` 覆盖 Bug 并精简嵌入式无用子系统**
   - **修改文件**：[devtools_off_windows.go](file:///d:/do/singbox-gui/cmd/ferry/devtools_off_windows.go)、[devtools_windows.go](file:///d:/do/singbox-gui/cmd/ferry/devtools_windows.go)。
   - **设计细节**：
     - 将特性禁用列表从 `AdditionalBrowserArgs` 迁移至 `application.WindowsOptions.DisabledFeatures`，确保 Wails 将默认的 `msSmartScreenProtection` 与自定义列表去重合并为**唯一一条** `--disable-features=...`：
       - `Translate`, `msHubApps`, `msEdgeSidebarV2`, `msWebOOUI`, `msPdfOOUI`, `SpareRendererForSitePerProcess`, `BackForwardCache`, `MediaRouter`, `OptimizationHints`, `AudioServiceOutOfProcess`, `AutofillServerCommunication`, `StorageServiceOutOfProcess`。
     - *注*：显式**保留** Chromium 默认开启的 `CalculateNativeWinOcclusion`（Windows 原生窗口遮挡检测），让 Ferry 被其它全屏窗口完全遮挡时自动暂停合成器帧提交并释放图块缓冲。
     - 收敛 `AdditionalBrowserArgs`：
       - `--renderer-process-limit=1`
       - `--num-raster-threads=1`（由实机默认的 4 光栅线程降为 1，省去 3 组光栅工作栈与暂存缓冲）
       - `--disk-cache-size=1048576`、`--media-cache-size=1048576`（1 MiB 封顶，杜绝静态内嵌资源与事件载荷在 Browser/Network 进程堆积缓存索引）
       - `--disable-background-networking`、`--disable-component-update`、`--disable-sync`、`--disable-domain-reliability`、`--no-pings`
       - `--js-flags=--optimize-for-size,--max-semi-space-size=2`（注意使用**无空格逗号分隔**，规避 Wails `strings.Join(..., " ")` 拆参陷阱；限制 V8 年轻代 Semi-Space 为 `2×2 MiB` 并启用尺寸优先 GC 启发式，同时不设死硬 `--max-old-space-size` 以防导入超大规则/订阅时误触发渲染器 OOM）。
2. **桌面端零 `localStorage` 化（彻底消灭 `StorageService` 第 6 进程）**
   - **修改文件**：[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go)、[settings.go](file:///d:/do/singbox-gui/internal/app/settings.go)、[theme.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/stores/theme.svelte.ts)、[index.svelte.ts](file:///d:/do/singbox-gui/frontend/src/lib/i18n/index.svelte.ts)、[theme-init.js](file:///d:/do/singbox-gui/frontend/public/theme-init.js)。
   - **设计细节**：
     - 在 Go 静态资源 `Handler` 外包裹一层 15 行的轻量中间件拦截 `/theme-init.js` 请求：直接根据内存 `session` 当前的 `Theme` 与 `Language` 动态返回首屏初始化脚本（设置 `dataset.theme`、`lang` 与 `window.__FERRY_BOOT__ = { theme, language }`），满足严格 CSP `script-src 'self'` 且**零首帧闪烁**。
     - 与 `Settings.SetLanguage` 对齐，新增免停核即时持久化的 `Settings.SetTheme(ctx, theme)`（仅修改 `next.Settings.Theme`，遵守**铁律一**不触碰 `RunSpec`，并在 [roundtrip_property_test.go](file:///d:/do/singbox-gui/internal/app/roundtrip_property_test.go) 补充断言）。
     - 当检测到 `window.__FERRY_BOOT__` 存在（真实桌面端）时，`theme.svelte.ts` 与 `i18n` 完全不触碰 `window.localStorage`；纯浏览器演示与无头测试环境未注入 `__FERRY_BOOT__` 时保留原 `localStorage` 回退逻辑。结合 `StorageServiceOutOfProcess` 禁用，彻底消除 `storage.mojom.StorageService` 进程及其 LevelDB 读写。
3. **收敛 `WebviewUserDataPath` 至 `%LOCALAPPDATA%\Ferry\webview2`**
   - **修改文件**：[session_windows.go](file:///d:/do/singbox-gui/cmd/ferry/session_windows.go)、[main_windows.go](file:///d:/do/singbox-gui/cmd/ferry/main_windows.go)。
   - 将 `WindowsOptions.WebviewUserDataPath` 显式指定为 `filepath.Join(session.ConfigDir(), "webview2")`，告别默认的 `%APPDATA%\Ferry.exe` Roaming 漫游目录，确保 `FERRY_CONFIG_DIR` 隔离与便携干净。

---

### Phase 4：四态窗口生命周期与受控 WebView2 子进程树冷页裁剪（OS / `memctl` 层）

1. **补齐 `windowController` 四态追踪（聚焦 / 失焦 / 最小化 / 隐藏）**
   - **修改文件**：[window_windows.go](file:///d:/do/singbox-gui/cmd/ferry/window_windows.go)、[window_windows_test.go](file:///d:/do/singbox-gui/cmd/ferry/window_windows_test.go)。
   - **设计细节**：
     - 在 `newDesktopWindowController` 中挂载 Wails 窗口事件钩子：`WindowMinimise`、`WindowUnMinimise`、`WindowRestore`、`WindowFocus`、`WindowUnFocus` 与 `Windows.WebViewNavigationCompleted`。
     - 维护原子状态 `minimized`、`focused` 与最近失焦时间戳 `unfocusedSinceUnix`，供 `emitSnapshots` 与 `memctl` 无锁读取。
2. **纯 Go 零 CGO 的 WebView2 子进程树精准识别与状态驱动冷页回收**
   - **新增文件**：`internal/memctl/webview_windows.go`、`internal/memctl/webview_other.go`、`internal/memctl/webview_test.go`。
   - **设计细节**：
     - 通过 `golang.org/x/sys/windows` 的 `CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0)` 构建进程父子映射表，**严格只筛选当前 `Ferry.exe` (`os.Getpid()`) 派生子树下 `ExeFile == "msedgewebview2.exe"` 的后代进程**（绝不影响机器上其它软件如 `Widgets.exe`、`GameViewer.exe` 的 WebView2 进程）。
     - **严禁在用户前台聚焦高频交互期固定轮询强裁 WebView2**（避免软缺页抖动），仅在以下**三个确定性低敏窗口期**触发 `SetProcessWorkingSetSizeEx(-1, -1, 0)` 冷页归还：
       1. **首屏稳定后单次裁剪（`NavigationCompleted + 4s`）**：一次性驱逐 `--startup-read-main-dll` 预读的 `~200+ MiB` 启动初始化冷页，活跃热页保留在物理内存中，交互零卡顿。
       2. **前台失焦静置裁剪（连续 `Unfocused >= 60s` 时执行一次，此后失焦期间每 `5 min` 最多轻裁一次）**：精准命中「打开 Ferry 挂在桌面/副屏看状态」的核心场景，长期挂机不反弹。
       3. **任务栏最小化裁剪 + EcoQoS 效能模式（`WindowMinimise + 1.5s`）**：裁剪子进程树工作集，并对 WebView2 子进程启用 Windows `ProcessPowerThrottling`（`PROCESS_POWER_THROTTLING_EXECUTION_SPEED` EcoQoS），在 `WindowUnMinimise` / `WindowRestore` / `WindowFocus` 时立即恢复标准 QoS，保证秒级顺滑还原。

---

### Phase 5：自动化实机内存基准套件与全量回归门禁（Verification & CI Gates）

1. **新增实机 WebView2 内存基准测量脚本 `scripts/bench-webview-mem.ps1`**
   - 基于 `Ferry-devtools.exe`（CDP + `Win32_PerfFormattedData_PerfProc_Process` 精确采集 `Ferry.exe` 子树全部 `msedgewebview2.exe` 的 `WorkingSetPrivate`、`WorkingSet`、`PrivateBytes`、进程数与 V8 `JSHeapUsedSize`），自动化跑完 4 个标准工况并输出 Markdown 对比表：
     1. `T+6s` 冷启动前台概览页（内核运行 + 模拟活跃连接）
     2. `T+120s` 前台失焦静置挂机（验证零泄漏与冷页不反弹）
     3. 连接页 200 条连接实时刷新 `60s`（验证增量差量下 V8 堆平稳无锯齿暴涨）
     4. 任务栏最小化 `T+5s` 与还原响应检查
2. **单元与冒烟测试扩充**
   - Go 侧：补充 `internal/app` 按需遥测门禁/增量差量单测、`Settings.SetTheme` 往返不变性测试（[roundtrip_property_test.go](file:///d:/do/singbox-gui/internal/app/roundtrip_property_test.go)）、`windowController` 最小化/失焦状态机单测、`memctl` 子进程树过滤算法单测（验证绝不越界匹配非子孙 PID）。
   - 前端侧：补充 `Sparkline` Canvas 数据指纹纯函数单测、懒加载路由切换全页面冒烟验证。
   - 全量执行 `.\scripts\test.ps1`（`check-source.go`、`go vet`、默认标签 + `with_quic` 全量 Go 测试、`svelte-check`、前端单测、7 套无头浏览器冒烟测试及 GUI 零 `sing-box` 依赖断言）。

---

## 6. 实施结果与专机验收

| 项目 | 实施契约 |
| --- | --- |
| 窗口与采样 | 活跃概览聚焦每秒采样，可见失焦每两秒采样，重新聚焦立即刷新。最小化保留窗口，轻量模式关闭到托盘时销毁窗口。两种不可见状态都停止周期性界面遥测。 |
| 工作集与 EcoQoS | 仅沿本进程的连续 WebView2 父子链处理。使用已核对映像、父 PID 与创建时间的句柄，裁剪和恢复按窗口代次串行协调。 |
| 热页连接 | 文档租约和需求版本约束基线与增量。接收端确认安装后开始推送，以槽位和绝对计数更新活动连接，静止时确认一次归零。[API 契约](docs/plan/api.md) |
| 启动偏好 | 符合迁移条件时用旧用户数据目录与原来源读取偏好，一次持久化同时记录结果和迁移状态。后续启动使用新目录，保留原目录供恢复。 |
| 前端渲染 | 页面与重型弹窗按需加载，可重试。Canvas 监听显示密度与强制颜色，单个位图以 4 MiB 为预算。分组候选列表按视口挂载，隐藏成员声明参与保存。 |

在专用 Windows 会话使用同一 WebView2 版本、DPI、流量负载和采样时点，对优化前后两个构建分别运行 `scripts/bench-webview-mem.ps1 -Scenario All`。记录冷启动、失焦静置、200 连接、最小化与恢复以及托盘工况下的私有工作集、工作集、私有提交、进程数和可用的 JS 堆指标。上文的收益估算保留为对照目标。真实工作集降幅和恢复耗时以该实验为准。
