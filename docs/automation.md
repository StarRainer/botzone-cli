# 脚本调用

[快速开始](../README.md#快速开始) · [命令速查](commands.md) · [账号与提交](account.md)

读取业务结果时分开捕获标准输出和标准错误。正常查询把 UTF-8 JSON 写到标准输出，诊断和对战进度写到标准错误。帮助文本是给人读的。

| 退出码 | 含义 | 脚本应做什么 |
| --- | --- | --- |
| `0` | 命令执行成功 | 继续检查业务字段。例如 `bot check` 的 `blockers`，或列表的 `stop_reason` |
| `1` | 运行错误、业务校验失败或部分失败 | 保留诊断和已有结果。批量下载仍可能在标准输出返回有效 JSON |
| `2` | 命令用法或参数错误 | 对照对应命令的 `--help` 修正参数。`matches` 的用法错误也会向标准输出写入含 `error` 的 JSON |

## 列表翻页

```sh
botzone matches list game Amazons 20
```

读取 `matches` 中的结果，用 `returned` 判断本次实际返回数。`scanned` 是扫描过的对局数，按 Bot 或版本筛选时可能更大。

如果 `next_before` 有值，把它填到下一次相同查询的 `--before` 后面。这里的 `CURSOR` 表示上一页返回的值。

```sh
botzone matches list game Amazons 20 --before CURSOR
```

- `stop_reason` 为 `count` 或 `scan_limit` 时，按需继续。`next_before` 为空或已用过就停止。
- `end` 表示已到末页。`repeated_cursor` 表示平台给出了重复游标，停止翻页。
- `interrupted` 或 `rate_limited` 时先保留本页结果，查看 `warning`。首次请求就被限流时，命令可能直接返回退出码 `1`，此时检查标准错误中的 `RATE_LIMITED`。若 `retry_after` 有值，至少等待指定秒数。若为 `null`，暂停查询，避免立即重试。

## 批量下载

```sh
botzone matches download ./replays MATCH_ID_1 MATCH_ID_2
```

把两个占位符替换为已结束对局的 ID。一次传入重复 ID 只处理一次。先看各项，再决定是否补下载。

| 字段 | 含义 |
| --- | --- |
| `downloaded_ids` | 本次新写入的回放 ID |
| `skipped_ids` | 通过本地结构检查的已有回放 ID。没有重新下载并与远端比对 |
| `failures` | 已尝试但未完成的对局，包含 `match_id`、失败阶段和原因 |
| `pending_ids` | 遇到限流后还没尝试的对局，触发限流的那一局在 `failures` 中 |
| `warnings` | 需要查看的提示，例如回放文件里的额外警告 |

退出码为 `1` 时也要解析可用的结果。遇到 `RATE_LIMITED` 先等待，按 `failures` 的原因处理相应 ID，再补下载 `pending_ids`。不要把已经完成的部分当失败处理。

## 多进程预览与核实

同一次操作如果由多个进程完成，给它们设置相同且唯一的 `BOTZONE_TASK_ID`，其他任务使用新值。保留预览与提交的参数、环境和账号。涉及公开源码、积分或删除时，参照[操作指南](account.md#提交第一个-bot)逐项确认。

**提交后先看状态。** 如果 `status` 是 `pending`，或 `error_code` 是 `WRITE_UNKNOWN`，停止自动提交，先[核实结果](account.md#提交后没有收到结果)。例如计分挑战可能同时返回 `status=pending` 和 `error_code=RATE_LIMITED`。等限流解除后，只核实原挑战。遇到 `AUTH_REQUIRED` 时先恢复原账号的登录状态。

检查 `next_command` 的命令、目标和参数后，按数组直接调用可执行文件。第一项是程序名，其余每项各是一个参数。不要拼成一条 Shell 命令，描述或路径里可能包含空格和特殊字符。
