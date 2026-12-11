# Forkdesk

一个基于 [Keel](https://github.com/dyike/keel) 的本地工作区桌面应用：左侧文件树、中间预览/编辑器、右侧 ACP 会话与终端。通过 [Agent Client Protocol](https://agentclientprotocol.com/) 连接多个 AI 编码 Agent，所有数据都留在本地。

## 功能

- 文件树：原生目录变更通知（Windows），支持折叠与快速打开；空闲时无轮询
- 预览：Markdown / 纯文本预览，可一键送入编辑器
- 编辑器：多标签、语法高亮、保存与关闭
- 终端：Windows ConPTY，支持 CMD / Windows PowerShell / PowerShell 7 / Git Bash
- 会话：多标签 ACP 会话，支持会话恢复、上下文用量显示、工具审批；页签双击重命名（重命名后不再被自动标题覆盖），可导出当前会话为 Markdown
- 多 Agent：内置 OpenCode（三平台统一命令名），可自行添加任何 ACP server
- 提问：支持 ACP `elicitation/create` 表单（OpenCode 的 question 工具）
- 工作区：启动时不自动打开任何工作区（包括最近工作区），始终显示欢迎页；工具栏可打开/切换工作区、关闭工作区回到欢迎页；打开对话框支持路径输入、浏览按钮和最近工作区列表
- 布局：三栏可停靠，面板显隐与尺寸按工作区保存

## 构建与运行

需要 Go 1.26.1+；Keel 在 Windows / macOS / Linux 桌面端均无需 cgo。

Windows：

```bat
build.bat
```

脚本会在 `PATH` 中查找 `go`，先执行 `go vet ./...` 与 `go test ./...`，再构建 `Forkdesk.exe` 并直接运行。也可手动构建：

```sh
go build -trimpath -ldflags "-H=windowsgui -s -w" -o Forkdesk.exe .
go build -trimpath -ldflags "-s -w" -o forkdesk-pty.exe ./cmd/forkdesk-pty
```

Windows 终端需要一个**控制台子系统**的辅助程序 `forkdesk-pty.exe`（与 `Forkdesk.exe` 同目录）：ConPTY 给子进程的管道句柄上 `GetConsoleMode` 会失败，Helix 等全屏 TUI 因此拒绝进入 raw mode 而不渲染。该辅助程序用真实的 `CONIN$` 替换 stdin，stdout/stderr 保持 ConPTY 管道，从而既能通过 TTY 检测又能把 VT 送回宿主。由于 ConPTY 的输入管道数据不会进入 `CONIN$` 的字符输入流，辅助程序还会从继承的 stdin 管道读取字节，转换成 `KEY_EVENT` 经 `WriteConsoleInput` 注入控制台输入队列——这样 `ls`、`echo` 以及 TUI 的按键都能正常工作。Git Bash 等 msys 运行时无法读取 `CONIN$`，辅助程序会让它们直接使用继承的 ConPTY 管道作为 stdin。GUI 子系统的 `Forkdesk.exe` 无法打开 `CONIN$`，所以这个辅助程序必须是独立 exe。`build.bat` 会同时构建两者。

macOS / Linux（不要带 Windows 专属的 `-H=windowsgui`）：

```sh
CGO_ENABLED=0 go build -trimpath -o Forkdesk .
```

注意：终端使用 Windows ConPTY，文件树使用 Windows 原生目录通知；非 Windows 构建可运行，但这两项功能不可用。

命令行参数：

```text
-version          输出版本并退出
-workspace DIR    指定工作区（不指定则显示欢迎页，不自动恢复最近工作区）
-agent CMD        选择或追加一个 ACP agent 命令（默认 opencode acp）
-shell CMD        终端 shell（默认系统 shell：Windows 为 cmd.exe，Unix 为 $SHELL 或 /bin/sh；Windows 可配 cmd.exe / powershell.exe -NoLogo / pwsh.exe -NoLogo / bash.exe -i）
-dark             使用暗色主题
-smoke            3 秒后自动关闭，用于冒烟测试
```

## 配置

配置文件位于系统用户配置目录下的 `Forkdesk\`：

- Windows：`%APPDATA%\Forkdesk\`
- macOS：`~/Library/Application Support/Forkdesk/`
- Linux：`$XDG_CONFIG_HOME/Forkdesk/`（未设置时为 `~/.config/Forkdesk/`）

- `config.json`：通用设置（`text_scale` 同时缩放文字和主要组件尺寸，如按钮、页签、树行高、面板边距；还有边框颜色、shell、`acp_servers`）
- `workspace.json`：最近工作区及 `workspaces/` 下各工作区定制文件的映射
- `workspaces/*.json`：每个工作区的布局、标签页、会话等状态

`config.json` 示例：

```json
{
  "text_scale": 1.0,
  "shell": "/bin/sh",
  "acp_servers": [
    { "name": "OpenCode", "command": "opencode", "args": ["acp"] }
  ]
}
```

三个操作系统统一使用 `opencode`（Windows 通过 PATHEXT 解析 `.exe`）。默认 shell 为系统 shell：Windows 是 `cmd.exe`，macOS / Linux 取 `$SHELL`，未设置时用 `/bin/sh`。Windows 下 `shell` 可配置为以下常用值（也可写任意命令）：

| 值 | 说明 |
| --- | --- |
| `cmd.exe` | CMD（默认） |
| `powershell.exe -NoLogo` | Windows PowerShell |
| `pwsh.exe -NoLogo` | PowerShell 7 |
| `bash.exe -i` | Git Bash（msys，终端会自动用管道 stdin） |

注意：在 CMD 里再敲 `bash` 进入 Git Bash 不受支持（msys 无法读取 `CONIN$`）；请直接把 `shell` 配成 `bash.exe -i`。不需要配置外部编辑器；文件仍可在内置编辑标签页中打开。工作区打开时，工具栏的齿轮按钮会在内置编辑器中打开该配置文件。

## ACP

ACP 客户端实现在 `internal/acp`，覆盖 `initialize`、`session/new`、`session/load`、`session/prompt`、`session/cancel`、`session/set_config_option`，并处理 `session/update`、`session/request_permission`、`usage_update`、`elicitation/create`（表单模式，用于 Agent 向用户提问）以及 `fs/read_text_file` / `fs/write_text_file`。

Agent 在下拉框中选择时才惰性启动；模型、模式、思考等级等选项来自协议的 `configOptions`。

## 许可证

本项目使用 [MIT](LICENSE)。`keel-fork` 是 Keel 的本地 fork，保留其上游许可证。
