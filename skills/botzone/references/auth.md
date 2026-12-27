# Botzone 本机会话

公开榜单和公开版本不需要账号。本人列表、私有源码、存储、发布预览和线上变更需要登录。在可信终端中运行以下命令。

```sh
botzone auth status
botzone auth whoami
```

`status` 只检查本机，不解密凭据、不联网。`saved` 表示当前用户的状态目录中是否有会话文件，`external` 表示是否设置了 `BOTZONE_COOKIE`。`authenticated` 始终为 `null`。用 `whoami` 确认会话是否有效。

`profile_redirected` 表示是否识别出 Windows 临时目录标记（`#!sandbox.`）。为 `true` 时按 [Windows 与 Codex](usage.md#windows-与-codex) 恢复原环境，不要因 `saved=false` 要求重新登录。为 `false` 仅表示未识别到该标记，仍需核对系统用户和账号。

`whoami` 访问官方管理页，返回已登录的 `account_id`。请与目标账号核对。`AUTH_REQUIRED` 表示未能验证会话，不能据此判断账号名下有没有 Bot。

## 需要登录时

优先复用已验证的会话。`BOTZONE_COOKIE` 优先于本机文件。只要设置了这个变量，CLI 就拒绝重新登录。外部会话失效时，请本人在可信终端取消该覆盖，再用 `botzone auth whoami` 核实原会话。

没有可用会话时，请本人在可信的本地交互终端运行以下命令，按提示输入邮箱和密码。密码输入隐藏，只发往 Botzone 的 HTTPS 登录地址。不要把密码或 Cookie 放进聊天、参数或日志。额外验证由本人完成。

```sh
botzone auth login
```

CLI 在线核实账号后才会保存新会话。Linux 和 macOS 使用 `~/.local/state/crystaskills/botzone.session`，文件未加密，权限为 `0600`。文件必须属于本人，不能是符号链接，凭据目录不能允许其他用户写入。Windows 使用当前用户的 DPAPI 加密，保存在 `%LOCALAPPDATA%\CrystaSkills\botzone.dpapi`。会话可供同一系统用户的其他项目使用。CLI 和浏览器分别登录。

```sh
botzone auth logout
```

这会移除 CLI 保存的本机会话。外部环境变量、服务端会话以及其他客户端仍可能有效。
