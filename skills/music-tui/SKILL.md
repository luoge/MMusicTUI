---
name: music-tui
description: 控制本地终端音乐播放器 music-tui。当用户要求播放某首歌、播放某位歌手的歌、把歌曲加入播放队列、搜索歌曲候选、切歌、暂停/继续、调节音量或清空队列时使用。也适用于「放点陈粒的歌」「搜一下十年」「下一首」「音乐暂停」等口语化表达。
---

# Music TUI 控制

通过命令行工具 `music-tui-ctl` 控制运行中的 music-tui 播放器。所有命令返回结构化 JSON，**不要**假设命令一定成功。

## 前置条件

- 播放器必须**正在运行**（TUI 开着）。未启动时会返回 `ok:false` 和「播放器未启动」错误，此时告诉用户先打开播放器，不要尝试离线改文件。
- 本 Skill 目录下的 `music-tui-ctl` 已预编译，直接用它的绝对路径调用即可：

  ```bash
  ~/.workbuddy/skills/music-tui/music-tui-ctl status
  ```

  如果该文件不存在，在项目目录执行 `go build -o ~/.workbuddy/skills/music-tui/music-tui-ctl ./cmd/music-tui-ctl` 重新构建。

## 命令

### 搜索：只看候选，不播放

```bash
music-tui-ctl search --artist 陈粒
music-tui-ctl search --title 小半 --artist 陈粒
music-tui-ctl search "张学友"
```

返回 `matched` 列表（含 `title` / `artist` / `source` / `key`）。`source` 为 `local`（本地库）或 `kuwo`（酷我）。**搜索不会改变队列，也不会开始播放。**

给了 `--title` 时，`matched` 仍会列出所有同名版本（3D 环绕版、演唱会版等），但**完全匹配的那首排在最前**。

### 播放：搜索 + 加入队列 + 播放

```bash
music-tui-ctl play --artist 陈粒            # 只给歌手：加入前 10 首，播第一首
music-tui-ctl play --title 小半 --artist 陈粒 # 给歌名：只加这一首并播放
music-tui-ctl play --artist 陈粒 --limit 3   # 指定加入数量
```

新歌**追加**到队列末尾，原有歌曲不删除；自动切到本次新加入的第一首。返回 `queued`（实际加入数）与 `playing`（切过去的那首）。

**给了 `--title` 时的收敛规则**（重要）：

- 歌名完全相等（忽略大小写/全角/首尾空格）→ 只加入这一首。同名的其它版本不会进队列。
- 没有完全匹配 → 退到「歌名 + 版本说明」的前缀匹配（`吻别` 可匹配 `吻别 (Live)`），并在 `warnings` 里说明。
- 一个都没匹配上 → 只保留最相关的一首，并提示已回退。

可选 `--source auto|local|kuwo`：默认 `auto` 先查本地库再查酷我，本地结果优先保留。

### 状态与控制

```bash
music-tui-ctl status
music-tui-ctl control next
music-tui-ctl control prev
music-tui-ctl control pause
music-tui-ctl control resume
music-tui-ctl control clear          # 清空队列
music-tui-ctl control volume 60
```

## 如何解读结果

- `ok:true` 才算成功；`error` 非空时把原因如实告诉用户。
- `matched` 是实际匹配到的曲目，用它向用户确认「找到的是不是你想要的」，不要凭命令参数猜测。
- `warnings` 里可能有「酷我搜索失败」这类信息：本地结果仍可用，可以照常继续。
- `warnings` 里也可能出现「已按前缀匹配」「已回退到最相关的结果」：说明歌名没有完全对上，要向用户说明这一点。
- `source: mixed` 表示本地与酷我的结果合并过，本地曲目排在前面。

## 决策规则

1. 用户说「搜一下」「找找有没有」→ 用 `search`，**不要**直接播放。
2. 用户说「放」「播放」「来一首」→ 用 `play`。
3. 只说歌手名 → `play --artist <歌手>`，不要自己挑歌名。
4. 说了具体歌名 → `play --title <歌名>`，歌手名不确定时再加 `--artist`。
5. 用户明确要「只听本地的」→ 加 `--source local`。
6. 播放器未启动时只提示用户打开，不要改用别的方式代播。
7. 同名有多个版本时不要自己替用户选——先 `search` 看候选，确认后只 `play` 用户要的那首。

## 其它接入方式

同一套能力也暴露为 MCP server（`music-tui-mcp`，stdio 传输），工具名：`music_status`、`music_search`、`music_play`、`music_control`，参数与上面命令一致。如果当前环境已配置该 MCP server，优先用它，避免依赖 shell。
