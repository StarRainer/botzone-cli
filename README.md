# Botzone CLI

用 `botzone` 查询 [Botzone](https://www.botzone.org.cn/) 的游戏、榜单和回放，管理自己的 Bot，或让本地程序参加一局对战。这个非官方客户端用 Go 编写，支持 Windows、Linux 和 macOS。运行时只需要一个可执行文件。

## 从源码安装

迁移中的代码在 `feat/skill-migration`。使用 Go 1.25 或更高版本。

```sh
git clone --branch feat/skill-migration https://github.com/StarRainer/botzone-cli.git
cd botzone-cli
go install ./cmd/botzone
botzone --help
```

在本机的命令搜索路径里加入 `go env GOBIN` 指向的目录。若该设置为空，使用 `go env GOPATH` 下的 `bin` 目录。只想试用时，在仓库根目录执行 `go run ./cmd/botzone --help` 即可。

## 从一次公开查询开始

```sh
botzone game list
botzone game rules 亚马逊棋
botzone ladder board Amazons 1 10
botzone matches list game Amazons 5
```

上面的查询不需要登录。按 `botzone <命令组> <操作> --help` 查看各个参数，例如 `botzone bot create --help`。

| 命令组 | 操作 |
| --- | --- |
| `game` 游戏资料 | `list` · `info` · `rules` · `judge` |
| `matches` 对局与回放 | `list` · `detail` · `download` |
| `ladder` 排名与计分对局 | `board` · `status` · `history` · `opponents` · `challenge` · `join` · `leave` |
| `auth` 本机会话 | `status` · `login` · `whoami` · `logout` |
| `profile` 账号资料 | `info` · `edit` |
| `bot` 程序与版本 | `list` · `info` · `versions` · `source` · `diff` · `export` · `check` · `create` · `publish` · `pending` · `repair` · `edit` · `delete` |
| `storage` 账号文件 | `usage` · `list` · `mkdir` · `upload` · `download` · `verify` · `copy` · `move` · `rename` · `delete` |
| `localai` 本机对战 | `key` · `play` |

旧命令的文件名变为命令组。例如 `python -X utf8 …/scripts/bot.py versions BOT_ID` 改用 `botzone bot versions BOT_ID`。把占位符替换成实际的 24 位小写十六进制 ID。版本号从 0 开始，Bot ID 和版本 ID 各有用途。

## 登录与提交

先用 `botzone auth status` 离线检查本机设置。需要登录时，由本人在可信终端执行 `botzone auth login`，再用 `botzone auth whoami` 核对账号。浏览器与 CLI 分别登录。

创建、发版、修改资料、操作存储和天梯变更默认只预览。例如，以下命令检查一个已由用户项目构建和测试的单文件 Bot。

```sh
botzone bot check Amazons Demo rs simple player.rs
botzone bot create Amazons Demo rs simple player.rs
```

1. 核对预览中的账号、游戏、源码摘要、可见性和运行设置。确认授权后，在同一终端或任务中于 10 分钟内给原预览命令追加 `--apply ACCOUNT_ID`。
2. 公开或继续公开源码、删除整个 Bot、递归删除非空目录、接受积分重置风险都需要单独确认。按预览提示提供确认码或对应选项。
3. 响应丢失时保留本机记录。用 `botzone bot pending` 查看 Bot 和天梯待核实项，按 `next_command` 用参数数组调用。上传中断用 `botzone storage usage` 查看待核实文件，再用 `botzone storage verify LOCAL REMOTE` 核对。不要重复发送结果未知的请求。

**`botzone localai play` 会直接创建一局真实对战。** 先核对账号、游戏、席位、交互协议和程序。用 `botzone localai key status` 查看本机配置，`botzone localai key check` 核对账号与密钥来源。两者均不会开局。仅运行可信的本机程序，子进程拥有当前用户权限。

### 凭据与记录

沿用 [CrystaSkills](https://github.com/StarRainer/crysta-skills/tree/d0c8c48592c679e7c5e2b1c23646d1dbc1853900/skills/botzone) 的本机目录和记录格式。升级前先处理未确认的操作。Windows 使用 `%LOCALAPPDATA%\CrystaSkills` 和当前用户的 DPAPI 保护凭据。Linux 和 macOS 使用 `~/.local/state/crystaskills`，凭据文件权限为 `0600`，内容未加密。

已有的 `BOTZONE_COOKIE` 或 `BOTZONE_LOCALAI_KEY` 会覆盖本机对应凭据。`BOTZONE_USER_ID` 选择本机对战账号，若与登录账号冲突会停止。请勿在命令参数、日志或聊天中传递密码、Cookie 或密钥。Windows 出现 `profile_redirected=true` 时先核实原系统用户环境。

### 自动化调用

成功结果以 UTF-8 JSON 输出到标准输出，进度与诊断写入标准错误。退出码 0 表示成功，1 表示运行失败或部分失败，2 表示用法错误。`matches download` 部分成功时仍会输出 JSON，检查各文件状态与 `pending_ids`。遇到 `RATE_LIMITED` 遵守 `retry_after`。参与一次操作的多个进程可以共用唯一的 `BOTZONE_TASK_ID`，不要跨任务复用。

## 开发与测试

`cmd/botzone` 是程序入口。`internal/cli` 按命令组负责参数和输出，`internal/botzone` 负责平台协议、会话、预览与恢复，`internal/engine` 负责引擎进程和交互格式。面向助手的操作指南留在 CrystaSkills。

```sh
go mod verify
go vet ./...
go test ./...
gofmt -l cmd internal
```

测试使用合成页面、临时目录和本地测试子进程。命令参数测试覆盖原指南的 90 个示例。CI 在 Windows、Linux 和 macOS 上执行离线测试，不需要 Botzone 账号。
