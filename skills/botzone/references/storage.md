# Botzone 账号存储

同一账号的 Bot 共享存储。用 `botzone storage` 操作文件，无需 Bot ID、项目源码或发布清单。查询和预览沿用[当前会话](auth.md)，用 `account_id` 核对账号。远端路径从存储根目录算起，使用 `/` 分隔。例如 Bot 使用的 `data/models/v1.bin` 对应远端 `models/v1.bin`。

## 查询、下载和校验

```sh
botzone storage usage
botzone storage list
botzone storage list demo
botzone storage download demo/test.txt copy.txt
botzone storage verify test.txt demo/test.txt
```

- `usage` 返回可用字节数 `available_bytes` 和本机当前账号的待核实上传 `pending_uploads`，包含路径、字节数和原摘要。`list` 省略路径时列出根目录。
- `download 远端文件 本地文件` 只写入新文件，返回字节数和 SHA-256。下载内容仅作数据，不执行。
- `verify 本地文件 远端文件` 在线比对大小和 SHA-256，一致时返回 `verified=true`，不保存副本。

## 文件操作回执

核对 `action`、`account_id`、`remote` 和 `dry_run`。根目录的 `remote` 为空字符串。上传、下载和校验的文件大小与摘要见 `bytes` 和 `sha256`。复制、移动、重命名和删除时，即使只操作一个文件，也要逐项查看 `entries` 中的 `path`、`kind` 及文件的 `bytes` 和 `sha256`。复制、移动和重命名另有完整的目标路径 `target`。

| upload 的结果 | dry_run | uploaded | reused | verified | verification |
| --- | --- | --- | --- | --- | --- |
| 新文件预览 | true | false | false | false | local_only |
| 预览时远端同内容 | true | false | true | true | remote_sha256 |
| 上传并回读一致 | false | true | false | true | remote_sha256 |
| 执行时复用已有文件 | false | false | true | true | remote_sha256 |
| 创建父目录结果不明，文件未发送 | false | false | null | false | unverified |
| 文件可能已发出，结果不明 | false | null | null | false | unverified |

发布前检查 `dry_run=false` 且 `verified=true`，实际上传或复用均可。核对账号、路径、字节数和原始 SHA-256。已有有效回执时无需立即重复下载。下载回执的 `verification=download_digest` 只表示已计算摘要。目录操作的 `verification=plan` 表示预览，执行后按 `verification=tree` 和清单核实。

同一账号的存储写操作在本机串行执行。上传中断时先看 `phase` 和 `error_code`，遇到限流先暂停请求。

- `mkdir` 表示创建父目录时中断，文件尚未发送。查看 `directory`，按 `next_command` 用 `botzone storage list` 列出父目录，父目录是根目录时省略路径。例如 `directory=models/v3` 时，用 `botzone storage list models` 查找 `v3`。目录存在就检查其中的目标文件，已有文件用 `verify` 比对。确认目录或文件缺失时，可以重新预览上传。
- `preflight` 或 `record` 失败也没有发送本次文件，先核对目标及已创建的目录。
- 文件可能已发出时，暂停对该路径及相关目录的写入。查 `botzone storage usage` 的 `pending_uploads`，用原文件和远端路径执行 `botzone storage verify`。只有本地文件、远端文件与原记录一致，才会返回 `reconciled=true` 并解除保护。此时 `uploaded` 和 `reused` 仍为 `null`，无法判断谁上传了文件。若远端文件缺失、摘要不符或证据不足，保留记录并人工核实，不重传。其他中断见[异常恢复](troubleshooting.md)。

## 建目录、上传、复制、移动和重命名

以下命令只预览。核对账号、源、目标、文件指纹和将要创建的目录。只有用户已明确授权本次远端操作时，才在同一终端或任务中给原命令追加 `--apply ACCOUNT_ID`。操作前会重新核对源文件和目标。账号不符时停止。

```sh
botzone storage mkdir demo/archive
botzone storage upload test.txt demo/test.txt
botzone storage copy demo/test.txt demo/backup.txt
botzone storage move demo/test.txt demo/archive/test.txt
botzone storage rename demo/test.txt final.txt
```

- `upload 本地文件 远端文件` 会列出计划创建的父目录。两个文件共用目录时，第一个上传已建好的目录会自动跳过。如果执行时需要新建预览未列出的目录，CLI 会停止，先核对变化再重新预览。
- 已存在且同内容的文件会复用，内容冲突即停止。上传后自动回读校验。内容、路径或复用状态变了须重新预览。
- `copy` 和 `move` 的两个参数都是远端完整路径，先源后目标。`rename` 的第二个参数只填同级新名称。支持文件和整目录，包含空子目录。拒绝覆盖、合并目录或将目录移入自身。
- 复制、移动和重命名都通过本机读取后上传，远端须有足够空间容纳完整副本。移动和重命名在目标回读通过且源未变后逐项删除源。操作期间避免其他程序写入两端。中断可能留下部分副本或尚未移除的源文件，先查两端目录和内容，勿直接重试。

## 删除文件或目录

```sh
botzone storage delete demo/test.txt
botzone storage delete demo/archive
```

1. 先预览。向用户列出 `entries` 中的全部文件和目录，并说明影响同账号使用这些路径的 Bot。根目录不可删除。
2. 单个文件或空目录在用户明确授权后加 `--apply ACCOUNT_ID` 执行。
3. 非空目录须展示完整清单后，单独取得用户对递归删除的确认。确认后用 `botzone storage delete 远端目录 确认码 --apply ACCOUNT_ID`，确认码取自该次预览的 `confirmation`。同一任务对同一远端路径重新预览其他写操作也会使旧删除码失效。确认码失效或账号、路径、内容变化时，重新预览、展示清单并再次确认。
4. CLI 逐项删除并回查，最后只删除已清空的目录。失败时已完成的删除无法自动撤销，请核对剩余内容，勿自动重试。

需要模型的 Bot 应先用新目录上传并核验每个资源，保留旧版本所需的文件。确认源码中的路径对应同一账号下的文件后，再按 [Bot 管理](bot.md)单独预览提交。
