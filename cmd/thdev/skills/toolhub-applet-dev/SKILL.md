---
name: toolhub-applet-dev
description: 使用 ToolHub SDK（github.com/aq99198/ToolHub-sdk）开发、调试、编译、按清单组包和发布 ToolHub 上位机小程序（Go+MyGo 桌面工具或本地 Web 工具）。当用户需要新建小程序、接入串口或 BLE、配置 toolhub.json，或用 thdev 打包已编译成品和发布时使用。
---

# ToolHub 小程序开发规范（硬件版 uTools）

ToolHub 采用「统一主程序赋能 + 轻量化小程序」架构：
- **主程序负责**：登录鉴权、RBAC 分级权限、多端下载门户、自动差分热更新、以及 macOS 原生蓝牙硬件桥接（`TOOLHUB_BLE_BRIDGE`）。
- **小程序负责**：实现业务流程，使用 SDK 提供的统一硬件接口。是否提供 Windows、macOS 和 Linux 版本，由业务需求和各平台实际验证结果决定。

## 1. 快速工作流（thdev CLI）

在项目根目录执行以下命令安装或更新脚手架，并同步项目开发 Skill。

```sh
go run github.com/aq99198/ToolHub-sdk/cmd/thdev@latest install
```

从 v0.3.3 起，`thdev init` 会写入 `.agents/skills/toolhub-applet-dev/SKILL.md`。已有项目运行 `thdev dev` 或 `thdev sdk upgrade` 时也会同步。单独刷新可运行 `thdev skills sync`。

```bash
# 1. 在 ToolHub 客户端开发者模式配置本机 CLI，发布前检查身份
thdev whoami

# 2. 创建一个 Windows 小程序，按需求声明目标平台
thdev init --type go-web --id my-uart-tool --name "串口调试助手" --platforms windows/amd64

# 3. 本地开发调试
cd my-uart-tool
thdev dev

# 4. 发版前体检与目标平台编译
thdev check
thdev build

# 5. 一键全端编译、规则校验并流式发布上线
thdev publish
```

### 分开编译、组包和发布

可从 [thdev 发行页](https://github.com/aq99198/ToolHub-sdk/releases/latest) 下载开发机对应的 CLI。

小程序按需声明目标平台，并自行决定本机编译或 CI。Windows 工具可在本机编译，macOS 工具可用自己的 Mac 或项目自行配置的 GitHub Actions。成品组包使用支持 `thdev package` 的 SDK CLI，可运行 `thdev package --help` 确认。

采用 Core 的项目在开发时使用与开发机系统和架构匹配的运行时。从 SDK v0.3.0 开始，Go 项目运行 thdev init 或 dev 时会下载与本机匹配的 Core，校验 ZIP 与可执行文件后复用缓存。thdev v0.3.1 起首次下载使用现有 ToolHub 开发者授权，可用 --profile 选择已保存的配置。已有 serialport 调用在 SDK 升级后自动走 Core。交付时为每个目标系统和架构匹配 App 产物与锁定的 Core。

迁移老工具时，先梳理原生 Windows 接口和厂商库。新版 thdev 可升级 SDK 依赖并验证编译，原生调用的适配由工具项目完成。Core 已覆盖的串口、蓝牙或 USB 能力走 SDK 的 Core 接口。专用设备或尚未覆盖的硬件能力可以保留原生适配。只发行 Windows 版时只声明 Windows，扩展到其他平台前分别验证驱动、权限与实机收发。

把下面的示例保存为 `release/windows-amd64.json`。`platform` 必须在 `toolhub.json` 中声明，源路径相对于项目根目录。

```json
{
  "platform": "windows/amd64",
  "entry": "my-uart-tool.exe",
  "core_lock": "release/windows-core.json",
  "files": [
    { "source": "dist/my-uart-tool.exe" }
  ]
}
```

从 thdev v0.3.2 起，`core_lock` 指向项目内的锁文件。下面是 `release/windows-core.json` 的实际示例。

```json
{
  "tag": "core-v1.1.0",
  "platform": "windows/amd64",
  "sha256": "9de57eebd407d919cc656d75cf73543fab563e57d72ed4c54d42e17ac922f2e5",
  "binary_sha256": "891756777178a970649b6de20296c6b825b92b534b5283bb3ef756cce0bff375"
}
```

打包时按目标平台和标签复核缓存。缺失或损坏时，CLI 使用现有 ToolHub 开发者授权下载，先校验 ZIP 的 `sha256`，再校验可执行文件的 `binary_sha256`。可用 `--profile <名称>` 选择授权。Core 随应用入口放在同一目录，锁文件随包保留。

`sha256_file` 指向包含 `sha256` 字段的 JSON，也可直接填写 `sha256`。提取 ZIP 文件时先校验摘要。`target` 可指定包内路径。版本从 `toolhub.json` 读取，示例版本为 `1.0.0`。

```bash
thdev package --config release/windows-amd64.json
thdev publish --dir dist/my-uart-tool-1.0.0-windows-amd64
```

组包生成 ZIP、SHA256 和 `generic` 发布清单。上传使用同一份成品 ZIP，发布凭证在上传端通过 CLI 配置。

## 2. `toolhub.json` 规范与硬性规则

```json
{
  "schema": 1,
  "type": "go-web",
  "id": "my-uart-tool",
  "name": "串口调试助手",
  "version": "1.0.0",
  "category": "日志调试",
  "tags": ["串口", "跨平台"],
  "summary": "一句话说明工具用途",
  "visibility": "restricted",
  "platforms": ["windows/amd64", "darwin/arm64", "darwin/amd64", "linux/amd64"]
}
```

- **合法 `platforms`**：`windows/amd64`、`darwin/arm64`、`darwin/amd64`、`linux/amd64`、`any`（`type: "web"` 或 `type: "deskapp"` 须声明为 `["any"]`）。
- **密级 `visibility`**：`restricted`（默认受控）、`confidential`（高密级，默认拦截研发全员，含 `高密级` 标签会自动升密）、`public`（公开，非管理员需加 `--review` 审批）。

## 3. 统一串口 API（零 CGO 跨三端）

**严禁直接导入 `go.bug.st/serial/enumerator`**，一律使用 `github.com/aq99198/ToolHub-sdk/serialport`：

```go
ports, err := serialport.List()
if err != nil { return err }
if len(ports) > 0 && serialport.IsValidPortName(ports[0].Name) {
    port, err := serialport.Open(ports[0].Name, &serialport.Mode{BaudRate: 115200})
    if err != nil { return err }
    defer port.Close()
    _, _ = port.Write([]byte("AT\r\n"))
}
```

## 4. 统一蓝牙 API（零 CGO 跨三端）

**严禁在业务代码里直接导入 `tinygo.org/x/bluetooth`**，一律使用 `github.com/aq99198/ToolHub-sdk/ble`（Windows/Linux 自动直连系统蓝牙，macOS 自动走 ToolHub 主程序内置 BLE 桥接）：

```go
cli, err := ble.NewClient()
if err != nil { return err }
devices, err := cli.Scan(ctx, 4*time.Second)
sess, err := cli.Connect(ctx, devices[0].Address)
defer sess.Disconnect()
_ = sess.Subscribe(ctx, svcUUID, charUUID)
go func() {
    for ev := range sess.Events() {
        if ev.Type == "notify" { fmt.Printf("%x\n", ev.Data()) }
    }
}()
_, err = sess.Write(ctx, svcUUID, charUUID, []byte(`{"c":"ping"}`), false)
```

### 本地 HTTP/SSE BLE 桥接协议（支持 Python / Node / Rust 等任意语言）
macOS 下主程序自动注入环境变量 `TOOLHUB_BLE_BRIDGE` 与 `TOOLHUB_BLE_TOKEN`（请求头 `X-ToolHub-BLE-Token`）：
- `POST /api/ble-bridge/scan`：`{"duration_ms": 4000}`
- `POST /api/ble-bridge/connect`：`{"address": "..."}` -> `{"session_id": "..."}`
- `POST /api/ble-bridge/discover`：`{"session_id": "...", "service_uuids": []}`
- `POST /api/ble-bridge/subscribe`：`{"session_id": "...", "service_uuid": "...", "characteristic_uuid": "..."}`
- `POST /api/ble-bridge/read`：`{"session_id": "...", "service_uuid": "...", "characteristic_uuid": "...", "max_bytes": 512}`
- `POST /api/ble-bridge/write`：`{"session_id": "...", "service_uuid": "...", "characteristic_uuid": "...", "data_base64": "...", "without_response": false}`
- `POST /api/ble-bridge/disconnect`：`{"session_id": "..."}`
- `GET  /api/ble-bridge/events?session_id=...&token=...`：SSE 实时推送 `notify` 与 `disconnected` 事件

## 5. 内置纯原生桌面框架（`deskui` · 开箱即用）

从 `v0.5.0` 起，`go-native` 工具可直接导入 `github.com/aq99198/ToolHub-sdk/deskui`（无需复制 `ui_kit.go` 或手写样式）：
- **主题与配色**：`p := deskui.ApplyTheme(c, dark, deskui.PresetBlue)`（可选 `PresetBlue` / `PresetTeal` / `PresetEmerald` / `PresetAmber`，自动适配浅色丝绸 / 深色曜石双主题）。
- **整套桌面外壳**：`deskui.Shell(c, p, deskui.ShellConfig{...}, content)`（52px 顶栏 + `StatusPill` + `CircleIconBtn` 主题钮 + 212px 左侧分组导航栏 + 底部 `InfoCard`）。
- **常用组件**：`PageTitle`、`Card`、`FileTile`、`KPICard`（`tnum` 等宽数字）、`Badge`、`DotBadge`、`EmptyState`、`InspectorStrip`、`Banner`、`SettingRow`、`StatusBar` 及 18 枚矢量图标（`IconTable` / `IconHome` / `IconHistory` / `IconSettings` / `IconShield` 等）。
- `thdev init --type go-native` 默认即生成基于 `deskui.Shell` 的可运行多页面框架，默认启用一体化隐藏标题栏（`TitleBarHiddenInset`）。

## 6. 极轻原生形态（`deskapp` · 几 KB 跨四端）

当工具无需直连串口/蓝牙等系统级 CGO 硬件外设时，优先使用 `type: "deskapp"`（`platforms: ["any"]`）：仅含 `app.json` + 可选 `main.js`，直接复用 AgentHub 宿主内置的 Go+MyGo+`deskui` GPU 引擎（零浏览器、零 WebView、零黑框弹窗；下载安装时直接拉取几 KB 整包秒换）。

- **支持节点**：`page_title`、`banner`、`card`、`scroll`、`row`、`column`、`kpi`、`file_tile`、`text_input`、`search_field`、`segmented`、`progress`、`button`、`primary_button`、`copy_button`、`text`、`badge`、`dot_badge`、`divider`、`spacer`、`empty`、`inspector`、`setting_row`、`theme_controls`、`table`。
- **内置 `host.*` 沙盒 API**：`pickFile`/`pickFiles`/`pickDir`/`saveFile`、`readSheet`/`diffTables`/`saveCSV`/`saveText`/`readTextFile`、`clipboardRead`/`clipboardWrite`、`kvGet`/`kvSet`/`kvDelete`、`sha256`/`base64Encode`/`base64Decode`/`now`/`baseName`、`hasPermission(perm)`、`call(source, action, args)`。
- **精确 `app.json.permissions` 声明集合**（未声明一律拦截，首次调用弹窗由用户授权）：
  - `fs:scoped_dir`（配合 `host.pickDir()` 在用户授权目录内读写）
  - `connector:sheets.read`、`connector:sheets.write`（`sheets.inspect_workbook` 属 `read`）
  - `connector:mail.read`、`connector:mail.write`
  - `connector:feishu.read`、`connector:feishu.write`
  - `web:https://域名/*`（仅 HTTPS、严格域名与路径段边界、自动 SSRF 防护）
  - `connector:mcp.<slug>`（或 `connector:mcp.*`；**仅支持已同步且启用的本地 `stdio` MCP**，不支持 `http`/`sse` 或仅本机未同步 MCP）
- **后台无窗口定时任务（`schedule_actions`）**：
  - 在 `app.json` 声明 `[{ "action": "...", "label": "...", "desc": "...", "default_cron": "@daily 09:00" }]`。
  - 支持 `@every <dur>`（≥1m）、`@hourly`、`@daily HH:MM` 或 5 段 cron；**须先在桌面窗口打开工具点击「始终允许」授权**，否则后台调度会返回 `PERMISSION_REQUIRED`。
  - 可用 `thdev dev --fresh --blocked-perms fs:*` 回归首次授权弹窗与团队禁用策略。
