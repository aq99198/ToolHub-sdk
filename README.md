# ToolHub SDK (`thdev`)

面向 ToolHub 平台的独立上位机工具开发 SDK 与脚手架 CLI，支持同时开发和一键云端发布：

- **Go + MyGo 桌面工具**（WebView2 HTML/JS 界面或原生 GPU UI）
- **纯前端 Web 工具**（单文件 `.html` 或多文件 Vite/JS 项目，运行在 ToolHub `127.0.0.1` W3C 安全上下文，原生支持 WebSerial / WebBluetooth）
- **免登录授权码发布**：在 ToolHub PC 端「设置 → 开发者模式」申请授权码并一键写入本机 CLI 配置，即可直接 `thdev publish` 发布到云端，无需接触存储密钥或签名私钥。

## 快速开始

### 1. 安装 `thdev` 脚手架

```powershell
go install github.com/aq99198/ToolHub-sdk/cmd/thdev@latest
```

或者直接从 ToolHub 工作台下载预编译好的 `thdev.exe` 并加入 `PATH`。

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

## 常用命令一览

| 命令 | 说明 |
| :--- | :--- |
| `thdev init` | 交互式或按参数初始化新项目模板（`go-web` / `go-native` / `web`） |
| `thdev auth` | 绑定、查看或清除本机开发者授权码 |
| `thdev whoami` | 查看当前授权码对应的开发者身份与平台发布策略 |
| `thdev list` | 查看名下可维护的云端工具与当前版本 |
| `thdev dev` | 本地调试（Go 支持 `-web` 浏览器调试或 `--desktop` 桌面窗口；Web 启动 `127.0.0.1` 安全上下文服务） |
| `thdev check` | 校验 `toolhub.json` 合法性与云端版本号递增 |
| `thdev build` | 编译并打包产物（Go 自动注入 Windows PE VersionInfo + `-version` + `.exe.gz`） |
| `thdev publish` | 一键构建并以零内存三步流式上传至云端网关 |
