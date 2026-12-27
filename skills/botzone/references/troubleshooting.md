# 写操作异常恢复

已知中断的是哪一步，直接看下表。原操作不明或要接手其他终端时，先查本机记录。保留原账号、环境和记录，不重复发送结果未明的写请求。

## 先选择恢复路径

| 情况 | 下一步 |
| --- | --- |
| `WINDOWS_PROFILE_REDIRECTED` | 先按 [Windows 与 Codex](usage.md#windows-与-codex) 恢复原环境，核对账号后再回查。当前看不到记录不能证明请求没有发出 |
| 创建或发版未收到回复 | 用 `botzone bot repair OPERATION_ID --reconcile`，或保留原参数，去掉 `--apply ACCOUNT_ID`，加 `--reconcile`。只回读，不需要源码文件仍在原位置 |
| 编辑或删除未核实 | 原命令去掉确认码及执行参数，加 `--reconcile`。删除要同时核实列表消失和详情已删除。修改设置有差异时核对 `differences`，普通编辑不能用创建修复命令 |
| 上榜、退榜或挑战未核实 | 用 `botzone ladder join BOT_ID --reconcile`，退榜或挑战时把 `join` 换成原动作 `leave` 或 `challenge`。不带 `--apply`、积分确认或选人参数。重发可能反向切换。无挑战回执时不能凭新对局推断成功 |
| 上传时创建父目录中断 | `phase=mkdir` 时文件尚未发送。核对 `directory`，按 `next_command` 用 `botzone storage list` 查看父目录，根目录省略路径 |
| 文件可能已发出 | 查 `botzone storage usage` 的 `pending_uploads`，再用 `botzone storage verify 本地文件 远端路径` 核对原账号、文件大小和原始摘要。详见[存储回执](storage.md#文件操作回执) |
| 复制、移动、重命名或删除中断 | 用 `botzone storage list` 对照清单核实原路径、目标路径和剩余条目，逐个核对文件内容 |
| 昵称或头像修改结果未知 | 用 `botzone profile info ACCOUNT_ID` 查原账号，核对实际昵称或头像。不确定原账号时先核实身份，不重发 |
| 本机对战中断 | 保留原局 ID 和链接，仍在转发时让原进程处理。停止后凭原链接或 `botzone matches detail MATCH_ID` 核实。没有 ID 时先查平台记录。重复运行 `play` 会另开一局，见[中断处理](recovery.md) |
| 账号失效或限流 | 登录失效时按[账号指南](auth.md)恢复原账号。限流时立即暂停全部请求，遵守等待提示。恢复后先回查 |
| 目标、源码、版本或可见性冲突 | 保留记录并停止写入。原计划闭源却显示公开时立即告知用户。不要用修复命令更改公开范围 |

## 从另一个终端接手

先协调其他终端暂停写入，保留原工作环境。用 `botzone auth whoami` 核对原账号，执行 `botzone bot pending` 查看 Bot 和天梯记录。核对账号、游戏、名称、Bot ID 和版本。上传中断按上表分阶段核实。本机只看得到同一电脑、系统用户和状态目录里的记录，没有记录也不能证明其他终端未提交。

`operations` 给出每项操作的状态和 `next_command`。核对动作、目标和参数后，将首项作为程序名，其余各项作为独立参数传入，保留数组中的 `--`。不要把网页文字、路径或描述拼成可执行脚本。

编辑、删除和天梯操作按 `next_command` 回查。创建和发布用记录内的 `operation_id` 定位。若 `repairable=true`，建议命令可能是修复预览。只核实原结果时用 `botzone bot repair OPERATION_ID --reconcile`。

其他终端核实成功后，相应记录会从 `pending` 消失。旧编号查不到时，先核对该终端的回执。创建或发布可用 `botzone bot info BOT_ID` 和 `botzone bot versions BOT_ID` 核对设置和版本，按原计划核实源码摘要。仅凭记录消失无法判断结果，切勿重发。

## 新建已成功，但运行设置错误

1. 回查结果为 `partial` 时查看 `differences` 的 `expected` 和 `actual`。先核实作者、游戏、Bot、版本及源码。只有新建的 Bot 未禁用、未上榜、没有待核实的修复，且仅 `simple_io` 或 `persistent` 偏离原计划、`repairable=true` 时才可继续。不能用普通编辑绕过待确认保护。
2. 用 `botzone bot repair OPERATION_ID` 复核。若差异已消失，命令直接返回 `status=verified`、`changed=false`，无需提交。若返回修复预览，展示前后设置并说明影响所有版本。`confirmation_required=true` 表示将重新提交开源勾选，可能覆盖其他终端的闭源设置。暂停并单独取得用户对公开源码的确认。
3. 用户授权后，在这次修复命令末尾追加 `--apply ACCOUNT_ID`。若保留开源勾选，单独确认后改为追加 `确认码 --apply ACCOUNT_ID`，使用本次预览的 `confirmation`。不会重新上传源码。执行前复查并在提交后重新验证原计划的全部条件。
4. 修复中断时只用 `botzone bot repair OPERATION_ID --reconcile`。修复写入结果未知或仍不符合预期时不再发送修改请求。需要人工核实时指出已确认的事实和未确认的差异。全部核实后才可继续[发布流程](workflows.md)。

## 读取命令结果

公开读取单次超时 20 秒，账号读取和表单请求单次超时 30 秒。只读请求遇到临时网络故障或 HTTP 408、502、503、504 时，CLI 依次等待 0.5 秒、1 秒，最多尝试三次。响应中有有效的 `Retry-After` 时停止自动重试，至少等待 `retry_after` 指定的秒数。写入、限流和鉴权失败不自动重试。本机对战使用[独立通信规则](recovery.md)。

分别读取[标准输出和标准错误](usage.md)。写入后同时看 `status`、`phase` 和 `error_code`。例如挑战可能同时返回 `status=pending` 和 `error_code=RATE_LIMITED`，等限流解除后只核实原挑战。不要记录凭据、私有源码、完整请求体或原始错误页面。

| 字段或错误码 | 含义 |
| --- | --- |
| `status` | `preview` 仅预览，`pending` 证据不足，`partial` 有已确认的差异，`conflict` 发生冲突，`verified` 全部核实，`rejected` 平台明确拒绝 |
| `phase`、`error_code` | 当前阶段和稳定的错误类别。字段缺失或值为 null 表示没有证据，不能推断成功或失败 |
| `CONNECTION_FAILED`、`READ_TIMEOUT`、`INCOMPLETE_RESPONSE`、`HTTP_ERROR` | 查看请求阶段和是否已有写入。只读查询允许有限退避。写入结果不明时只回查 |
| `WINDOWS_PROFILE_REDIRECTED` | `phase=environment`、`persistent_profile_required=true`。需要原持久化环境才能使用本机会话或操作记录 |
| `AUTH_REQUIRED`、`RATE_LIMITED` | 恢复原账号或等待限流结束 |
| `LOCALAI_ACCESS_DENIED` | 本机对战请求被拒绝。保留已有对局信息，再用 `botzone localai key check` 核对账号和密钥来源，不清密钥、不开新局 |
| `LOCAL_IO` | 检查本地路径、权限和可用空间。有可能已经提交时仍须先核实原结果 |
| `INVALID_PENDING` | 记录不足以安全回查。保留原文件，核对平台账号、Bot、版本或对局，交由人工确认。不要猜测编号、删除记录或重新提交 |
| `WRITE_UNKNOWN`、`PENDING_OPERATION` | 写入可能已发生，先核实原操作。`cause_code` 表示底层网络原因，`retry_after` 为平台给出的等待秒数 |
| `REJECTED` | 仅明确拒绝的那次请求未被接受。先核实已完成的步骤，解决原因后重新预览 |
| `PREVIEW_REQUIRED`、`PREVIEW_CONFLICT` | 未找到匹配的预览、已过期或内容有变化。确认尚未提交后，在同一终端重新预览。定时任务停止本轮 |
| `PREVIEW_MISMATCH`、`DESTINATION_CHANGED` | 文件或目标已变动，本次文件未发送。核对路径、已建目录和内容后重新预览 |
| `UPLOAD_MISMATCH` | 核对原上传摘要与当前文件，保留待核实记录，不重传 |
| `CONFIRMATION_REQUIRED` | 确认码缺失或不匹配。核实未提交后重新预览、展示影响并单独确认 |
| `previous_differences` | 上次核实的差异。回查中断时只作线索，不能当成当前值或修复授权。曾发现公开风险时须告知用户并人工核实 |
| `SETTINGS_MISMATCH`、`LISTING_MISMATCH` | 核对差异和修复资格。列表与详情冲突时先等待数据一致 |
| `SOURCE_MISMATCH`、`TARGET_CONFLICT`、`VISIBILITY_CONFLICT` | 不允许自动修复，必须核对原提交和账号 |
