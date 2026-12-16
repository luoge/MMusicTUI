# MMusicTUI
![Go](https://img.shields.io/github/go-mod/go-version/luoge/MMusicTUI)
[![Linux](https://github.com/luoge/MMusicTUI/actions/workflows/linux.yml/badge.svg)](https://github.com/luoge/MMusicTUI/actions/workflows/linux.yml)
[![Windows](https://github.com/luoge/MMusicTUI/actions/workflows/windows.yml/badge.svg)](https://github.com/luoge/MMusicTUI/actions/workflows/windows.yml)

**中文** · [English Version](README.md)

基于 [Bubble Tea](https://github.com/charmbracelet/bubbletea) 的终端音乐播放器，支持 QQ 音乐、酷我音乐与本地音乐库。

## 功能

- **三个音乐源**：QQ 音乐（微信扫码登录）、酷我音乐（免登录）、本地音乐（扫描目录）
- **播放**：外部 mpv 进程，纯音频无窗口，通过 JSON IPC 控制（Unix socket，Windows 用命名管道）
- **歌词**：自动匹配 + `C` 键手动搜索；已播放/当前行/未播放三态着色，随进度滚动
- **封面**：ANSI 真彩色半块渲染（不依赖图片协议），本地曲目支持内嵌封面与酷我兜底
- **音质标识**：歌名右侧统一显示 `SQ`（无损）/ `HQ`（高码率）/ 不显示（普通）三档
- **波形**：播放头附近的实时示波器，按 25fps 包络滚动
- **队列**：按平台隔离并持久化，支持排序、删除、随机播放
- **本地库**：递归扫描目录，读取 ID3/FLAC/M4A/OGG 标签，文件名兜底

## 平台支持

| 平台 | 状态 | 说明 |
| --- | --- | --- |
| macOS | 支持 | 开发与日常使用平台 |
| Linux | 支持（CI 验证） | 通过 `ubuntu-latest` 工作流；未在真机上实际播放 |
| Windows | 支持（CI 验证） | 命名管道代替 Unix socket；通过 `windows-latest` 工作流；未在真机上实际播放 |

Windows 上建议使用 Windows Terminal，而不是旧版控制台宿主。

## 验证状态

Windows 与 Linux **通过的是 CI，不是本机实测**。

| 平台 | CI | 真机 |
| --- | --- | --- |
| macOS | — | ✅ 开发并日常使用 |
| Linux | ✅ `ubuntu-latest`：构建、vet、全部测试 | ❌ 未运行 |
| Windows | ✅ `windows-latest`：构建、vet、全部测试，真实建立命名管道收发 IPC | ❌ 未运行 |

CI 覆盖编译、静态检查与播放器测试 —— Windows 上确实会创建命名管道、收发 JSON IPC 并读回进度与码率。CI **覆盖不到**的是：音频输出设备、终端渲染与中文字宽、各发行版的 mpv 打包差异。所以 Windows / Linux 的「支持」属于**代码级验证**，不是端到端验证；真机上的问题欢迎反馈。

## 环境准备

**必需**：Go 1.26+、mpv（解码与输出，需在 `PATH` 中）

**推荐**：ffmpeg / ffprobe（生成波形包络、读取本地曲目时长；缺失时波形不显示、本地时长显示 `--:--`）

```bash
# macOS
brew install mpv ffmpeg

# Debian / Ubuntu
sudo apt install mpv ffmpeg

# Fedora
sudo dnf install mpv ffmpeg

# Arch Linux
sudo pacman -S mpv ffmpeg

# Windows（Scoop）—— 也可从 https://mpv.io/installation/ 下载 mpv.exe
scoop install mpv ffmpeg
```

macOS 也可用 `brew install go` 安装 Go；Linux 建议使用发行版仓库或官方 tarball（版本需 ≥ 1.26）。Windows 上 `scoop install go` 或官方 MSI 都可以，只要 `mpv.exe` 在 `PATH` 里。

## 运行

```bash
go run .

# 或构建二进制
go build -o music-tui . && ./music-tui           # macOS / Linux
go build -o music-tui.exe . && .\music-tui.exe   # Windows
```

## 快捷键

| 按键 | 功能 |
| --- | --- |
| `/` | 聚焦搜索框 |
| `Tab` | 切换搜索框 / 队列 / 歌词 |
| `↑/↓` `j/k` | 移动队列光标 / 滚动歌词 |
| `K/J` 或 `Ctrl+↑/↓` | 调整队列顺序 |
| `Space` | 播放 / 暂停 |
| `n` / `p` | 下一首 / 上一首 |
| `+` / `-` | 音量 |
| `c` | 搜索 / 切换歌词 |
| `d` / `Delete` | 从队列移除 |
| `s` | 随机播放 |
| `b` | 查看在线榜单（需要先登录相应音乐平台） |
| `l` | 选择音乐平台 / 登录 |
| `r` | 重新扫描本地目录（仅本地平台） |
| `?` | 帮助 |
| `Ctrl+D` | 调试日志 |
| `q` / `Ctrl+C` | 退出 |

## AI 控制

播放器通过本地控制通道接受 AI 工具调用。**只在 TUI 运行时可用**；未启动会返回结构化错误，不会偷偷改文件。

### 一个可执行文件，三种用法

播放器本体就是全部入口，不用额外装任何东西：

```bash
music-tui              # 启动播放器界面
music-tui ctl status   # 命令行控制运行中的播放器
music-tui mcp          # 以 stdio 方式运行 MCP server
```

播放器进程内还自带一个 **MCP HTTP 端点**（默认 `http://127.0.0.1:7777/mcp`），
AI 客户端填这个 URL 就能直接点歌，不用再单独起一个 MCP 进程。

### 直接下载（Release）

每个平台的 Release 里只有一个可执行文件，外加一个接入套件：

| 文件 | 用途 |
| --- | --- |
| `MMusicTUI-<平台>` | 播放器本体，同时是 CLI（`ctl` 子命令）与 MCP server（`mcp` 子命令） |
| `MMusicTUI-agent-kit.zip` | 接入元数据：Skill 描述 + MCP 配置示例 + 接入说明（不含二进制） |
| `SHA256SUMS.txt` | 校验和 |

下载后改名放进 PATH：

```bash
mv MMusicTUI-linux-x86_64 ~/.local/bin/music-tui
```

### 接入 AI 客户端

**方式一：MCP（推荐）**

播放器起来后，界面右上角显示 `MCP:<端口>`，端点默认 `http://127.0.0.1:7777/mcp`。
在 MCP 客户端配置里加一段：

```json
{
  "mcpServers": {
    "music-tui": { "url": "http://127.0.0.1:7777/mcp" }
  }
}
```

可用工具：`music_status`、`music_search`、`music_play`、`music_control`。

**方式二：命令行**

```bash
music-tui ctl search --artist 陈粒           # 只返回候选，不动队列
music-tui ctl play --artist 陈粒 --limit 10  # 追加前 10 首并播新加入的第一首
music-tui ctl play --title 吻别 --artist 张学友  # 只加这一首
music-tui ctl status
music-tui ctl control next                   # next/prev/pause/resume/clear/volume
```

**方式三：Skill 描述**

解压 `MMusicTUI-agent-kit.zip`，把 `music-tui-skill/` 复制到 `~/.workbuddy/skills/`
（Windows 放到你的 AI 客户端的 skills 目录），AI 就能用自然语言点歌了。

> MCP 只有 server 端需要下载；client 端就是你的 AI 客户端本身，不用另外装。

### 配置文件

所有可配置项集中在一个 INI 风格的文件里（解析器自研，无第三方依赖）：

| 平台 | 用户级（优先） | 系统级 |
| --- | --- | --- |
| macOS / Linux | `~/.config/mmusic.conf` | `/etc/mmusic.conf` |
| Windows | `%AppData%\MMusicTUI\config.ini` | `%ProgramData%\MMusicTUI\config.ini` |

内容形如：

```ini
[mcp]
enabled = true      # 是否启动内置 MCP HTTP 端点
port = 7777         # 监听端口，0 = 自动挑选
host = 127.0.0.1    # 监听地址

[mpv]
path =              # mpv 可执行文件路径，留空则从 PATH 找

[audio]
output =            # 传给 mpv 的 --ao，留空用系统默认

[control]
socket =            # 控制通道地址，留空用默认位置
```

加载顺序：系统级 → 用户级 → 环境变量。环境变量名：`MUSIC_TUI_MCP`、`MUSIC_TUI_MCP_PORT`、
`MUSIC_TUI_MCP_HOST`、`MUSIC_TUI_MPV`、`MUSIC_TUI_AO`、`MUSIC_TUI_ENDPOINT`。

配置文件是可选的——没有它就用默认值。播放器首次运行会在用户级路径写一份带注释的模板。

### 从源码构建

```bash
go build -o music-tui .

./music-tui ctl search --artist 陈粒
```

搜索与播放按 **本地库优先、其次酷我** 的顺序查找，这些命令不会访问 QQ 音乐。两边结果按歌名+歌手去重（保留本地），并按歌手名过滤掉翻唱版本。

指定了 `--title` 时只加入这一首：歌名完全相等优先，其次「歌名 + 版本说明」的前缀匹配（如 `吻别` 匹配 `吻别 (Live)`），都不会把一堆同名版本一起塞进队列。

所有命令返回 JSON，含 `ok` / `matched` / `queued` / `playing` 字段，方便 AI 确认实际匹配到了什么。

仓库里另有 `cmd/music-tui-ctl` 与 `cmd/music-tui-mcp` 两个薄封装入口，方便 `go install` 后拿到短命令名：

```bash
go install music-tui/cmd/music-tui-ctl   # 等价于 music-tui ctl
go install music-tui/cmd/music-tui-mcp   # 等价于 music-tui mcp
```

## 音质标识

界面只呈现三档，各平台的营销叫法（无损 / Hi-Res / 臻品母带…）统一收敛：

| 标识 | 含义 | 判定 |
| --- | --- | --- |
| `SQ` | 无损 | FLAC / APE / WAV / AIFF / ALAC，或平台声明的无损档 |
| `HQ` | 高码率 | 有损且 ≥ 192 kbps（含 QQ 的 OGG 档） |
| 不显示 | 普通 | 有损且 < 192 kbps |

码率优先取平台声明；平台没声明时（如本地文件、酷我旧接口）用 mpv 解码实测值。**非会员请求无损会自然降级，界面如实显示降级后的档位**，不会假装是 SQ。

## 平台说明

- **QQ 音乐**：`L` 选平台后微信扫码授权，Cookie 存本地（0600）
- **酷我音乐**：无需登录，播放走 `mobi` 签名接口；对版权受限曲目会明确提示而不是播放提示音
- **本地音乐**：选目录后自动扫描，队列存 `queue-local.json`；歌词优先同名 `.lrc`，其次内嵌歌词，最后按「歌名 歌手」到酷我匹配

## 数据目录

| 平台 | 路径 |
| --- | --- |
| macOS | `~/Library/Application Support/music-tui/` |
| Linux | `$XDG_CONFIG_HOME/music-tui/`（默认 `~/.config/music-tui/`） |
| Windows | `%AppData%\music-tui\` |

```
cookies.json       各平台 Cookie（0600）
queue-<平台>.json  队列快照
settings.json      当前平台、本地目录
lyrics/            歌词缓存
covers/            封面缓存
wave/              波形包络缓存
debug.log          调试日志
```

## 测试

```bash
go test ./...
go vet ./...

# 需要真实接口/账号的测试默认跳过：
MUSIC_TUI_LIVE=1 go test ./internal/music/qq ./internal/music/kuwo ./internal/app
MUSIC_TUI_ZZ=1   go test ./internal/app -run TestVisualLayoutDump -v

# CI / 无音频设备的环境：保留解码、关掉真实输出
MUSIC_TUI_AO=null go test ./...
```

## License

[MIT](LICENSE)
