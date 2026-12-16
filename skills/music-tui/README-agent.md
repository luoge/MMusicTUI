# AI 工具接入说明

这个套件里是**接入用的元数据**，不含可执行文件。播放器本体在 Release 页里，
每个平台一个二进制（`MMusicTUI-<平台>`），改名成 `music-tui` 放进 PATH 即可。

## 一、MCP 方式（推荐）

播放器进程内自带 MCP HTTP 端点。启动播放器后：

- 界面右上角会显示 `MCP:<端口>`，默认端口是 `7777`；
- 端点地址是 `http://127.0.0.1:7777/mcp`。

把 `mcp-client.example.json` 里的 `url` 改成实际地址，合并进 MCP 客户端配置：

```json
{
  "mcpServers": {
    "music-tui": {
      "url": "http://127.0.0.1:7777/mcp"
    }
  }
}
```

可用工具：

| 工具 | 说明 |
| --- | --- |
| `music_status` | 当前播放、队列数量、音量、进度 |
| `music_search` | 只搜索候选，不入队不播放 |
| `music_play` | 搜索 → 加入队列 → 播放新加入的第一首 |
| `music_control` | `next` / `prev` / `pause` / `resume` / `clear` / `volume` |

`music_search` 与 `music_play` 的参数：`artist`、`title`、`query`、`source`（`auto`/`local`/`kuwo`）、`limit`（默认 10）。

如果客户端只支持「拉起子进程」式的 MCP server，用 stdio 传输：

```json
{
  "mcpServers": {
    "music-tui": {
      "command": "/absolute/path/to/music-tui",
      "args": ["mcp"]
    }
  }
}
```

## 二、命令行方式

没有 MCP 时直接调 `ctl` 子命令，输出是结构化 JSON：

```bash
music-tui ctl status
music-tui ctl search --artist 陈粒
music-tui ctl play --title 吻别 --artist 张学友
music-tui ctl control next
music-tui ctl control volume 60
```

`search` 只返回候选，`play` 会加入队列并播放新加入的第一首。

## 三、给 AI 客户端的技能描述

把 `SKILL.md` 复制到你的 AI 客户端技能目录（如 `~/.workbuddy/skills/music-tui/`）
即可让它知道怎么控制播放器。

## 四、常见问题

- **返回 `ok:false`「播放器未启动」**：播放器 TUI 没开，先让它跑起来。
- **MCP 连不上**：检查播放器界面右上角的 `MCP:<端口>` 是否显示，以及配置文件里 `mcp.enabled` 是否被关掉。
- **端口被占用**：播放器会自动向后顺延最多 20 个端口，实际端口以界面显示为准。
