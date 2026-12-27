# 账号与操作指南

[快速开始](../README.md#快速开始) · [命令速查](commands.md) · [脚本调用](automation.md)

查公开对局、规则和榜单可以跳过登录。管理自己的 Bot、账号存储或天梯排名时，需要先确认 CLI 正在使用哪个账号。浏览器和 CLI 各自维护登录状态。

## 登录和退出

1. 运行 `botzone auth status`。这是离线检查，`saved` 表示本机有会话文件，`external` 表示设置了环境变量，`authenticated: null` 表示尚未在线验证。
2. 已有会话时直接运行 `botzone auth whoami`。如果设置了 `BOTZONE_COOKIE`，重新登录前先在当前终端取消该变量。首次使用或会话过期时，请本人在可信终端运行 `botzone auth login`，按提示输入邮箱和密码，再运行 `botzone auth whoami`。
3. 记下返回的 `account_id`。用 `botzone profile info` 查看昵称和头像，或用 `botzone bot list` 查看自己的 Bot。

`botzone auth logout` 清除本机保存的会话。环境变量中的凭据仍由设置它们的程序或终端管理。不要把密码、Cookie、密钥放进命令参数、日志或聊天。

## 提交第一个 Bot

假设你已经在自己的项目里编译、测试过一份亚马逊棋程序。以下示例使用单个 UTF-8 Rust 源文件 `player.rs`，编译器 ID 为 `rs`，程序按 `simple` 协议读写。CLI 会检查提交条件，编译和对局测试需要在你自己的项目中完成。

**第一步，核对游戏、名称和编译器。**

```sh
botzone bot check Amazons Demo
```

`Demo` 是拟使用的 Bot 名称。先看 `language_ids` 和 `supports_simple_io`，再按实际语言和协议补全参数。只给名称时 `complete` 为 `false`，这是正常的。

**第二步，检查源文件并生成预览。**

```sh
botzone bot check Amazons Demo rs simple player.rs
```

`ready_to_create` 为 `true` 时可以继续。否则查看 `blockers` 和 `checks`。例如 `name_available` 失败时，检查是否已有同名 Bot。为已有 Bot 发版请用 `botzone bot publish BOT_ID player.rs` 预览。

```sh
botzone bot create Amazons Demo rs simple player.rs
```

**第三步，决定是否提交。** 预览返回 `dry_run: true`。核对 `account_id`、游戏、名称、`sha256`、`open_source`、`simple_io` 和 `persistent`。`simple_io` 表示使用简化输入输出协议，`persistent` 表示让同一个 Bot 进程连续处理多个回合。

`ready_to_submit` 为 `true` 且确认要提交后，在**同一终端或任务、10 分钟内**给原预览命令追加 `--apply ACCOUNT_ID`，把 `ACCOUNT_ID` 替换成已核对的账号 ID。源码、设置或远端状态改变时请重新预览。

> [!WARNING]
> 公开源码、给开源 Bot 继续公开发版、删除整个 Bot、递归删除非空目录和承担积分重置风险都要单独确认。根据预览提示使用 `--public`、确认码或积分风险选项。同一任务对同一路径重新预览其他操作后，原删除码会失效。不要把这些选项加入默认脚本。

## 提交后没有收到结果

请求发出后断线，平台可能已完成操作。**保留本机记录，先核实，避免重复提交。**

| 当时在做什么 | 下一步 |
| --- | --- |
| 创建、发布、修改、删除 Bot 或变更天梯 | 在原环境运行 `botzone bot pending`，核对账号与 `operations` 内的目标。按 `next_command` 核实，带 `--reconcile` 的命令不会重发原操作 |
| 提交已成功但设置仍有差异 | 检查 `differences` 和 `repairable`。提示 `bot repair` 时先预览修复内容，再决定是否执行 |
| 上传前创建目录时中断（`phase=mkdir`） | 此时还没有发送文件。检查 `directory`，按 `next_command` 列出父目录，核实子目录是否已创建 |
| 文件可能已发出 | `botzone storage usage` 查看 `pending_uploads`，再用 `botzone storage verify LOCAL REMOTE` 比较原始文件的大小和 SHA-256 |
| 修改资料或移动文件 | 用 `botzone profile info` 或 `botzone storage list` 核对现状，移动文件时检查原路径和目标路径 |

看到冲突或无法确认目标时，先到平台人工核对。切勿直接删除待核实记录。脚本应把 `next_command` 当参数数组传给进程，具体见[脚本调用](automation.md)。

## 天梯和本机对战

**天梯**会影响积分。先用 `botzone ladder status BOT_ID` 检查上榜版本，再用 `botzone ladder opponents BOT_ID` 看对手和剩余次数。`botzone ladder challenge BOT_ID above` 只生成预览。按策略挑战时，提交时会重新选对手，指定对手请使用完整 Bot ID。上下榜可能重置积分，确认接受后按提示使用 `--accept-score-reset`。

**本机对战**由 CLI 在平台与本机可执行文件之间转发每一回合。`botzone localai key status` 只看本机配置。`botzone localai key check` 确认账号和密钥来源，`authenticated: null` 表示还没有通过对战验证密钥。

> [!CAUTION]
> `botzone localai play` 会直接创建真实对局，没有预览步骤。本机程序拥有当前用户权限，请只运行可信程序。

先运行 `botzone localai play --help` 阅读示例。按席位顺序填写玩家，恰好一个 `me` 代表本机程序，其余席位填写 Bot ID。核对账号、游戏、席位、可执行文件和 `simple` 或 `json` 协议后再开局。

## 凭据和操作记录在哪里？

| 系统 | 默认位置 | 本机凭据保护 |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\CrystaSkills` | 当前用户的 DPAPI。出现 `profile_redirected: true` 时先核对 Windows 用户和配置目录 |
| Linux、macOS | `~/.local/state/crystaskills` | 文件权限 `0600`，内容未加密 |

`BOTZONE_COOKIE` 和 `BOTZONE_LOCALAI_KEY` 分别优先于本机保存的会话和对战密钥。`BOTZONE_USER_ID` 指定本机对战账号，与已登录账号冲突时会停止。不要将这些目录、下载的源码或记录提交到版本库。
