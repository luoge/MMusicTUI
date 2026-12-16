# MMusicTUI
![Go](https://img.shields.io/github/go-mod/go-version/luoge/MMusicTUI)
[![Linux](https://github.com/luoge/MMusicTUI/actions/workflows/linux.yml/badge.svg)](https://github.com/luoge/MMusicTUI/actions/workflows/linux.yml)
[![Windows](https://github.com/luoge/MMusicTUI/actions/workflows/windows.yml/badge.svg)](https://github.com/luoge/MMusicTUI/actions/workflows/windows.yml)

**English** · [中文文档](README_CN.md)

A terminal music player built on [Bubble Tea](https://github.com/charmbracelet/bubbletea), with support for QQ Music, Kuwo Music, and a local music library.

## Features

- **Three sources**: QQ Music (WeChat QR login), Kuwo Music (no account needed), local library (directory scan)
- **Playback**: external `mpv` process, audio only, driven over JSON IPC (Unix socket, or a named pipe on Windows)
- **Lyrics**: auto-matching plus manual search with `C`; played / current / upcoming lines are coloured differently and scroll with playback
- **Cover art**: ANSI truecolor half-block rendering, no image protocol required; local tracks use embedded artwork first, then a Kuwo lookup
- **Quality badge**: one unified `SQ` (lossless) / `HQ` (high bitrate) / hidden (standard) marker next to the title
- **Waveform**: live oscilloscope around the playhead, 25 fps RMS envelope
- **Queue**: persisted per source, with reordering, removal, and shuffle
- **Local library**: recursive scan, reads ID3/FLAC/M4A/OGG tags, falls back to the filename

## Platform support

| Platform | Status | Notes |
| --- | --- | --- |
| macOS | Supported | Development platform, used daily |
| Linux | Supported (CI) | Verified by the `ubuntu-latest` workflow; never played on physical hardware |
| Windows | Supported (CI) | Named-pipe IPC instead of a Unix socket; verified by the `windows-latest` workflow; never played on physical hardware |

Windows Terminal is recommended over the legacy console host.

## Validation status

Windows and Linux pass CI, **but neither has been played on real hardware yet**.

| Platform | CI | Real hardware |
| --- | --- | --- |
| macOS | — | ✅ developed and used daily |
| Linux | ✅ `ubuntu-latest`: build, vet, full test suite | ❌ not run |
| Windows | ✅ `windows-latest`: build, vet, full test suite, real named-pipe IPC | ❌ not run |

CI covers compilation, static analysis and the player tests — on Windows those really do create a named pipe, speak JSON IPC and read position/bitrate back. What CI **cannot** cover: audio output devices, terminal rendering and CJK cell widths, and each distribution's mpv packaging. Treat Windows/Linux support as code-verified, not end-to-end verified. Bug reports from real machines are welcome.

## Requirements

**Required**: Go 1.26+, and `mpv` on your `PATH` (decoding and audio output)

**Recommended**: `ffmpeg` / `ffprobe` (waveform envelopes and local track durations; without them the waveform is hidden and local durations show `--:--`)

```bash
# macOS
brew install mpv ffmpeg

# Debian / Ubuntu
sudo apt install mpv ffmpeg

# Fedora
sudo dnf install mpv ffmpeg

# Arch Linux
sudo pacman -S mpv ffmpeg

# Windows (Scoop) — or grab mpv.exe from https://mpv.io/installation/
scoop install mpv ffmpeg
```

On macOS you can also `brew install go`. On Linux, use your distribution's package or the official tarball — the version must be 1.26 or newer. On Windows, `scoop install go` or the official MSI works, as long as `mpv.exe` ends up on your `PATH`.

## Run

```bash
go run .

# or build a binary
go build -o music-tui . && ./music-tui           # macOS / Linux
go build -o music-tui.exe . && .\music-tui.exe   # Windows
```

## Keybindings

| Key | Action |
| --- | --- |
| `/` | Focus the search box |
| `Tab` | Cycle search box / queue / lyrics |
| `↑/↓` `j/k` | Move the queue cursor / scroll lyrics |
| `K/J` or `Ctrl+↑/↓` | Reorder the queue |
| `Space` | Play / pause |
| `n` / `p` | Next / previous track |
| `+` / `-` | Volume |
| `c` | Search or switch lyrics |
| `d` / `Delete` | Remove from the queue |
| `s` | Shuffle |
| `b` | Check the online music charts (login required) |
| `l` | Choose a music source / log in |
| `r` | Rescan the local directory (local source only) |
| `?` | Help |
| `Ctrl+D` | Debug log |
| `q` / `Ctrl+C` | Quit |

## Agent control

The player can be driven by AI tools through a local control channel. It only works while the TUI is running; an offline player returns a structured error instead of silently changing files.

```bash
go build -o music-tui-ctl ./cmd/music-tui-ctl
go build -o music-tui-mcp ./cmd/music-tui-mcp

music-tui-ctl search --artist 陈粒           # candidates only, no queue change
music-tui-ctl play --artist 陈粒 --limit 10  # append 10 tracks, play the first new one
music-tui-ctl status
music-tui-ctl control next                   # next/prev/pause/resume/clear/volume
```

Search and play look in the **local library first, then Kuwo**; QQ Music is not queried by these commands. Duplicate tracks are removed with local copies winning, and artist-name filtering keeps cover versions out.

Every command returns JSON with `ok`, `matched`, `queued` and `playing` fields so an agent can confirm what actually matched.

For MCP clients, run `music-tui-mcp` over stdio — tools: `music_status`, `music_search`, `music_play`, `music_control`. Example client config:

```json
{
  "mcpServers": {
    "music-tui": { "command": "/absolute/path/to/music-tui-mcp" }
  }
}
```

A WorkBuddy skill is included in `skills/music-tui/`. Copy that directory to `~/.workbuddy/skills/` to enable natural-language control.

## Quality badges

The UI only shows three levels, so platform-specific marketing names (Lossless, Hi-Res, "Master"…) never reach the screen:

| Badge | Meaning | Rule |
| --- | --- | --- |
| `SQ` | Lossless | FLAC / APE / WAV / AIFF / ALAC, or a source-declared lossless tier |
| `HQ` | High bitrate | Lossy and ≥ 192 kbps (includes QQ's OGG tier) |
| none | Standard | Lossy and < 192 kbps |

The bitrate comes from the source first; when the source does not declare one (local files, Kuwo's legacy endpoint) the value decoded by mpv is used instead. **A non-member asking for lossless gets downgraded by the service, and the badge reflects the downgrade** — it never claims `SQ` for a lossy stream.

## Music sources

- **QQ Music**: press `L`, then authorise via WeChat QR. The cookie is stored locally with `0600`.
- **Kuwo Music**: no login. Playback uses the signed `mobi` endpoint; region- or licence-restricted tracks produce an explicit message instead of playing the "install our mobile app" prompt audio.
- **Local library**: pick a directory and it is scanned automatically; the queue is stored in `queue-local.json`. Lyrics prefer a sibling `.lrc`, then embedded lyrics, then a Kuwo lookup by "title artist".

## Data directory

| Platform | Path |
| --- | --- |
| macOS | `~/Library/Application Support/music-tui/` |
| Linux | `$XDG_CONFIG_HOME/music-tui/` (defaults to `~/.config/music-tui/`) |
| Windows | `%AppData%\music-tui\` |

```
cookies.json       per-source cookies (0600)
queue-<source>.json queue snapshots
settings.json      active source, local directory
lyrics/            lyric cache
covers/            cover cache
wave/              waveform envelope cache
debug.log          debug log
```

## Testing

```bash
go test ./...
go vet ./...

# Tests that hit real APIs or need an account are skipped by default:
MUSIC_TUI_LIVE=1 go test ./internal/music/qq ./internal/music/kuwo ./internal/app
MUSIC_TUI_ZZ=1   go test ./internal/app -run TestVisualLayoutDump -v

# CI / headless hosts without an audio device: keep decoding, mute the output
MUSIC_TUI_AO=null go test ./...
```

## License

[MIT](LICENSE)
