# AIXIM 配置工具

在自己的电脑上给 Codex 或 Claude Code 配置 AIXIM。选好客户端后，工具会先显示它找到的配置文件完整路径和识别依据。确认位置后再输入 AIXIM API Key 和选择默认模型。界面使用系统的 WebKit 或 WebView2。

## 开始使用

1. 在 [AIXIM 密钥页](https://console.aixim.cc/keys) 创建或复制打算使用的密钥。Codex 选择支持 OpenAI 文本协议的分组，Claude Code 选择 Anthropic 文本分组。
2. 解压对应系统的安装包。macOS 13 或更新版本打开 **AIXIM Setup.app**，Windows 10/11 x64 打开 **AIXIM-Setup.exe**。如果电脑上还没安装目标客户端，选择它并点击 **打开官方下载页**，安装后点 **重新检测**。
3. 选好客户端，核对工具显示的配置文件路径。只有一个可信位置时可以直接继续。有多个位置时，选客户端实际读取的那一个。位置找不到时，可重新检测、用系统文件夹选择器，或粘贴完整配置文件路径。
4. 确认位置后，粘贴 API Key，点 **检查可用模型**，选中默认模型，再点 **应用配置**。检查只读目录，没有模型生成费。应用完成后，核对工具显示的实际写入位置。
5. 如果工具可以按该位置启动客户端，点 **打开客户端**。如果提示在特定环境启动，请在使用该配置文件的环境中重开客户端并新建会话。普通使用按密钥所属分组计费。要撤销切换，重新打开工具，选择同一个客户端及配置位置。若看到 **上次已配置的位置**，核对其完整路径后再选用，最后点 **恢复上次配置**。

工具以当前用户的权限运行。macOS 发行包使用本地签名，Windows 发行包未签名，系统可能提示验证发布者。下载来源和文件摘要可用随包的 SHA256SUMS 核对。

## 两种配置

| 客户端 | 工具写入的位置 | 客户端的服务地址 | 实际请求路径 |
| --- | --- | --- | --- |
| Codex 桌面版和 CLI | 工具确认的 `config.toml`。默认 `~/.codex/config.toml`，显式的 `CODEX_HOME` 指向已存在的目录 | https://api.aixim.cc/v1，使用 Responses 协议 | /v1/responses |
| Claude Code CLI | 工具确认的 `settings.json`。默认 `~/.claude/settings.json`，可由 `CLAUDE_CONFIG_DIR` 指定配置目录 | https://api.aixim.cc，使用 Messages 协议 | /v1/messages |

如果配置目录通过符号链接指向其他位置，核对工具显示的逻辑路径和实际路径。遇到配置文件本身是符号链接时，工具会提示手动处理或重新选择，避免误写。默认位置或手动选定的位置可用于首次配置。

Codex 使用独立的 AIXIM provider 和 provider 级凭据命令。Claude Code 使用 apiKeyHelper，模型及默认模型别名随选择一起切换。工具保留原有登录，备份会改动的设置，在当前用户的客户端配置目录下用 **.aixim-setup** 存放凭据和恢复记录。macOS 使用当前账户专属文件权限，Windows 使用账户 ACL。工具关闭后，客户端仍可读取凭据。恢复时保留后来修改的其他设置。若被接管的同一字段已被手动改动，工具会指出对应字段，交由用户处理。应用配置时原文件可能会重新排版。

从 Finder 或 Windows 桌面启动工具时，工具可能收不到终端里临时设置的配置变量，也可能找不到只在该终端可用的客户端。此时仍可确认已有配置文件或选定目录后应用，再从平时的终端启动客户端。Windows 版配置原生 Windows 客户端。WSL 和远程主机使用自己的配置文件，可在各自的运行环境中按[手动配置指南](https://docx.aixim.cc/codex-desktop)处理。客户端启动参数、项目配置和受管策略也可能覆盖模型或网关。若新会话仍显示别的服务，先按工具提示核对生效配置和已提示的覆盖项。

## 可选模型从哪里来

点击检查后，工具只将密钥发送给 api.aixim.cc，读取该 Key 的分组和模型目录，并与匿名公开的 AIXIM 模型广场逐项核对。只有同时出现在两者中的兼容文本模型才可选择。图片、按次工具及内部自动审查模型会被过滤。首版支持可与公开目录匹配的 OpenAI 和 Anthropic 分组。专属分组、其他平台或跨协议分组请在密钥页查看相应接入说明。

打开官方安装页和启动客户端都由用户点击触发。窗口关闭后本机监听结束。示例与自动化检查使用合成密钥。

## 从源码构建

依赖 Go 1.23 或更新版本。macOS 构建需要 Xcode Command Line Tools，Windows 桌面窗口需要 Microsoft Edge WebView2 Runtime。

```sh
go test ./...
go build -o AIXIM-Setup .
```

在 macOS 上构建两个平台的发行 ZIP 和源码包：

```sh
bash scripts/build.sh
```

Windows 也可自行生成 GUI 可执行文件：

```powershell
go build -trimpath -ldflags="-H windowsgui" -o AIXIM-Setup.exe .
```

构建脚本默认输出到 dist，也可传一个输出目录。macOS 包含 Apple Silicon 和 Intel 两种架构。项目使用 MIT 许可证，依赖许可在 third_party 目录内。
