# MMusicTUI

**中文** · [English Version](README.md)

基于 [Bubble Tea](https://github.com/charmbracelet/bubbletea) 的终端音乐播放器，支持 QQ 音乐、酷我音乐与本地音乐库。

## 功能

- **三个音乐源**：QQ 音乐（微信扫码登录）、酷我音乐（免登录）、本地音乐（扫描目录）
- **播放**：外部 mpv 进程，纯音频无窗口，通过 Unix socket JSON IPC 控制
- **歌词**：自动匹配 + `C` 键手动搜索；已播放/当前行/未播放三态着色，随进度滚动
- **封面**：ANSI 真彩色半块渲染（不依赖图片协议），本地曲目支持内嵌封面与酷我兜底
- **音质标识**：歌名右侧统一显示 `SQ`（无损）/ `HQ`（高码率）/ 不显示（普通）三档
- **波形**：播放头附近的实时示波器，按 25fps 包络滚动
- **队列**：按平台隔离并持久化，支持排序、删除、随机播放
- **本地库**：递归扫描目录，读取 ID3/FLAC/M4A/OGG 标签，文件名兜底

## 平台支持

| 平台 | 状态 | 说明 |
| --- | --- | --- |
| macOS | 主要支持 | 开发与完整验证平台 |
| Linux | 预期可用 | 路径遵循 XDG 规范，依赖与 macOS 相同；未在 CI 上验证 |
| Windows | 不支持 | mpv 控制依赖 Unix domain socket，尚未适配命名管道 |

Windows 用户可通过 WSL2 运行（Windows 11 的 WSLg 提供音频输出）。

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
```

macOS 也可用 `brew install go` 安装 Go；Linux 建议使用发行版仓库或官方 tarball（版本需 ≥ 1.26）。

## 运行

```bash
go run .
# 或
go build -o music-tui . && ./music-tui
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
| `l` | 选择音乐平台 / 登录 |
| `r` | 重新扫描本地目录（仅本地平台） |
| `?` | 帮助 |
| `Ctrl+D` | 调试日志 |
| `q` / `Ctrl+C` | 退出 |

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
```

## License

[Apache-2.0](LICENSE)
