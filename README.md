# ToolHub SDK (`thdev`)

面向 ToolHub 平台的独立上位机工具开发 SDK 与脚手架 CLI，支持同时开发和一键云端发布：

- **Go + MyGo 桌面工具**（WebView2 HTML/JS 界面或原生 GPU UI）
- **纯前端 Web 工具**（单文件 `.html` 或多文件 Vite/JS 项目，运行在 ToolHub `127.0.0.1` W3C 安全上下文，原生支持 WebSerial / WebBluetooth）
- **免登录授权码发布**：在 ToolHub PC 端「设置 → 开发者模式」申请授权码并一键写入本机 CLI 配置，即可直接 `thdev publish` 发布到云端，无需接触存储密钥或签名私钥。

## 快速开始

### 1. 安装 `thdev` 脚手架

```powershell
go run github.com/aq99198/ToolHub-sdk/cmd/thdev@latest install
```

在已有项目根目录执行同一条命令即可更新 CLI 并同步开发 Skill。在项目外安装后，`thdev init` 会将 Skill 放入新项目。也可直接下载发行页的 CLI 并加入 `PATH`，首次运行 `thdev dev` 会为当前项目同步 Skill。

### 2. 获取开发者授权码（免登录）

1. 打开 PC 端 `ToolHub.exe` 并登录账号；
2. 点击左下角「工作台设置」→「开发者模式」→ 生成授权码；
3. 点击 **「一键配置到本机 CLI」**（自动写入 `%USERPROFILE%\.toolhub\credentials.json`）。

也可以手动配置或用于 CI/CD：

```powershell
thdev auth --gateway https://你的ToolHub域名 --token thdev_xxxxxxxxxxxxxxxx
thdev whoami
```

### 3. 创建、调试与发布工具

```powershell
# 新建 Go + MyGo 工具（或 --type web 创建纯前端工具）
thdev init --type go-web --id uart-sniffer --name "串口协议分析工具"
cd uart-sniffer
go mod tidy

# 本地调试
thdev dev

# 一键校验、编译并流式发布到云端
thdev publish
```

## 蓝牙广播 Service Data

普通扫描继续使用 `ble.NewClient()` 和 `Scan()`，返回原有的 `[]ble.Device`。只有 `ScanWithServiceData()` 才会额外读取广播 Service Data。Windows 上辅助监听启动失败或提前停止时，扩展扫描返回错误。

`ble.DeviceWithServiceData.ServiceData` 按小写完整 UUID 索引，值为去掉 UUID 后的原始字节。16 位和 32 位 UUID 会展开为标准的 128 位 UUID。同一轮扫描内按设备地址和 UUID 合并广播与扫描响应，同一 UUID 保留最后收到的值。

```go
client, err := ble.NewServiceDataClient()
if err != nil {
    return err
}
devices, err := client.ScanWithServiceData(ctx, 5*time.Second)
if err != nil {
    return err
}
for _, d := range devices {
    if data, ok := d.ServiceData["0000180f-0000-1000-8000-00805f9b34fb"]; ok {
        fmt.Printf("%s %x\n", d.Address, data)
    }
}
```

macOS 桥接的 `POST /api/ble-bridge/scan` 只在请求带有 `"include_service_data": true` 时才在每个设备上追加 `service_data`，例如 `{"service_data":{"0000180f-0000-1000-8000-00805f9b34fb":"AQI="}}`。JSON 用 Base64 编码，Go 调用方直接读取 `[]byte`。空对象表示本次没有数据，旧版桥接缺少该字段时 SDK 返回 `nil`。设备私有字段由业务工具解析。

## 常用命令一览

| 命令 | 说明 |
| :--- | :--- |
| `thdev skills sync` | 从 SDK 官方仓库同步开发 Skill 到当前项目的 `.agents/skills/toolhub-applet-dev/SKILL.md`，可用 `--dir` 指定项目 |
| `thdev init` | 交互式或按参数初始化新项目模板（`go-web` / `go-native` / `web`） |
| `thdev auth` | 绑定、查看或清除本机开发者授权码 |
| `thdev whoami` | 查看当前授权码对应的开发者身份与平台发布策略 |
| `thdev list` | 查看名下可维护的云端工具与当前版本 |
| `thdev dev` | 本地调试（Go 支持 `-web` 浏览器调试或 `--desktop` 桌面窗口；Web 启动 `127.0.0.1` 安全上下文服务） |
| `thdev sdk upgrade` | 把现有 Go 小程序升级到当前 CLI 对应的 SDK 发行版本，并在编译验证后更新依赖 |
| `thdev check` | 校验 `toolhub.json` 合法性与云端版本号递增 |
| `thdev build` | 编译并打包产物（Go 自动注入 Windows PE VersionInfo + `-version` + `.exe.gz`） |
| `thdev package` | 校验现成的文件，按清单组装 ZIP 并生成发布清单 |
| `thdev publish` | 一键构建并以零内存三步流式上传至云端网关 |

项目的 Skill 在安装或更新 CLI、初始化项目、运行 `dev` 和升级 Go SDK 时同步。已有内容发生变化时，原文件备份在同目录；离线时沿用项目现有内容，新项目使用 CLI 随附的副本。可提交该文件，让团队克隆后直接使用。Web 发行包自动排除项目的 `.agents` 目录。

## 升级已有 Go 小程序的 SDK

安装新版发行 `thdev` 后，在项目运行 `thdev dev` 即可检查并升级旧 SDK。脚手架先用候选版本编译程序，成功后更新项目的 `go.mod` 和 `go.sum`。SDK 的本地 `replace` 和工作区覆盖继续由项目维护。

从 v0.3.0 起，Go 项目执行 `thdev init` 或 `thdev dev` 会按开发机系统和架构准备本版 CLI 配套的 Core。从 v0.3.1 起，首次下载复用 ToolHub 已配置的开发者授权，可用 `--profile <名称>` 选择配置档。CLI 校验 ZIP 和可执行文件的 SHA256 后写入用户缓存。再次开发会复核并复用缓存。ToolHub 已提供 Core 时，`dev` 复用当前会话。仅调试原生环境可执行 `thdev dev --no-core`。

已有项目继续使用 `serialport.List`、`serialport.Open` 和原有 Port 方法。调试时由 thdev 提供 Core，单飞时 SDK 自动发现程序同目录的 Core。Core 1.1 增加 DTR、RTS、模式、缓冲区与 modem 状态控制；旧工作台提供的 Core 1.0 支持基本收发。

可用 `thdev sdk upgrade` 单独执行升级。需要指定版本时使用 `thdev sdk upgrade --version <确切版本>`。本地编译的 CLI 可以通过 `-ldflags "-X main.sdkReleaseVersion=<确切版本>"` 绑定对应的 SDK 发行版。`thdev dev --no-sdk-upgrade` 本次使用项目现有依赖。发布前提交验证通过的依赖文件，构建和打包按项目锁定版本执行。

## 从成品组包与发布

开发者可以在本机或自选构建环境生成程序与依赖，再用同一个 `thdev package` 命令组包。项目用 `toolhub.json` 提供工具信息、版本和支持的平台，打包清单独立填写目标平台、入口和文件。清单中的源路径相对于项目目录。

```json
{
  "platform": "windows/amd64",
  "entry": "example.exe",
  "core_lock": "release/windows-core.json",
  "files": [
    { "source": "dist/example.exe" }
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

`target` 可指定包内路径，默认采用源文件名或 ZIP 项文件名。`sha256` 可直接填写摘要，也可用 `sha256_file` 指向包含 `sha256` 字段的 JSON。指定 `zip_entry` 时必须提供摘要，CLI 会先校验 ZIP 再提取指定文件。

```powershell
thdev package --config release/windows-amd64.json
thdev publish --dir dist/example-1.0.0-windows-amd64
```

输出目录包含成品 ZIP、SHA256 校验值和可直接用于发布的 `generic` 清单。组包不运行编译器，发布直接使用目录中的 ZIP。

## Windows 单飞整包更新

在 Windows AMD64 单飞小程序中实现 `applet.LocalBundleUpdateGuard`，SDK 会通过 `/_framework/info` 返回 `local_bundle_update: true`。界面可调用 `POST /_framework/update/local-bundle` 打开系统文件选择器。用户选择本地 ZIP 并确认版本后，SDK 等待应用退出并释放随包启动的 Core，再替换文件和重启。工位类工具应在 guard 中阻止运行中的任务并暂停新任务启动，直到更新完成或取消。由 ToolHub 托管 Core 的实例继续由工作台管理更新。

按 `thdev package` 的 Windows 单飞配方生成 ZIP 和相邻的 `.zip.sha256`，在 `files` 中同时包含根目录 `toolhub.json` 和应用入口。Core 使用包内的 `toolhub-core.exe` 和 `windows-core.json`，更新仅替换这三类安装文件，原有数据目录保持使用。针对旧单飞版，可以在应用退出后使用 `thdev update-local --package <ZIP> --exe <已安装EXE> --start`。

## 宿主开放平台 API（`hostapi`）

`github.com/aq99198/ToolHub-sdk/hostapi` 为 Go 小程序提供对标 uTools 的全套桌面宿主能力，并已自动挂载在 `applet.Context.Host` 上。由 ToolHub 启动时自动通过进程安全令牌（`TOOLHUB_HOST_URL` / `TOOLHUB_HOST_TOKEN`）调用宿主；脱离 ToolHub 独立单飞或 `thdev dev` 调试时自动安全降级为本机实现（KV 数据落盘至 `DataDir/host_db.json`）：

- **环境与身份**：`ctx.Host.Info(ctx)`、`ctx.Host.User(ctx)`、`ctx.Host.SSO.Exchange(ctx, opts)`
- **通知与剪贴板**：`ctx.Host.Notify(ctx, ...)`、`ctx.Host.Clipboard.ReadText / WriteText / ReadImage / WriteImage`
- **隔离 KV 存储**：`ctx.Host.DB.Put / Get / Delete / List`（按 `app_id` 严格隔离，支持前缀检索与版本号）
- **原生对话框与 Shell**：`ctx.Host.Dialog.Open / Save / Message`、`ctx.Host.Shell.OpenURL / OpenPath / ShowInFolder / Trash`
- **窗口与跨工具协同**：`ctx.Host.Window.ShowHost / HideHost / ToggleQuick`、`ctx.Host.Apps.List / Open`
- **实时事件流**：`ctx.Host.Subscribe(ctx)`（SSE 实时接收主题切换、账号变更等事件）

Web 前端页面引入 `<script src="/_framework/toolhub.js"></script>` 即可直接通过 `window.toolhub` 调用以上全部能力。
