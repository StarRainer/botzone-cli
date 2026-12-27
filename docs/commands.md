# 命令速查

[快速开始](../README.md#快速开始) · [账号与提交](account.md) · [脚本调用](automation.md)

每条命令都以 `botzone` 开头，后面是**命令组、操作、参数**。例如 `botzone ladder board Amazons 1 10` 查的是亚马逊棋第 1 到第 10 名。运行 `botzone ladder --help` 查看操作，运行 `botzone ladder board --help` 查看参数。

## 我要填哪个 ID？

大写单词是占位符。把它们替换成实际值，不保留引号或尖括号。平台 ID 都是 24 位小写十六进制字符串，下面几种不能混用。

| 参数 | 去哪里找 | 它代表什么 |
| --- | --- | --- |
| `GAME` | `botzone game list` 的 `games[].game`、`games[].label` 或 `games[].game_id` | 游戏，如 `Amazons` 或 `亚马逊棋`。创建 Bot 时用提交表单认可的游戏名 |
| `MATCH_ID` | `botzone matches list` → `matches[].match_id` | 一局对战 |
| `ACCOUNT_ID` | `botzone auth whoami` → `account_id` | 当前登录账号，提交时用于核对身份 |
| `BOT_ID` | `botzone bot list` → `bots[].bot_id` | 一个 Bot，发布新版后沿用 |
| `VERSION` | `botzone bot versions BOT_ID` → `versions[]` | 可选版本号、版本 ID 或 `latest`。版本号从 `0` 开始，`matches list bot --version` 只接受数字 |
| `OPERATION_ID` | `botzone bot pending` → `operations[].operation_id` | 创建或发版时生成的本机记录 ID，其他操作按 `next_command` 核实 |

## 查规则和回放

`game list` 列出游戏，`info` 返回详情和来源，`rules` 提取规则正文。`judge` 尝试读取裁判源码，需要登录和相应权限。

```sh
botzone game info Amazons
botzone game rules 亚马逊棋
botzone matches list game Amazons 20
botzone matches detail MATCH_ID
botzone matches download ./replays MATCH_ID
```

一局对战（`match`）包含多个席位（`seat`）。回放里的 Bot 席位可能用 `player_id` 标记**实际出战的版本**。查程序用 `bot_id`，查账号用 `account_id`，比对版本用 `version_id`。

`detail` 把回放写到标准输出。`download` 在目录后接受一个或多个对局 ID，每局保存成一个 JSON 文件。如何翻页及处理失败见[批量下载](automation.md#批量下载)。

## 看 Bot 的版本差异

`bot list` 默认列出自己的 Bot。指定账号可查该账号的公开列表。`info` 看当前设置，`versions` 看版本历史。

```sh
botzone bot list --game 亚马逊棋
botzone bot info BOT_ID
botzone bot versions BOT_ID
botzone bot source BOT_ID 0 ./first.rs
botzone bot diff BOT_ID 0 latest
botzone bot export BOT_ID ./history 0 1
botzone matches list bot BOT_ID 20 --version 0
```

源码示例假设你有权读取对应版本，最后的 `export` 示例需要至少两个版本。`diff` 需要两个非空版本参数，在末尾加文件路径可以保存差异。读取自己的闭源 Bot 要加 `--private`，其中 `source` 和 `diff` 必须指定尚不存在的输出文件，例如 `botzone bot diff BOT_ID 0 latest ./changes.diff --private`。

## 管理账号和参赛程序

| 目标 | 命令 | 执行效果 |
| --- | --- | --- |
| 使用本机会话 | `auth status` · `login` · `whoami` · `logout` | 依次用于检查本机、登录、在线核对账号、清除本机会话 |
| 查看或修改资料 | `profile info` · `edit` | 不填账号时查看自己，修改昵称或头像会先预览 |
| 提交程序 | `bot check` · `create` · `publish` | 检查输入、预览创建、预览发版 |
| 调整设置或移除 Bot | `bot edit` · `delete` | 预览设置或整个 Bot 的删除 |
| 核实未完成的操作 | `bot pending` · `repair` | 查看待核实记录，按提示核实或预览修复 |

有关预览有效期、源码公开和确认码，见[提交第一个 Bot](account.md#提交第一个-bot)。

## 查看天梯

天梯是计分排名。`board` 公开展示榜单，`status` 可查指定 Bot 的排名与积分。登录后用 `history` 查看自己 Bot 的计分对局，`opponents` 列出可挑战的对手。

```sh
botzone ladder board Amazons 1 10
botzone ladder status BOT_ID
botzone ladder history BOT_ID
botzone ladder opponents BOT_ID
```

榜单的 `score` 是天梯积分，对局记录里的 `score` 是这一局的得分。用 `ladder status` 的 `ranked_version` 查看上榜版本，`latest_on_ladder` 会告诉你最新版是否已上榜。

选人范围限于当前可挑战的对手。假设你排第 10 名，可挑战第 2、8、12、15 名，四种策略会这样选择。

| 选人策略 | 选择依据 | 本例结果 |
| --- | --- | --- |
| `highest` | 排名最高 | 第 2 名 |
| `above` | 排在你前面且离你最近 | 第 8 名 |
| `below` | 排在你后面且离你最近 | 第 12 名 |
| `lowest` | 排名最低 | 第 15 名 |

`join`、`challenge`、`leave` 分别预览上榜、挑战和退榜。执行前阅读[积分风险](account.md#天梯和本机对战)。

## 管理账号存储

`storage` 操作登录账号的远端文件。路径相对账号存储根目录，使用 `/` 分隔。`download` 的参数顺序是远端到本机，`upload` 和 `verify` 都是本机在前。

```sh
botzone storage usage
botzone storage list
botzone storage download demo/test.txt ./copy.txt
botzone storage verify ./copy.txt demo/test.txt
```

`mkdir`、`upload`、`copy`、`move`、`rename` 和 `delete` 默认预览。`rename` 的最后一个参数只填新文件名，移动到另一个目录用 `move`。

## 让本机程序参加对战

`localai key` 管理本机对战密钥。运行 `botzone localai key check` 可以核对账号和密钥来源。`localai play` 会直接启动真实对局，先阅读[本机对战说明](account.md#天梯和本机对战)。

## 安装项目 Skill

在目标项目目录运行 `botzone skill install --project .`，或将 `.` 换成已有项目的路径。路径包含空格时请加引号。安装不访问平台。已有内容不同时先检查旧目录，再按[更新说明](../README.md#更新已有的-skill)使用 `--update` 备份并替换。
