# Changelog

## v0.1.0

首个公开发布版本。Forkdesk 是基于 Keel 的本地工作区桌面应用：左侧文件树、中间预览/编辑器、右侧 ACP 会话与终端，通过 Agent Client Protocol 连接本地 AI 编码 Agent，数据全部留在本机。

### 功能

- 文件树：Windows 原生目录变更通知，支持折叠与快速打开，空闲无轮询
- 预览与编辑器：Markdown / 纯文本预览，多标签编辑、语法高亮、保存与关闭
- 终端：Windows ConPTY，支持 CMD / Windows PowerShell / PowerShell 7 / Git Bash；全屏 TUI（Helix 等）、中文 I/O、退格、Enter、窗口缩放重绘、Ctrl+C 恢复
- ACP 会话：多标签、会话恢复、上下文用量、工具审批，页签双击重命名（重命名后锁定标题），可导出当前会话为 Markdown
- 提问：支持 ACP `elicitation/create` 表单（OpenCode 的 question 工具）
- 多 Agent：内置 OpenCode，可自行添加任何 ACP server
- 工作区：启动显示欢迎页，不自动恢复最近工作区；工具栏可打开/切换/关闭工作区，打开对话框支持路径输入、浏览与最近列表
- 布局：三栏可停靠，面板显隐与尺寸按工作区保存
- 界面缩放：文字与主要组件尺寸统一跟随 `text_scale`

### 构建

- Windows：`build.bat`（同时构建 `Forkdesk.exe` 与终端辅助程序 `forkdesk-pty.exe`）
- macOS / Linux：`CGO_ENABLED=0 go build -trimpath -o Forkdesk .`（终端与原生目录通知在非 Windows 下不可用）
