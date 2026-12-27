<h1 align="center">
  <img src="docs/assets/botzone-cli.svg" width="100%" alt="Botzone CLI">
</h1>

<p align="center">
  <strong>查榜单，读回放，追踪 Bot 的版本表现。</strong>
</p>
<p align="center">
  <a href="docs/commands.md">命令速查</a> ·
  <a href="docs/account.md">账号与提交</a> ·
  <a href="docs/automation.md">脚本调用</a> ·
  <a href="CONTRIBUTING.md">参与开发</a>
</p>

[Botzone](https://www.botzone.org.cn/) 是游戏 AI 对战平台。你提交的参赛程序叫 **Bot**。用这个非官方命令行工具，可以免登录查规则、看榜单、下载对局，也可以登录后管理 Bot、发布版本或让本地程序参赛。

支持 **Windows、Linux 和 macOS**，查询结果以 UTF-8 JSON 输出。

## 快速开始

运行时只需要一个可执行文件，无需安装 Go。**当前开发版尚未提供预编译下载**。如果手边还没有 `botzone`，请先按[从源码构建](CONTRIBUTING.md#从源码构建)生成它。

### 查找最近的对局

在终端里运行下面的命令，免登录查询最近 5 局亚马逊棋。

```sh
botzone matches list game Amazons 5
```

如果可执行文件在当前目录且没有加入 `PATH`，将命令开头的 `botzone` 换成 Windows PowerShell 的 `.\botzone.exe` 或 Linux、macOS 的 `./botzone`。

在输出的 `matches` 数组里找一局 `status` 为 `finished` 的对局，复制它的 `match_id`。下面只展示需要看的字段，ID 来自离线测试。

```json
{
  "matches": [
    {
      "game": "Amazons",
      "status": "finished",
      "match_id": "eeeeeeeeeeeeeeeeeeeeeeee"
    }
  ]
}
```

### 保存一份回放

把下一行的 `MATCH_ID` 换成你刚复制的 ID。如果前 5 局还没结束，可以把查询数量改成 `20`。

```sh
botzone matches download ./replays MATCH_ID
```

看到 `downloaded` 为 `1` 后，打开 `replays/MATCH_ID.json`。`players` 记录参赛者，`log` 保存逐回合的交互。再次下载时，已有文件通过本地结构检查就会跳过，原文件不会被覆盖。

## 接下来想做什么？

| 目标 | 试试这条命令 | 需要登录 |
| --- | --- | :---: |
| 查游戏规则和原文出处 | `botzone game rules 亚马逊棋` | 否 |
| 看亚马逊棋榜单前十名 | `botzone ladder board Amazons 1 10` | 否 |
| 查某个 Bot 第一版的最近 20 局 | `botzone matches list bot BOT_ID 20 --version 0` | 否 |
| 查看本机是否保存了登录信息 | `botzone auth status` | 否 |
| 登录后列出自己的 Bot 和 ID | `botzone bot list` | 是 |
| 核对上次提交的结果 | `botzone bot pending` | 是 |

[命令速查](docs/commands.md) 解释每个 ID 从哪里来。查看具体参数可运行 `botzone matches list --help`。

> [!IMPORTANT]
> 支持 `--apply` 的命令默认先预览。`botzone localai play` 会**立即创建真实对局**。第一次提交源码、参加天梯或运行本地程序前，先读[账号与操作指南](docs/account.md)。

## 从原 Botzone Skill 迁移

保留原来的操作名和参数，把脚本名换成命令组。例如 `bot.py versions BOT_ID` 对应 `botzone bot versions BOT_ID`。CLI 与[原版工具](https://github.com/StarRainer/crysta-skills/tree/d0c8c48592c679e7c5e2b1c23646d1dbc1853900/skills/botzone) 共用本机凭据和操作记录。切换前请先[核实未完成的操作](docs/account.md#提交后没有收到结果)。
