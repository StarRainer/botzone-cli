# 参与开发

## 从源码构建

构建需要 Git 和 [Go 1.27.5 或更高版本](https://go.dev/dl/)。当前迁移分支是 `feat/skill-migration`。在终端中执行以下命令。

```sh
git clone --branch feat/skill-migration https://github.com/StarRainer/botzone-cli.git
cd botzone-cli
go build ./cmd/botzone
```

当前目录会生成 `botzone.exe`（Windows）或 `botzone`（Linux、macOS）。运行 `.\botzone.exe --help` 或 `./botzone --help` 验证，再按[快速开始](README.md#快速开始)查询公开对局。复制可执行文件到同系统、同架构的机器上运行时无需 Go。

若希望在任何目录运行 `botzone`，可以在仓库根目录用 `go install ./cmd/botzone` 安装。把 `go env GOBIN` 的结果加入 `PATH`。如果该结果为空，使用 `go env GOPATH` 下的 `bin` 目录。重新打开终端后运行 `botzone --help`。

## 跟一条命令读代码

以 `botzone matches list game Amazons 5` 为例。

1. [程序入口](cmd/botzone/main.go) 交给 [cli.Run](internal/cli/cli.go) 处理命令树、标准输出、诊断与退出码。
2. [cli/matches.go](internal/cli/matches.go) 注册参数和帮助，校验数量、游标、版本号。命令行参数写错时应在发出请求前返回。
3. [matches.List](internal/matches/matchlist.go) 解析游戏或 Bot 范围，`Recent` 负责翻页、筛选与去重。公开查询按需调用 [game](internal/game) 或 [bot/query](internal/bot/query)。
4. [replay.go](internal/matches/replay.go) 读取回放，[download.go](internal/matches/download.go) 核对已有文件并保存新下载的 JSON。对照 [testsite/pages.go](internal/testsite/pages.go) 的合成页面和 [matches 测试](internal/matches/matches_test.go) 看失败路径。

### 一次修改中断后，谁来核实？

以修改 Bot 设置为例。关键约束是同一笔修改只发送一次，即使上一次请求没有收到回复。

1. [参数解析](internal/cli/write.go) 把 `--apply ACCOUNT_ID` 读进 `ApplyAccountID`。省略它时通常生成预览，带 `--reconcile` 时核实已有记录。两者不能同时使用。
2. [变更入口](internal/bot/changes.go) 读取当前账号和设置，核对预览。只有 `submitChange` 可以发送修改请求。发送前先记录待核实的操作。
3. 断线后，[bot pending](internal/cli/pending.go) 通过 [Bot 和天梯记录汇总](internal/bot/pending.go) 给出 `next_command`。带 `--reconcile` 的请求直接进入[核实流程](internal/bot/confirm.go)，不会再次提交表单。
4. 对照 [Bot 回执测试](internal/bot/changes_test.go) 和 [天梯命令测试](internal/cli/ladder_test.go)。它们模拟响应丢失、检查提交次数，并验证旧的本机记录还能被发现。

文件上传单独由 [storage](internal/storage/upload.go) 管理。若中断发生在创建目录时，先核实目录。文件可能已送达时再比对原始文件的摘要。

## 各包的职责

| `internal/` 下的包 | 修改场景 |
| --- | --- |
| [cli](internal/cli) | Cobra 命令注册、参数、帮助、退出码和输出流 |
| [auth](internal/auth)、[profile](internal/profile) | 登录、账号身份和资料变更 |
| [game](internal/game)、[matches](internal/matches) | 游戏目录、规则、对局列表和回放 |
| [bot/query](internal/bot/query)、[bot](internal/bot) | 查询版本与源码、提交程序、修改设置与恢复 |
| [ladder](internal/ladder)、[storage](internal/storage) | 排名与计分对局、账号文件操作 |
| [localai](internal/localai)、[engine](internal/engine) | 对战转发、本机进程和通信协议 |
| [botzone](internal/botzone) | HTTP、会话凭据、页面解析与通用数据格式 |
| [fileio](internal/fileio)、[state](internal/state)、[operations](internal/operations) | 本机文件、预览与锁、Bot 和天梯共享的待核实记录与冲突检查 |
| [skill](internal/skill) | 项目内安装、比对、备份与恢复 Botzone Skill |
| [testsite](internal/testsite) | 测试专用的合成页面与模拟站点 |

依赖关系按读写职责划分。天梯、回放和本机对战通过 `bot/query` 查询 Bot。Bot 和天梯都依赖 `operations` 做冲突检查，两个业务包无需互相导入。

### 从任务定位文件

| 任务 | 先读这里 | 需要区分的概念 |
| --- | --- | --- |
| 查版本或比较源码 | [版本元数据](internal/bot/query/versions.go) · [版本历史](internal/bot/query/history.go) · [源码和差异](internal/bot/query/source.go) | 同一 Bot 可以有多个版本，版本序号从 0 开始。上榜版本可能早于最新版 |
| 查对手和计分记录 | [候选表](internal/ladder/roster.go) · [选人](internal/ladder/opponents.go) · [计分历史](internal/ladder/history.go) | 名单来自页面，选人还要核实实时排名和资格 |
| 动作中断后查结果 | [发布证据](internal/bot/evidence.go) · [设置修复](internal/bot/repair.go) · [挑战核实](internal/ladder/verification.go) | 远端回执、已核实的结果、需要继续修复的设置是三种不同的信息 |
| 调试本地 Bot | [线上对局转发](internal/localai/play.go) · [本机进程](internal/engine/engine.go) · [协议](internal/engine/protocol.go) | LocalAI 会在平台创建对局。引擎负责读写本机程序，走法送达不明时只能继续查询 |
| 调整存储行为 | [路径约束](internal/storage/paths.go) · [目录](internal/storage/directory.go) · [目录树操作](internal/storage/tree.go) | 重命名只接收新名称，移动接收完整相对路径 |

## 修改命令时

命令帮助、错误提示、代码注释和提交信息使用英文，保留平台与用户原文。

- 同时更新可复制的帮助示例、[命令速查](docs/commands.md)和离线测试。沿用 [CrystaSkills d0c8c48](https://github.com/StarRainer/crysta-skills/tree/d0c8c48592c679e7c5e2b1c23646d1dbc1853900/skills/botzone) 的命令行为。同步更新 [Skill 入口](skills/botzone/SKILL.md)或[对应指南](skills/botzone/references)。
- 命名要能区分账号、Bot、版本和对局。让长请求与 JSON 字段逐行可读。在注释中解释校验依据、平台的特殊行为和失败后可以安全执行的步骤。
- 写操作应覆盖预览、账号不符、提交中断和核实。保留原有记录目录、格式、预览绑定和跨进程互斥。结果未知时不得自动重发。
- 测试只用合成响应、临时目录和本地子进程。不要访问真实 Botzone，禁止把真实 Cookie、密钥、私有源码、下载数据或操作记录放进测试。

## 维护 Botzone Skill

[skills/embed.go](skills/embed.go) 在构建时打包入口、界面元数据和任务指南。安装目录可以独立于源码仓库使用，内部链接应指向包内文件。新增任务先在入口里说明何时使用，再把命令、结果字段和中断处理写进对应指南。不要在 Skill 中复制 CLI 实现。

修改后重新构建，在临时项目里验证首次安装、重复安装和更新。运行 `go test ./skills/... ./internal/skill ./internal/cli` 检查元数据、链接、备份与命令示例。需要验证助手能否选对指南时，按[任务评测题](skills/testdata/discovery.md)在新会话中离线抽查。评测题不会随 CLI 分发。

## 提交 Pull Request

标题采用 `type(scope): summary`，范围可省略，例如 `fix(matches): preserve the replay ID`。

PR 正文可以用中文或英文。请保留 [PR 模板](.github/pull_request_template.md) 中的英文栏目名，在注释外填写。前三项必填，`Results` 选填。

- **Summary** 为什么要改？说明要解决的问题，或实验想回答的问题。
- **Changes** 改了哪里，怎么改的？写明具体的命令、代码包、文档、测试或仓库配置。涉及兼容性时，说明参数、JSON 字段、退出码、本地记录、操作预览或中断恢复流程的变化。
- **Testing** 怎么验证的？写出测试环境、离线验证步骤和检查结果。做实验时说明测量指标和方法。未运行的检查请说明原因。
- **Results**（选填）改动对代码行为、性能、文档或工作流程产生了什么影响？对比改动前后的实际情况。实验结果没有改善、出现退化或尚无定论，也请如实说明。

以下示例展示了如何区分改动和结果，性能数据仅作示意。

| 场景 | Changes | Results |
| --- | --- | --- |
| 性能实验 | 在回放解析器中复用缓冲区。 | 在同一台机器上解析同一批回放，改动前后各运行 10 次，耗时中位数从 120 ms 降至 90 ms。 |
| 文档 | 在 README 的快速开始中补充 PowerShell 命令。 | 现在指南说明了如何在未配置 `PATH` 时用 `.\botzone.exe` 运行当前目录下的程序。 |

请勿提交编译产物。发布包和本地构建应留在 Git 之外。可在仓库根目录用 Bash 运行 `bash .github/scripts/check-artifacts.sh`，检查 Git 跟踪的路径和工作区文件头。如果发现安全问题，请按[安全报告指南](.github/SECURITY.md)私下反馈。

## 本地检查

```sh
go mod download
go mod verify
go mod tidy -diff
gofmt -l cmd internal skills
go vet ./...
go test -count=1 -shuffle=on ./...
```

`gofmt -l` 和 `go mod tidy -diff` 应无输出。在支持竞态检测且有 C 编译器的环境中，再运行 `go test -race -count=1 ./...`。

[离线检查工作流](.github/workflows/ci.yml) 在 Windows、Linux 和 macOS 上安装并启动 CLI，核对帮助、退出码与输出流，然后运行离线测试。Linux 另做模块、格式、静态检查和[跨包覆盖率汇总](.github/scripts/coverage.sh)，并用稳定版 Go 运行竞态检测。

[PR 检查](.github/workflows/pr-check.yml)只读取标题和描述，不执行提交中的代码。[安全检查](.github/workflows/security.yml)使用稳定版 Go 和 `govulncheck` 扫描 Linux、Windows 和 macOS 的代码。它需要访问 Go 漏洞库，独立于离线测试运行。

[原指南的 90 个示例](internal/cli/testdata/commands.jsonl) 用于检查 45 个平台操作的路由和参数。[Skill 示例测试](internal/cli/skill_examples_test.go) 另从内置指南读取命令，验证每个操作都有示例，支持回查的操作也有对应的 `--reconcile` 示例。[写操作测试](internal/cli/write_test.go) 会执行真实处理函数，使用本机模拟站点验证预览、提交中断和核实命令。

## 维护 CI 工具

[工具模块](tools/go.mod)和 [CLI](go.mod) 使用相同的 Go 版本，单独管理 `actionlint` 和 `govulncheck` 的依赖。升级项目的 Go 版本时，请同步更新两个 `go.mod` 文件。在仓库根目录执行以下命令。

```sh
go -C tools mod download
go -C tools mod verify
go -C tools mod tidy -diff
go tool -modfile tools/go.mod actionlint
go tool -modfile tools/go.mod govulncheck ./...
```

最后一条命令检查当前平台。CI 先编译可在运行器上执行的扫描器，再用它检查三个目标平台。

[Dependabot](.github/dependabot.yml) 每周一分别检查根模块、`/tools` 和 GitHub Actions。各自的常规次版本和补丁更新分别打包成 PR，工具升级不会混入 CLI 依赖更新。

手动升级时，先用 `go -C tools list tool` 找到工具的包路径，再运行 `go -C tools get -tool 工具包路径@版本` 和 `go -C tools mod tidy`。检查 `tools/go.mod` 和 `tools/go.sum` 的差异，并重新运行上面的检查。
