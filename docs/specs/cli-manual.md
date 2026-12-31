---
status: active
created: 2026-07-16
updated: 2026-12-29
---

# AgentDeck CLI 目标命令手册

本文档定义 Phase 9 CLI usability、内置 `official` provider baseline，以及
credential-owned provider configuration 的正式命令契约。执行状态以
`docs/status.md` 为准。

## 设计原则

- 命令按资源分组，业务命令最多两层：`provider add`、`credential update`、
  `price status`。
- 资源标识使用位置参数；可变属性使用 flags。
- 不保留旧位置参数形式、`provider credential ...` 或 `usage price ...` 兼容入口。
- 用户使用 provider name 和 credential shorthand；`--credential` 是唯一的 shorthand
  flag。完整逻辑 reference 由 AgentDeck 生成并在 credential 输出中展示，不能由用户
  指定。
- 一个 provider 可以拥有多个命名 credential；同一个 credential 可以绑定一个或多个
  client，同一个 provider/client 也可以绑定多个 credential。
- Provider 只是 credential 的逻辑分组。Endpoint、multiplier 和 client bindings 均归
  credential 所有；provider list/show 只聚合展示 clients 和 credential 数量。
- Credential 只有一个底层创建服务。`provider add` 只是原子编排“创建 provider +
  credential”，当 provider 已存在时则直接新增该命名 credential；`credential add`
  只为已存在 provider 增加 credential，不实现第二套生成、规范化或加密写入逻辑。
- credential value 只通过 TTY 无回显输入或标准输入的一行读取，绝不接受命令参数、
  flag 或环境变量。
- 默认 text collection 使用统一的 `+`、`-`、`|` ASCII grid；usage 报告使用其
  专用的宽度感知 section/row primitives；显式 `--format json` 才输出稳定 envelope。
- 面向人的 text 输出把 instant 渲染为本机时区、精确到秒，并明确标出时区：表格时间
  列在 header 中使用 `FIELD (<zone>)`，detail 与行首时间在值后追加 `<zone>`。JSON、
  NDJSON 和存储继续使用 UTC RFC 3339；不含 instant 的输出不虚构时区，无法解析的
  时间值原样保留。
- `official` 是 Codex 内置 provider，不存入 providers 表，不创建 credential，不访问
  credential vault 或 `auth.json`。

## 全局 Flags

| Flag | 含义 | 是否必填 | 示例 |
| --- | --- | --- | --- |
| `--format text\|json\|ndjson` | 输出格式；`ndjson` 仅允许 `watch` 与 `scan` 事件流 | 否，默认 `text` | `agentdeck scan --format ndjson` |
| `--state-dir <path>` | 显式选择 AgentDeck 状态根；不能绕过安装所有权守卫 | 否；已安装默认 `~/.agentdeck`，未安装默认 `~/.agentdeck-dev` | `agentdeck doctor --state-dir /tmp/ad-state` |
| `--no-color` | 禁用终端颜色 | 否 | `agentdeck doctor --no-color` |
| `--quiet` | 抑制非必要 text 输出；错误和机器输出不受影响 | 否 | `agentdeck usage scan --quiet` |
| `--verbose` | 在 text 输出中保留完整技术 provenance；JSON 始终保留 | 否 | `agentdeck price history --verbose` |
| `--version` | 输出构建身份并退出 | 否 | `agentdeck --version` |
| `-h, --help` | 显示当前命令帮助 | 否 | `agentdeck provider add --help` |

## 安装身份与状态目录

本节对应当前源码及包含本主题的后续发行，不为旧发行补加命令或支持保证。
安装身份由系统账户主目录下
`~/Library/Application Support/AgentDeck/installation.json` 的唯一回执决定，
不是版本号、分支、当前目录或环境开关。回执登记已解析符号链接的可执行文件路径和
`homebrew_cask`、`homebrew_formula`、`make`、`local_app` 中的一种方式。
改 HOME 不改变身份；默认状态目录的 HOME 解析仍沿用原行为。

- 已登记的当前程序默认使用 `~/.agentdeck`；未安装程序（包括直接运行
  `go run`、`dist` 或 DerivedData 中的 App）默认使用 `~/.agentdeck-dev`。
  多个开发构建共用它，schema 不兼容时仍可能 `schema_ahead`；需要分开时使用不同的
  隔离 `--state-dir`。
- 未安装程序不能读取、创建、迁移或锁定真实账户的 `.agentdeck` 及其子路径；
  符号链接、真实根为链接、链接后接 `..` 都不能绕过。指定真实根会返回
  `state_ownership_refused`，而非切换成已安装身份。
- 未安装程序也不能写真实账户内的受管 Codex/Claude、Hook、statusline、OTel 或
  shell 配置；换状态目录并不授予写权限。只读扫描客户端源日志的能力不变，
  `--state-dir` 不是日志源路径的沙箱。
- 文本格式、stderr 为 TTY 且未设 `--quiet` 时，每进程只提示一次
  `note: not the installed AgentDeck (<reason>); using isolated state ~/.agentdeck-dev`。
  显式隔离目录时后半句为 `using state <目录>`；JSON/NDJSON 与非 TTY 不打印提示。
- App 每轮使用内嵌 helper 返回的受保护状态目录，不自行回退到真实目录。
  只有服务于真实状态的安装版 App 持有长期所有权会话；未安装 App 不持有该会话。
  Debug 的 App/Widget 标识、App Group 和偏好域独立。真实双 App 同时运行在本主题中
  获用户明确豁免，已有原生/替身验证不等于该实测已执行。
- 已安装的程序也可能被拒绝：reason 为 `ownership_busy` 时，表示另一个 AgentDeck
  程序正在升级或使用数据，与是否已安装无关。稍后重试即可；一直占用时，退出
  AgentDeck.app，并停止 `agentdeck watch` 或 telemetry 接收端。不需要换程序，也不需要
  去掉 `--state-dir`。
- 只有锁被占用才是 `ownership_busy`。`ownership.lock` 因权限等其他原因打不开或锁不上时，
  reason 为 `ownership_lock_unavailable`：说明锁文件不可用，提示检查当前账户对
  `~/Library/Application Support/AgentDeck/ownership.lock` 的读写权限后重试；不等待，
  也不说有其他程序占用。

### Formula 首次认领与升级

| 命令 | 含义 | 条件与 Flags | 示例 |
| --- | --- | --- | --- |
| `install claim` | 将当前 Homebrew formula keg 登记为状态拥有者；只写回执，不访问数据库或修改客户端配置 | 必须是 `agentdeck` 或 `agentdeck-rc` 的当前 opt 所指 keg；无位置参数 | `$(brew --prefix)/opt/agentdeck/bin/agentdeck install claim` |
| `install claim --takeover` | 显式接管另一个仍存在的安装 | 先退出原 App、停止 watch/telemetry、暂停相关客户端；不会绕过活动所有权会话 | `$(brew --prefix)/opt/agentdeck/bin/agentdeck install claim --takeover` |

首次安装或从没有回执的旧版 formula 升级后，先对选中的程序执行一次认领；RC 把示例
opt 路径中的 `agentdeck` 改为 `agentdeck-rc`。PATH 上的另一个程序不会因此成为拥有者。
成功文本为 `Claimed: this Homebrew formula installation now owns AgentDeck state.`；
JSON 使用 `command: "install.claim"`，data 为
`{"channel":"homebrew_formula","takeover":false}`，请求接管时 takeover 为 true。

后续同 prefix、同 formula 升级时，若旧回执有效、旧 keg 已被清理、当前程序就是新
opt 目标，首次正常状态访问会在排他锁内自动续登；不需要再次 claim。保留旧 keg、
切换 stable/RC 或另一 Homebrew prefix 都不自动续登。续登因占用失败时本次访问会
被拒绝（reason 为 `ownership_busy`），不会悄悄读空的开发数据；停止旧会话后重试。保留旧 keg 但确实需要迁移时，
先停止原拥有者，再对当前 keg 显式 `install claim --takeover`。

### 源码 CLI 与本地 App 安装

```bash
make install
make install FORCE=1
# 仅在决定改换拥有者、且原拥有者会话已退出后：
make install FORCE=1 TAKEOVER=1
make uninstall

make build-macos-release
make install-macos-app
make install-macos-app FORCE=1 TAKEOVER=1
make uninstall-macos-app
```

以上是操作员手动选择的命令，不会因构建、诊断或本手册同步而自动执行。
`build-macos-release` 先构建双架构 CLI helper，再生成默认 MACOS_APP 指向的
Release bundle；`build-macos-app` 默认构建 Debug，不用于这条 Release 安装链。
CLI 的 PREFIX 默认 `$HOME/.local`，BINDIR/DATADIR 默认在其下；自定义后，
升级和卸载继续使用相同路径。App 从 MACOS_APP 发布，APPDIR 默认 `/Applications`，
BIN_LINK 默认 `/usr/local/bin/agentdeck`；也可指定用户可写位置，例如
`APPDIR="$HOME/Applications" BIN_LINK="$HOME/.local/bin/agentdeck"`，后续操作保持一致。
FORCE 仅授权覆盖目标文件，TAKEOVER 才授权改换拥有者，两者不互相替代。

make/本地 App 在排他锁内发布并登记，卸载按原安装 ID 和清理清单匹配后才删除。
`owner_running` 表示会话仍占用，先退出/停止后重试；不是删除锁文件的指令。
旧安装的延迟清理不能删除后来安装。回执/清单缺失或损坏而目标仍在时，
保留目标，通过原安装方式重装修复后再卸载，不能手工删回执来取得删除权限。
公式认领以外的登记/清理命令是安装器内部协议，不作为用户恢复接口。

## Provider

Provider definition 是命名 credential 的逻辑分组。每个 credential 独立持有 endpoint、
成本 multiplier 和 client bindings，并通过 `--credential <shorthand>` 选择。Provider
definition 的 JSON 只包含 aggregate `clients` 和 `credential_count`，不重复 endpoint、
multiplier、reference 或 credential 明细；`provider status` 只通过复数 `credentials`
返回 credential 明细，不再保留单数 `credential` 投影。

Provider、Credential、`run`、`shell` 与 attribution Hook 的客户端域只有 Codex 和
Claude。`provider add|update`、`credential add|update` 的 `--clients` 任一成员、
`provider use`、`credential list` 的 `--client`、`run antigravity --`、
`shell env antigravity` 以及 `usage hook` 的 `antigravity` 都返回各入口现有的
`invalid_argument` 文案并退出 `2`，拒绝发生在配置、凭据或进程副作用之前。
`provider status [name]` 保持两端矩阵。AgentDeck 不为 Antigravity 创建 provider
选择、运行绑定或推断的 provider 行。菜单栏顶栏的 Provider 切换只覆盖 Codex 和 Claude。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `provider list` | 列出 custom 与内置 provider definition；不读取 credential ciphertext | 无命令专属参数 | 无 | `agentdeck provider list` |
| `provider current` | 按 client 显示当前 provider、credential shorthand、选择时间、路由（直连还是经 wrapper）和实际写入的 endpoint；不读取或解密 credential value | 无 | 无 | `agentdeck provider current` |
| `provider show <name>` | 显示一个 provider definition；不检查 credential readiness | `name`：provider name | `name` 必填 | `agentdeck provider show official` |
| `provider status [name]` | 检查全部或指定 provider 的 client、credential readiness 和 active selection；readiness 只检查 secret row 是否存在，不解密 | `name`：可选过滤 | 否 | `agentdeck provider status aigocode` |
| `provider add <name>` | Provider 不存在时原子创建 provider 和 credential；provider 已存在时新增该 credential；相同 metadata 和 secret 已存在时无提示成功 | `--endpoint <url>`；`--clients <list>`；`--multiplier <decimal>`；`--credential <shorthand>` | `name`、`--endpoint`、`--clients` 必填；其余可选 | `agentdeck provider add aigocode --credential codex --endpoint https://api.example.com/v1 --clients codex` |
| `provider update <name>` | 更新一个 credential 的 endpoint、multiplier 或 bindings；未指定字段保持不变，不处理 credential value | `--credential <shorthand>`；`--endpoint <url>`；`--clients <list>`；`--multiplier <decimal>` | `name` 必填；metadata flag 至少一个；credential 唯一时可省略 shorthand | `agentdeck provider update aigocode --credential codex --multiplier 1.2` |
| `provider remove <name>` | 在一个 SQLite transaction 中删除 custom provider、credential metadata 与 ciphertext | 无 | `name` 必填 | `agentdeck provider remove aigocode` |
| `provider use <name>` | 切换 client 到 provider；client 或 credential 唯一时自动推断；`--via` 让本次切换走 provider 的 wrapper URL | `--client codex\|claude`；`--credential <short-name>`；`--config-path <path>`；`--via` | `name` 必填；client/credential 仅在无法唯一推断时必填 | `agentdeck provider use aigocode --client codex --credential work` |
| `provider set-wrapper <name>` | 设置或清除 provider 的 wrapper URL 及其协议声明；只写存储，不切换任何 client | `--url <url>`；`--clear`；`--kind plain\|headroom` | `name` 必填；`--url` 与 `--clear` 互斥且必须二选一；`--kind` 不能与 `--clear` 同用 | `agentdeck provider set-wrapper aigocode --url https://127.0.0.1:8788 --kind headroom` |
| `provider recover` | 检查中断的 `provider use` operations；credential/provider 删除不需要外部 recovery | 无 | 无 | `agentdeck provider recover` |

`provider status` 的 `CODEX ACTIVE` / `CLAUDE ACTIVE` 单元格直接显示 credential
shorthand；未激活以及内置 `official` credential 显示 `-`。指定 provider 的 detail
额外显示逐 client 的 active、credential、selected-at、`ROUTE` 与实际写入的
`ENDPOINT`。`provider list` 增加 `WRAPPER` 列，`provider show` 在配置了 wrapper 时
增加 `wrapper:` 行，`provider current` 增加 `ROUTE` 与 `ENDPOINT` 列；JSON 侧对应
新增可选 `wrapper_url` 字段，以及 selection 上的 `via_wrapper` 与 `endpoint`。

### Provider Wrapper 与 `--via`

Wrapper 是用户自己运行在 upstream 前面的代理（本地或局域网的压缩、日志、路由层）。
它是 provider 拥有的一个可选 URL，不是独立实体，内置 `official` 同样可以配置。

- **每 provider 一个，不按 credential、不按 client 存储**：一个 wrapper 实例对应一个
  upstream 地址；同一实例同时服务两种 client 协议，Codex 追加一次 `/v1`，Claude 直接
  使用 base。
- **归一化规则与 Codex-bound credential endpoint 完全一致**：无论该 provider 实际绑定
  哪些 client，末尾 `/v1` 一律去除，不保留 Claude-only credential 那种末尾 `/v1`。
  归一化会改写你输入的值，而 text 成功输出与 `provider add`/`provider update` 一样
  只说明完成的动作和资源名，不回显存储值；用 `provider show <name>` 或 `--format
  json` 确认实际存下来的 URL。
- **`--clear` 是唯一跳过归一化的路径**：它写入空值表示"没有 wrapper"，而空字符串本身
  不是合法 endpoint。
- **存了 wrapper 不等于会走 wrapper**：路由按每次切换选择，只有 `provider use --via`
  才把 wrapper URL 写进 client 配置。因此插入或移除代理不改变任何存储状态，已配置的
  wrapper 也不会静默影响没有要求它的切换。
- **wrapper 只覆盖 endpoint 字段**：provider 身份、credential、multiplier 和用量归属都
  不变。custom provider 走 `--via` 时仍然写入同一个 credential；`official` 走 `--via`
  时依旧不写 credential，只是让 client 用自己的登录态经代理访问原厂。
- **切换成功后 stderr 打印一行 effective route**（`effective route: <client>
  direct|via wrapper, endpoint <url>`；`official` 直连时为 `no endpoint written`）。
  它只是提示信息：不改变 exit status，不进入 stdout 的 JSON envelope，`--quiet` 下不
  输出。因为写入之后，client 配置本身无法区分直连与经过代理。
- **`--via` 但该 provider 没有配置 wrapper 时命令失败**，且在触及任何 client 配置文件
  之前就失败。
- **`--kind` 声明这个 wrapper 说什么协议**：`plain`（默认）或 `headroom`。AgentDeck
  看不到 wrapper 到底是什么、也从不去探测它，所以协议只能由你明说，不会从 URL 猜。
  声明为 `plain` 与不声明完全等价，在任何命令的输出里都无法区分——`wrapper_kind`
  只在非默认时出现在 JSON 里，文本里也只在非默认时以 `wrapper: <url> (headroom)`
  的形式标注。
- **`set-wrapper` 是整体设置，不是部分更新**。它没有部分更新形式（本 CLI 里承担
  修改语义的是 `provider update`），因此省略 `--kind` 等同于把声明设回默认，和第一次
  设置时省略它是同一回事。当这次调用因此覆盖掉了一个**非默认**的既有声明时，stderr
  会打印一行提示，点明被替换掉的旧值：

  ```text
  advisory: wrapper kind reset to plain (was headroom); pass --kind headroom to keep it
  ```

  它遵循与其它 advisory 相同的规则：只进 stderr，不进 JSON envelope，不改 exit
  status，`--quiet` 下不输出。首次设置、`plain` → `plain`、`headroom` → `headroom`
  以及 `--clear` 都不触发——`--clear` 本来就是你明确要求移除整个 wrapper。

```bash
agentdeck provider set-wrapper aigocode --url https://127.0.0.1:8788
agentdeck provider set-wrapper aigocode --url https://127.0.0.1:8788 --kind headroom
agentdeck provider use aigocode --client codex --via
agentdeck provider set-wrapper official --url https://127.0.0.1:8788
agentdeck provider use official --client claude --via
agentdeck provider set-wrapper aigocode --clear
```

### Project Attribution

把 wrapper 声明为 `headroom` 只是允许项目归属；某个 client 只有在最新一次
`provider use --via` 仍指向该 provider 当前的 Headroom wrapper 时才 eligible。
项目值是当前目录经过安全 percent-encoding 的 basename，不写入 AgentDeck 数据库
或 client 配置。用户已经设置的 attribution 值优先。

直接启动的 Codex 或 Claude CLI 可以通过 managed shell integration 归属；GUI app
启动不在保证范围内。安装 binary 或 command completion 不会配置 shell integration，
package uninstall 也不会修改 startup file。

#### 配置、检查与移除

通常无需单独 setup：成功的交互式 text `provider use --via` 在至少一个 client
变为 eligible、stderr 是 TTY、未使用 `--quiet`、JSON/NDJSON、
`--no-shell-setup`，且用户没有拒绝时，会为当前使用中的 shell 自动配置。
非 TTY、`--quiet`、JSON/NDJSON 或 `--no-shell-setup` 都不会写 startup file。
自动配置失败不回滚已经成功的 provider switch，只改为提示手动 setup。

也可以显式管理：

```bash
agentdeck shell setup [bash|zsh|fish] [--rc <path>]
agentdeck shell status [bash|zsh|fish] [--rc <path>]
agentdeck shell remove [bash|zsh|fish] [--rc <path>]
```

无参数命令覆盖所有 in-use shell：默认 startup file 已存在，或它就是当前 invoking
shell。当前 shell 即使 startup file 不存在也会被包含；仅仅安装了另一个 shell
不会创建它的文件。zsh 使用 `${ZDOTDIR:-$HOME}/.zshrc`，fish 使用
`${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish`；bash 根据 invoking shell
是否为 login shell选择 `.bash_profile` 或 `.bashrc`，同时纳入已经存在的 Bash
startup file。显式 shell 只处理该 shell；非默认路径只能作为唯一目标。
`--shell <bash|zsh|fish>` 与 positional shell 等价；`--rc <path>` 选择
非默认 startup file，因此要求单 shell 操作。

`setup` 幂等安装 AgentDeck-owned block；合法旧版本可升级，相同 block 报
`unchanged`，重复、截断、被编辑或 hash 无效的 region 会拒绝覆盖。
`status` 只读，分别报告：

- 持久配置：`absent`、`configured`、`modified`、`invalid`；
- 当前会话 JSON：`active`、`inactive`、`inherited_from_ancestor`；text 将最后
  一种显示为 `inactive (marker inherited from ancestor shell)`；
- 每个 client 的 route 资格及原因；
- negative-gate marker 与当前资格是否一致。

显式检查一个 startup file 缺失的 shell 仍返回该 shell 的一个 `absent` 结果。
`remove` 只删除校验通过的 AgentDeck-owned block，保留 startup file 其他每个
字节和独立的 completion block；不存在时幂等成功，被编辑或 invalid 时拒绝自动
删除。它打印的当前会话停用命令在函数存在或不存在时都安全。无参数多目标操作逐项
报告并继续处理，成功目标会保留，任一失败使整体失败。

`shell remove` 还记录“不再自动配置”；后续 eligible switch 不会重装。
显式 `shell setup` 清除此选择。

#### Presence guard 与调用成本

受管 block 在生成函数前检查 AgentDeck 是否仍在 `PATH`：bash/zsh 使用
`command -v agentdeck >/dev/null 2>&1`，fish 使用 `type -q agentdeck`。
binary 不存在时 block 静默惰性，Codex/Claude 继续解析到真实 client；因此 package
uninstall 后留下的 block 不会破坏新 shell。仅 binary 缺失被静默处理；找到
AgentDeck 后若生成或 source 失败，错误仍然可见。

wrapper 先检查 `<state-root>/project-attribution.enabled`。marker 不存在时直接
调用真实 client，不启动 AgentDeck。marker 存在时，每次 client 调用多启动一个
AgentDeck resolver 进程并执行一次只读数据库打开，然后仍完整检查该 client
是否 eligible。在实测的 Intel macOS 26.6 主机上，这条路径每次增加约
0.1–0.2 秒；这是环境相关量级，不是性能保证。marker 是机器本地派生状态，不进入
portable backup；restore 后缺失是合法状态。provider switch 在 selection commit
后 best-effort 刷新 marker；刷新失败不回滚或弄失败已完成的 switch，missing/stale
状态继续由 `shell status` 和 `agentdeck doctor` 诊断，后续成功刷新才会重建。

#### Resolver 与兼容入口

`agentdeck shell env <codex|claude>` 是受支持的 resolver。eligible 时 stdout
只输出最终环境变量值；route 不 eligible、状态不可读或没有项目值时 stdout 为空、
退出码为 `0`。不支持的 client 使用标准参数错误。

`agentdeck shell-init <bash|fish|zsh>` 是隐藏但仍可调用的兼容原语，只向 stdout
输出 `codex` 和 `claude` 函数；单独运行不会安装、激活或写文件。bash/zsh 可用：

```bash
eval "$(agentdeck shell-init bash)"
```

zsh 将参数换为 `zsh`；fish 3.4 或更新版本使用：

```fish
agentdeck shell-init fish | source
```

持久配置应使用 `agentdeck shell setup`。该隐藏命令不能删除：受管 block 动态
调用它以便升级 binary 而无需重写 dotfile，生成 wrapper 与旧 block 仍调用其
resolver alias，而且 `v0.2.1-rc.1` 已通过 Homebrew RC 与手册发布手工 source
方式。隐藏的 `shell-init --project-environment <client>` 在这些消费者消失前
必须与 `shell env <client>` 保持逐字节等价。

#### 生效方式与 route advisory

有三种生效方式：

1. `agentdeck run codex -- ...` 和 `agentdeck run claude -- ...` 为其启动的
   child process 注入。Codex 使用 `HEADROOM_PROJECT` 与受管
   `env_http_headers` mapping；Claude 使用 `ANTHROPIC_CUSTOM_HEADERS`。
2. managed shell function 在每次 client 启动时按当前目录和当前 route 动态
   resolver；不 eligible 或读取失败时不注入但仍原样启动真实 client。
3. 用户可以自己维护 project-scoped settings，例如
   `.claude/settings.local.json`；AgentDeck 只提供 recipe，不创建或修改它。

```json
{
  "env": {
    "ANTHROPIC_CUSTOM_HEADERS": "X-Headroom-Project: my%20project"
  }
}
```

`my%20project` 替换为目录 basename 的 percent-encoded 值；已有 custom headers
必须保留，并用换行追加。Claude app 是否读取该 settings、何时需要重启由 Claude
决定，AgentDeck 不作保证。

`provider use` 的 attribution advisory 只写 stderr，`--quiet` 下抑制，不进入
JSON，也不改变退出码：

- 切入 eligible route 且 integration 已配置：说明归属已生效、新 shell 已持久，
  并给出当前 shell 激活命令；
- 切入 eligible route 但未配置：提示一次 `agentdeck shell setup`；
- 从 eligible route 切出且 integration 已配置：说明函数仍安装但立即停止注入；
- 其他组合不输出 attribution advisory。

`provider set-wrapper` 的提示只说明机制前提：eligible route、派生 marker 与已配置
shell integration；仅修改 wrapper metadata 不会被表述为“归属已经生效”。

协议背景见 Headroom 的
[project attribution issue](https://github.com/headroomlabs-ai/headroom/issues/802)
与
[v0.27.0 release note](https://github.com/headroomlabs-ai/headroom/releases/tag/v0.27.0)。
这些第三方链接只出现在本手册；命令 advisory 只链接 AgentDeck 自己的文档。
### 客户端切换提示（stderr）

切换成功后，除 effective route 外还会在 stderr 打印客户端对应的提示行，前缀
`advisory:`。

- **Codex 生效提示（每次 Codex 切换都有）**：AgentDeck 只修改磁盘上的 Codex
  配置文件，无法更新运行中 client 已经加载的配置。提示建议新建 Codex 会话或重启
  正在运行的会话，以确保本次切换生效。它不声称 Codex 会实时重载 provider 配置，
  也不套用下述 Claude 特有的实时读取或冲突凭据语义。

Claude 切换还会打印：

- **重启提示（每次 Claude 切换都有，按方向区分文案）**：AgentDeck 没有任何单个会话
  的鉴权状态，无法知道某个正在运行的会话此刻是否已经持有 key。因此提示按“本次完成
  的选择是否携带凭据”分两种保守文案，而不是笼统声称切换已经生效：
  - 完成的选择携带凭据时：只有一个未持有 key 就启动的会话可能实时采用它；已经用某
    个 key 完成鉴权的会话在重启前仍保持原 key。
  - 完成的选择不携带凭据时：删除 key 不会让已经持有它的会话重新鉴权，其他配置项是
    否被采用在重启前无法确定。
  两种文案都建议重启正在运行的 Claude 会话；它们只声明 AgentDeck 能确认的边界，不
  对某个具体正在运行的会话下结论。
- **冲突凭据源提示（仅在切换到 `official` 时）**：`env.ANTHROPIC_API_KEY` 与
  `apiKeyHelper` 是 AgentDeck **不拥有**的字段，但 Claude 会优先采用它们，从而覆盖
  `official` 选择。存在其中任意一个时，AgentDeck 照常完成切换，并报告是哪个字段
  造成冲突——只报告字段名和文件路径，**永远不打印字段值**，也**绝不删除**这些字段
  来让自己的选择"获胜"。哪些取值才算"配置了凭据"见下方检测边界。

所有提示与 effective route 行遵循同一套规则：只走 stderr，不进入 stdout 的 JSON
envelope，不改变 exit code，`--quiet` 下不输出。Claude 设置文件读不到或不是合法
JSON 时，只丢掉冲突提示，不会让已经成功的切换失败。

**检测边界（没有提示 ≠ 没有冲突）**：

- **只检查 AgentDeck 管理的那一个 Claude settings 文件**——`~/.claude/settings.json`，
  或 `--config-path` 指定的文件——里的 `env.ANTHROPIC_API_KEY` 与 `apiKeyHelper`
  两个字段。**其它来源一概不在检测范围**，包括：shell 导出的环境变量
  （`export ANTHROPIC_API_KEY=...` 同样会被 Claude 采用并覆盖 `official` 选择）；
  以及 Claude 可能读取的其它 settings 作用域（具体清单以 Claude 官方文档为准）。
  AgentDeck 只写、也只读它管理的这一个文件。
- 冲突提示**只针对切换到 `official`**。切换到 custom provider 时，即使
  `env.ANTHROPIC_API_KEY` 与 AgentDeck 写入的 `env.ANTHROPIC_AUTH_TOKEN` 同时存在
  也不提示；两者会以不同的 header 一起发出，最终哪个生效取决于上游服务。
- 只有**非空字符串**才算配置了凭据。`null`、空字符串、布尔、数字、对象、数组都不
  提示：这两个字段对 Claude 都是字符串语义，其他形态要么为空、要么是错误配置，
  取不出凭据。纯空白（如 `" "`）算非空，会提示——Claude 会真的拿它去认证并失败。

### `provider add` Flags

| Flag | 含义 | 是否必填 | 默认值或推断 | 示例 |
| --- | --- | --- | --- | --- |
| `--endpoint <url>` | 当前 credential 的 base endpoint | 是 | Codex-bound 输入末尾可带 `/v1`，存储时自动去除；Claude-only 输入保留末尾 `/v1` | `--endpoint https://api.example.com/v1` |
| `--clients <list>` | 当前 credential 绑定的 clients，逗号分隔 | 是 | 无 | `--clients codex,claude` |
| `--multiplier <decimal>` | 当前 credential 的成本倍率，必须为非负有限十进制 | 否 | `1` | `--multiplier 0.8` |
| `--credential <shorthand>` | Credential shorthand；不是 reference | 否 | `default`；完整 reference 始终生成 `<provider>-<credential>-ref` | `--credential work` |

同一 provider 下添加不同 credential：

```bash
agentdeck provider add sssaicode \
  --credential claude \
  --endpoint https://claude.example/v1 \
  --clients claude

agentdeck provider add sssaicode \
  --credential codex \
  --endpoint https://codex.example/v1 \
  --clients codex \
  --multiplier 0.4
```

第一条命令创建 provider 和 `claude` credential，完整 reference 为
`sssaicode-claude-ref`。第二条命令自动识别 provider 已存在，仅新增 `codex` credential，
完整 reference 为 `sssaicode-codex-ref`。每条命令只为待新增 credential 提示一次 token。
若同名 credential 的 metadata 和 ciphertext 已完全存在，命令不提示 token 并成功返回；若
metadata 不同，提示使用 `credential update`；若 ciphertext 缺失，提示使用
`credential update --rotate`。

Endpoint 根据 credential bindings 规范化：只要 credential 绑定 Codex，输入末尾的
`/v1` 就会从存储值中自动去除，写入 Codex config 时再精确追加一次；Claude-only
credential 的末尾 `/v1` 保留。因此 Codex 用户可传 Claude 风格 base endpoint，也可传
已经以 `/v1` 结尾的地址，最终都不会产生 `/v1/v1`。Endpoint 必须包含 scheme 和
host；带 userinfo、query string 或 fragment 的地址会被拒绝，避免把 token 等敏感参数
混入 metadata 或生成语义不明确的客户端地址。

这里不存在两套 credential 来源：

- `provider add` 既可创建 provider 和首个 credential，也可在 provider 已存在时新增
  `work`、`personal` 等 credential。
- `credential add` 只能引用已经存在的 provider；它提供显式的 credential 资源入口。
- 两条命令调用同一个 short-name/reference 规范化、冲突检查、无回显输入和加密写入实现。
- Provider、credential metadata 与 AES-256-GCM ciphertext 在同一个 SQLite transaction
  中一起提交或回滚；不存在外部 secret compensation。

### `provider use` 推断规则

1. `official` 支持 `--client codex` 与 `--client claude`，不接受 `--credential`；省略
   `--client` 时默认 Codex。Codex 直连切换时设置
   `[model_providers.custom].name = "official"`，并移除 `base_url` 与
   `experimental_bearer_token`。缺少 custom table 或 `name` 时自动补齐，其他 TOML
   字段、注释和顺序保持不变。Claude 直连切换移除 `env.ANTHROPIC_BASE_URL` 与
   `env.ANTHROPIC_AUTH_TOKEN`，保留 `env` 对象和其余所有字段。两个 client 走 `--via`
   时写入 wrapper URL，仍然不写 credential。
2. Custom provider 只支持一个 client 时省略 `--client`；支持多个时必须指定。
3. 指定 client 只有一个适用 credential 时省略 `--credential`。
4. 同一 provider/client 有多个 credential 时必须填写短名称。
5. `--config-path` 只用于非标准安装；标准路径和受管备份自动解析。

```bash
agentdeck provider use official
agentdeck provider use aigocode --client codex
agentdeck provider use aigocode --client codex --credential work
```

## Credential

Credential shorthand 在一个 provider 内唯一。完整 reference 始终是
`<provider>-<credential>-ref`，包括默认 shorthand `default`，且不包含 client。用户通过
`<provider>` 和 `--credential` 操作；不存在 `--name` 或可传入 reference 的 flag。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `credential list [provider]` | 列出 credential metadata、client bindings 和 readiness；只检查 secret row，不返回或解密 value | `provider`：可选；`--client <client>`：可选过滤 | 无 | `agentdeck credential list aigocode --client codex` |
| `credential show <provider>` | 显示一个命名 credential 的完整 reference、endpoint、multiplier、bindings 和 readiness，不返回 value | `--credential <shorthand>` | `provider` 必填；shorthand 默认 `default` | `agentdeck credential show aigocode --credential work` |
| `credential add <provider>` | 为已存在 provider 新增命名 credential，读取一次 token，可同时绑定多个 clients | `--credential <shorthand>`；`--endpoint <url>`；`--clients <list>`；`--multiplier <decimal>` | `provider`、`--endpoint`、`--clients` 必填；shorthand 默认 `default`，multiplier 默认 `1` | `agentdeck credential add aigocode --credential work --endpoint https://api.example.com --clients codex,claude` |
| `credential update <provider>` | 更新 endpoint、multiplier、client bindings，并可原子轮换 token | `--credential <shorthand>`；`--endpoint <url>`；`--clients <list>`；`--multiplier <decimal>`；`--rotate` | `provider` 必填；shorthand 默认 `default`；四个更新 flag 至少一个 | `agentdeck credential update aigocode --credential work --multiplier 0.8 --rotate` |
| `credential remove <provider>` | 在一个 SQLite transaction 中删除命名 credential metadata 与 ciphertext，不删除 provider definition 或客户端配置 | `--credential <shorthand>` | `provider` 必填；shorthand 默认 `default` | `agentdeck credential remove aigocode --credential backup` |

`credential update --rotate`、`credential remove` 与 provider 删除都依赖 SQLite
transaction 原子性，不创建 provider-removal operation 或 recovery secret。即使 provider
已用于历史 usage，也允许删除 live definition、credential metadata 与 ciphertext；历史
归因继续使用不可变 selection snapshot。

### 多 Credential 用例

同一个 provider/client 使用多个账号：

```bash
agentdeck credential add aigocode --credential work --endpoint https://api.example.com --clients codex,claude
agentdeck credential add aigocode --credential personal --endpoint https://api.example.com/v1 --clients codex
agentdeck provider use aigocode --client codex --credential work
agentdeck provider use aigocode --client codex --credential personal
```

生成的 reference 示例：

```text
default  -> aigocode-default-ref
work     -> aigocode-work-ref
personal -> aigocode-personal-ref
```

如果 `work` 同时绑定 Codex 和 Claude，token 只加密存储一次，两端复用同一 ciphertext。

## Usage

`usage stats --interactive` 的选中行 Detail 使用带显式语义角色的结构化字段；
token、cost、session、success、warning、error 和 neutral value 使用一致的终端色彩，
no-color 模式保留相同标签、值、顺序和状态。已在选中行出现或为空、零值、
`unknown`、`unavailable` 的可选字段不重复展示，但 pricing、partial、stale、warning
和 error 状态始终保留。标准化后没有 field 或 required note 时不渲染 title-only 空
Detail，并立即把高度归还给列表；
宽度不足以保持两列可读时自动改为单列标签/值。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `usage scan` | 增量扫描本地 Codex、Claude（含 compact 伴随记录）和 Antigravity 用量来源 | 无 | 无 | `agentdeck usage scan` |
| `usage summary [daily\|weekly\|monthly]` | 默认扫描后汇总全部历史，或按本机时区快捷查看今天、本周（周一开始）、本月 | 可选周期位置参数、`--no-scan` | 否；`--no-scan` 直接使用已存聚合 | `agentdeck usage summary weekly --no-scan` |
| `usage stats` | 默认扫描后输出 KPI、趋势、封顶模型列表、cache hit、client/provider 占比、均值、峰值、计价覆盖和 activity，并在非交互 text 中加入 Work Kind、Workflow、Tooling；`--interactive` 显式打开不含 work signals 的只读 TTY viewer；`--activity` 的 `MODEL ACTIVITY` range 在 text 中使用本机时区并在值后标出 | `--period`、`--from/--to`、`--group-by`、`--metric`、`--client`、`--model`、`--provider`、`--activity`、`--no-scan`、`--top`、`--interactive` | 默认 `7d/auto/tokens`；日期必须成对；`--provider` 接受精确 runtime provider 名称且不做枚举校验；`--activity` 必须与 `--model` 同用；`--no-scan` 直接使用已存聚合；`--top` 必须为非负整数，不传使用各区块默认封顶，`0` 还原未封顶完整文本列表，正整数 N 统一覆盖该次输出的封顶值；`--interactive` 仅允许 text、TTY stdin/stdout、非 dumb TERM 且至少 48x10 | `agentdeck usage stats --provider official --no-scan` |
| `usage signals` | 默认同步扫描后读取持久化 Work Signals 派生，按同一 scope 展示 Activity、Workflow、Tooling；扫描失败时返回上次已提交数据并标记 `partial: true` / `scan_incomplete` | 复用 `--period`、`--client`、`--format`、`--no-color`；新增可重复 `--kind`，以及 `--sub`、`--activity`；没有 `--top` 或 `--no-scan` | 每次报告前都尝试扫描，没有 stored-only 模式；`--kind` 选择模块；`--activity` 接受 category 或 subcategory、隐含 `--sub`、让三组模块使用同一批 turns，并在过滤 scope 内重算 share 而不改变绝对 cost/event | `agentdeck usage signals --period 7d --client codex --kind activity --sub` |
| `usage sessions` | 展示各会话的自身 token、成本和计价状态。Codex 文本按已验证的树展示分项，JSON 保留平面会话行；窄终端将次要 token 放到续行，`FIRST`/`LAST` 使用列名标出的本机时区 | 无 | 无 | `agentdeck usage sessions` |
| `usage diagnose` | 展示 source、event、session、run、价格覆盖和 attribution 诊断 | 无 | 无 | `agentdeck usage diagnose` |
| `usage rebuild` | 逐 source 原子重建 usage metadata；缺失源保留已入库用量，失败源保留旧数据并返回 partial warning，缺失源的归位留给下一次扫描 | 无 | 无 | `agentdeck usage rebuild` |

`usage stats|signals --client` 接受 `codex`、`claude`、`antigravity`。Antigravity
读取物理 home 下 `.gemini/antigravity-cli`（CLI）、`.gemini/antigravity`（App 2.0）、
`.gemini/antigravity-ide`（IDE）三个原生根，逐级拒绝链接、越界、错误类型以及由
`GEMINI_HOME`、`ANTIGRAVITY_*`、`AGY_*` 改道的根。每个根以只读快照显式列读取
`conversation_summaries.db`，主库与现存 `-wal`/`-shm` 同样准入，不创建侧车也不
checkpoint，活跃库缺可信侧车时记为暂不可读。调用来自
`<app-data-dir>/brain/<id>/.system_generated/logs/transcript.jsonl`，主日志不可用且
形状可识别时使用同目录 `transcript_full.jsonl`，也可从它恢复主日志的破损行。
实际提供恢复记录的备用日志参与用量和会话游标，仅修改该备用日志也会触发两端重读。
物理 home 下 `.t3/userdata/providers/antigravity/<实例目录>/antigravity-acp` 的
T3 ACP 根内白名单文件（`conversation_summaries.db` 及侧车、两种获准日志和补全所需
会话库）同样是来源（不读 `T3CODE_HOME` 改道位置，不将实例目录名写入派生记录或输出）；
白名单外的内容与独立 Gemini CLI 的顶层设置与凭据仍不是来源。

2026 年 11 月中旬之前的客户端写 `PLANNER_RESPONSE` 时不带模型名，更早的连 Token 数也
不带。客户端在 `<app-data-dir>/conversations/<id>.db` 的 `gen_metadata` 表里为每次响应
另存一条生成记录，含模型与三项 Token 数。日志里不完整的响应按步骤号从这条记录补全：

- 日志带齐三项可用 Token 数但缺少可识别模型名时，三项数值完全相同且该步骤各次出现的
  明示名字均相容，才取生成记录的模型名。
- 日志省略全部三项 Token 字段时，须先成功核对整份日志，包括游标前、重复步骤和实际恢复
  至少一条破损记录的备用日志。缺少对应生成记录的带数响应不阻止核对。存在部分、无效、
  溢出、有争议或不一致的数值，或核对无法完成时，不补数。
- 选定日志和用于恢复的备用日志中，同一步的任何明示异名都阻止该步补全。获准跨根副本按
  步汇总，证据冲突时跳过补全并报告冲突。选定日志超过 256 MiB 时跳过补全，存在获准
  跨根副本时以冲突提示无法核对一致性。

扫描按需以不跟随链接的方式复制主库、现有 `-wal` 与 `-shm`，复制前后核对这三个路径及
`-journal` 的身份、大小、时间与缺失状态。存在回滚日志或文件有变化时放弃补全。扫描只查询
普通 `gen_metadata` 表中实际保存的 `data` BLOB 列，跳过损坏、重复字段互相矛盾或 Token
总数溢出的记录。会话库不在监听范围。暂时失败时保留检查点，失败快照变化后用量和会话
重读日志。主机创建或写入私有副本失败时，同一数据库观测还会在下一轮重试一次。跨根副本
变化也会触发两端重读。库缺失、过大或形状不识别时继续正常增量扫描。库缺失或暂不可读时
若触发重放，只要已证实的前缀和恢复证据保持一致、扫描未报告冲突且后续记录未提供可识别
模型，会话索引保留前缀已有的模型。
已知内部代号按映射解析，未知代号在生成记录通过核对并提供名字时才替换。重放保留已确认的
名字、数值及与该调用绑定的兼容计价选择。已接受的请求模型也用于关联无名工具，包括
同次扫描中先出现工具、另一条未带工具的记录才提供模型的情况。

每个有效 `PLANNER_RESPONSE` 按 `conversation_id` 与 `step_index` 计一次，跨根副本、
主备交接与重放不重复；`CHECKPOINT` 的汇总不进入用量。普通输入为 `input_tokens`、
缓存读取为 `cache_read_tokens`、输出为 `output_tokens`、缓存写入为 0，逻辑输入与
上下文档位取普通输入加缓存读取，各组件只计价一次。工具按 `read`、`edit`、`bash`、
`mcp`、`other`（含 planning 与 delegation 证据）派生工作信号，原始参数、命令、路径和
结果不保存。来源经 `agy conversations clean|compact` 或手工删除后，只有全部获准位置都
确认消失才移出会话索引，已确认的历史用量与计价证据保留。

计价先查完整 slug 与现行显式别名，未命中时只去掉一次末尾推理档位
`-low|-medium|-high|-xhigh|-max|-thinking` 再查；档位不当作 speed tier，内部 ID 只按完整 ID
或显式别名定价。用户指定的别名 `gemini-flash-worker-agy` 对应 `gemini-flash-latest`、
`gemini-pro-orchestrator-g1-pro` 对应 `gemini-pro-latest`，按名称映射两个 Antigravity
代理名；这是用户 2026-12-07 的决定。`gemini-3.1-pro` 对应价目表中的 `gemini-3.1-pro-preview`。`doctor --full` 的
`unpriced_models` 只统计价目里没有价格的模型；仍无可用模型名的用量不算在内，
另以信息项 `model_not_recorded` 报告事件数，状态为 `ok`、没有恢复命令。2026 年 11 月
中旬之前的 Antigravity 日志不带模型名。账单通道默认为 `personal_subscription` 并显示 API 等价金额；只有绑定该调用的
原生证据证明 `modelProvider == "gemini"` 时才是 `api_key`。当前设置、mtime 与 AgentDeck
Provider 选择不是历史证据。ChatGPT 订阅政策只用于 Codex 调用，无可信费率的模型保留
用量并列入 `unpriced_models`。

#### Codex 响应归属

扫描根据 rollout 的首条有效 `session_meta` 确定执行线程，优先用 `payload.id`，
旧记录缺少该字段时用 `payload.session_id`。fork 中可验证的本地请求各计一次，
继承段从归属前排除。逐个响应优先用可验证的 `token_usage_record`，只有旧
`token_count` 时沿用可验证的累计差分或单次用量。已配对的双写和压缩记录只入账一次。

只有发起方有证据的 Guardian 响应计入该子树的 `GUARDIAN` 和全局用量。补齐同一响应、
发起线程和发起轮次的关联证据后，账本按发起线程键保留一笔，把小计归到实际执行的
子会话。仅归位时请求数和 token 不变，新增计价依据可改变这笔请求的已知金额和覆盖状态。
查看全局总用量时使用 `usage summary`，其中也计入已测的 Guardian 开销。

#### 用量成本

`usage summary`、`usage stats`、`usage sessions` 和 `session show --tokens`
显示一个金额。可计价调用全部相加。有缺项时显示 `≈` 和已计算金额。没有可计价
调用时显示 `Unavailable`。金额显示两位小数，正额不足一分时显示 `<$0.01`。
空范围和已计价的免费调用显示零。峰值和占比使用可计价金额。

JSON 的 `pricing.cost` 以十进制字符串返回金额，`status` 为 `complete`、`partial`
或 `unavailable`。完整时有 `amount`，部分时读 `known_amount`。
`pricing.unpriced_models` 列出整笔或部分组件缺价的模型。旧名 `api_equivalent` 与
`pricing.cost` 同值。显示成本为基准金额乘以已确认路由的倍率，路由不确定时采用
1。 `provider_cost`、`known_provider_cost` 保留既有归因条件。

Claude 用量扫描也读取会话目录下 `subagents/model-calls/*.jsonl.record` 中的
compact 调用。普通助手日志和伴随记录若证明是同一请求，只计一次。证据不足时保留
已计用量，待核实后再决定是否补计。所有客户端已计的用量在删除来源后仍保留。
升级后第一次用量扫描会检查仍在磁盘上、可发现的伴随记录，仅按需要补读相关普通日志。
无法从现存记录核实的历史调用不会补计。详见
[用量采集与归因](cli-design.md#usage-collection-and-attribution)。

`usage scan` 与 `usage rebuild` 的 JSON 计数：

| 字段 | 含义 |
| --- | --- |
| `files` | 本次扫描的 source files |
| `imported` | 首次插入的唯一 usage event 键。Claude 等量接管时新建的助手事件键也计入，该请求的实际用量不增加 |
| `updated` | 已存在 event snapshot 被更新的数量 |
| `ignored_non_usage` | 合法非用量记录。Claude 伴随文件中的非模型调用记录，以及无用量或用量为零的返回也计入 |
| `unsupported_usage` | 看似用量但缺少必要证据或格式不受支持的记录，也含新报告的 Claude compact 重叠待核计数 |
| `malformed` | 本次用量扫描跳过的无效完整 JSON 行。Antigravity 从备用日志补回的行不计入 |
| `source_resets` | 截断或内容替换引发的源重扫次数。同内容压缩、解压以及内容未变化的显式 rebuild 不计入 |
| `replaced` | 本次改动过的已存在 event 数（即 `updated` 计入的那些），加上因内容重置、解析器版本变化或强制重建而从头重读的、已有检查点的 Codex 与 Claude 来源数；Antigravity 来源只经被更新的 event 计入。Claude 伴随文件正常追加时即使整读，来源本身也不因此计入 |
| `unsupported` | 不是各分类的总和。Codex 与 Claude 的记录只在 `unsupported_usage` 增加时同步加一，两者对这两个客户端相等；`ignored_non_usage` 和 `malformed` 的记录不计入。Antigravity 每遇到一条缺少有效 `created_at` 或 `step_index` 的 `PLANNER_RESPONSE` 加一，这条记录被跳过、不计为调用；Antigravity 的记录不计入 `unsupported_usage` 和 `ignored_non_usage` |
| `removed` | 恒为 0。来源消失时已入库的 usage 保留；离开会话索引的会话由会话扫描自己的 `removed` 计数 |
| `native_conflicts` | 仅在非零时出现，统计无法调和的 Antigravity 步骤证据：选中日志与已准入的跨根副本对某一步的时间、模型或 Token 不一致，副本与补全所用的 generation 记录不一致，或选中日志超过 256 MiB 证据上限而无法核对副本时，每个来源计 1；某一步的时间、模型、Token 或计价选择器与同一键下已入库的调用不同时，每步计 1。先入库的调用保持原值，后到的步骤连同其工具调用和 work signal 被拒；不冲突的步骤照常发布。有冲突的来源不写 usage 检查点和覆盖，作为不可读的 `transcript` 来源以 `source_unreadable` 报告，每次扫描从头重读，`watch` 下一轮照常重试；`usage rebuild` 把它记为 `usage_source_rebuild_failed`，不计入它的任何计数 |

Antigravity 优先读取主日志。主日志不可用时才以可识别的备用日志为主，符合条件时也
可用备用日志补回缺步。选中的物理日志换成另一份文件时按首次读取。同一文件原地改写
后，若旧前缀不再匹配又含破损行，普通扫描在没有可用证明时会保留先前结果。此时要
用改写取代原有发布，须核对对端独立提交的合格证明，并通过本端正常的发布校验。
升级到核心 Schema 41 不会为过去的改写生成证明，两端都须先有合格的发布。
`usage rebuild` 仍检查用量的旧前缀。没有可用证明时，原样重试或只追加完整记录通常
仍会拒收。恢复受保护的旧前缀、完整干净地重写，或让已有的合格证明重新可核实后再试。
这项保护不补造丢失的调用、Token 或金额，也无法识别所有 inode 复用。

发现连接指向错误数据库时，回滚该次尝试并释放该连接。普通扫描的写入批次可以换连接
重试，用尽尝试时若仍指向错误数据库，整批失败。独占事务不走这条连接重试路径。
普通批次用尽核验尝试后若连接身份仍未知，受影响的 Antigravity 来源会呈现
`source_proof_unverifiable`，与日志本身不可读的 `source_unreadable` 区分。
原有结果保留，后续扫描会自动重试这些来源。

AgentDeck 按文件结构识别各客户端的日志格式，不看客户端版本号。文件能正常解码，却没有
任何一种已支持格式的结构时，按 `source_format_unrecognized` 报告：该来源本轮不计入新的
用量或会话，已计入的用量和读取进度保持不变，扫描标记为部分完成。用量和会话各自报告，
类别沿用来源所在目录（`codex_active`、`codex_archive`、`claude_project`，其余为
`transcript`）。同一文件没有变化时不会反复读取正文，`usage rebuild` 也不重读它，
同时返回通用的 `usage_source_rebuild_failed` 和带类别与相对路径的来源警告（例如
`codex_active ".codex/sessions/x.jsonl": source_format_unrecognized`）；`watch` 不会因此
反复重扫。文件变化或 AgentDeck 升级后支持的格式变化时重新判断，识别成功后已有记录
只计一次。空文件或只含空白的明文日志正常完成，不报告问题；末尾还没写完的半行会等待后续内容。`doctor` 在来源检查里按类别和原因
计数，菜单栏健康页在「无法读取的会话文件」下显示「AgentDeck 还不认识这个文件的格式。
已计入的用量保留不变。」。两者都不显示文件内容或客户端版本。

升级到核心 Schema 42 不会为补记来源身份而重读来源日志。只支持更早 Schema 的旧版无法打开
升级后的核心库，桌面快照在升级后的首次发布中重新生成。

只监视用量的 `watch --domains usage` 在各轮扫描中不会打开或创建会话库及其侧文件，也不会借用
会话侧证明。启动时遇到旧版状态会先升级，规则见
[CLI 设计](cli-design.md#transactions-recovery-and-concurrency)。

`replaced`、`unsupported`、`removed`、`native_conflicts` 四项只出现在 JSON 里，text 输出不显示它们；text 输出只显示表中其余各项。

#### Usage Hook 生命周期

`agentdeck usage hook setup|status|remove [--client codex|claude|all]` 采用与
`agentdeck shell setup|status|remove` 相同的生命周期语义（`--client all` 只展开
Codex 与 Claude，不写 Antigravity 的 `hooks.json`，`antigravity` 返回
`usage hook client must be codex, claude, or all` 并退出 `2`）：`setup` 只合并
AgentDeck-owned command-hook entries、幂等；`status` 报告 `absent`、`configured`、
`modified` 或 `invalid`；`remove` 只移除可验证为 AgentDeck-owned 的 entries，绝不覆盖
已编辑或不可验证的受管区域，也不会因安装软件包而自动执行。实现不同之处是 Hook 合并
JSON（Codex `hooks.json`、Claude `settings.json`），shell 管理文本 block，因此不共享
实现代码。Codex 新 Hook 可能仍需用户在 `/hooks` 中信任；AgentDeck 只报告此限制，不会
修改 trust state 或绕过它。

安装的 handler 调用隐藏的 `agentdeck usage hook event <codex|claude>`。它只接受已知、
有界的生命周期事件，stdout 保持为空且失败不会阻止 client 启动、恢复、设置更新或退出。
Cursor 等程序也会执行 client 设置里的 Hook，所以 handler 读完有界输入后、访问状态前，先按标记
决定是否处理；标记不能证明实际是哪个程序在调用。带 Cursor 标记（环境变量 `CURSOR_VERSION` 或
`CURSOR_PROJECT_DIR` 非空，或事件 JSON 顶层有 `cursor_version`，不论取值）的调用一律忽略；
Claude 事件还要求环境变量 `CLAUDECODE=1`，Claude Code 的文档说明会为 Hook 设置它。被忽略的调用
同样无输出、退出 `0`，不打开、创建或升级状态，也不写 `hook-refusals.json`。已安装的 Hook 不需要
重新 `setup`。

这种判定有两个边界。真实的 Claude Hook 如果缺少 `CLAUDECODE=1`，事件会被静默丢弃，不产生 Hook
归属边界：归属沿用 exact run、已记录的有效路由或 session-start provider timeline，都没有覆盖时为
未归属；常规文件扫描仍会读取用量。继承了 `CLAUDECODE=1` 且没有 Cursor 标记的子进程可以通过。

当 core store 因 `schema_ahead` 拒绝打开时，会尽力写入私有、有界的
`<state>/hook-refusals.json`；写入失败仍保持 stdout/stderr 为空、退出 `0`，
不会创建有效 session route。该隐藏入口使用 text 格式，不接受 `--format json`。
Hook 缺失、未信任、禁用或失败时，usage attribution 回退到既有的 estimated
session-start 行为。`agentdeck run` 仍是兼容的低层 exact-attribution launcher，不再是
resume 的主要归属机制；并发 managed runs 不阻止 client，而将受影响的 open runs 降级为
`estimated`。
收尾扫描读不到该 client 的某个源，且它的文件代际与启动前不同时，运行记为 `estimated`
（`wrapper_cleanup_failed`），命令退出码为 `1`。无法列出的目录没有可比的代际。开始与结束时
都解析不了、代际与目标都没变的链接不影响运行；启动时已有源的路径上，这种链接
期间出现、改动或消失时按同样方式降级，收尾扫描没有读取错误时也一样。

### Usage 默认输出

- 不指定 `--format` 时输出 text；usage 报告使用共享的宽度感知 section、bar、对齐列
  和响应式行原语，只有显式 `--format json` 才输出稳定 JSON envelope。
- `usage summary` 以稀疏 Emoji 标题区分总览、`ATTRIBUTION REASONS`、token totals
  和 model coverage。JSON 的 `attribution_reasons` 始终包含 `exact_run`、
  `effective_route`、`ambiguous_route`、`timeline_snapshot`、`before_adoption` 和
  `coverage_gap` 六个 key；text 只打印其中非零项。`before_adoption` 表示该 client
  从未有 completed provider operation 或可用 selection，`coverage_gap` 表示已有
  timeline 但 session-start 位置之前没有可用 snapshot。
- `catalog_base_cost` 在所有 event 的 catalog 组件均可计价时提供；`provider_cost`
  还要求每个 event 都具备可计费的有效 provider。`known_provider_cost` 只累计完整
  计价且 spend-eligible 的 event，不能把 unknown provider 或 attribution gap 当作
  真实支出。`unattributed_catalog_base_cost` 单独累计 `before_adoption` 与
  `coverage_gap` 的可计算 catalog base，任一此类 event 有未计价组件时为
  unavailable。priced/unpriced event 数和逐 model coverage 继续展示 catalog 计价
  覆盖；warning 使用 `estimated attribution` 与 `unattributed attribution`。
- `usage summary`、`usage stats` 和 `usage signals` 默认在输出前同步扫描，长扫描共享
  stderr progress。summary 与 stats 的 `--no-scan` 可跳过扫描并立即使用已存聚合；
  signals 没有 `--no-scan` 或 stored-only 模式，始终先尝试扫描再读取持久化派生。
  stats/summary 的 stored-only 读取还核对持久 coverage：历史未齐、覆盖未知、已知更新
  未提交分别给出 `source_coverage_partial`、`source_coverage_unknown`、
  `source_update_pending`。保留已提交值且退出 `0`；text 警告到 stderr，JSON 在 stdout
  合并 warnings 并标记 `partial: true`。旧库没有 coverage 记录时为 unknown，不推断完整。
  signals 扫描失败时返回上次已提交数据，envelope 标记 `partial: true` 并加入稳定的
  `scan_incomplete` warning。扫描不会移到后台。
- 非交互 `usage stats` 在 `ACTIVITY BY WEEKDAY / HOUR` 之后、`COVERAGE`
  之前固定输出 `WORK KIND`、`WORKFLOW`、`TOOLING`；交互 viewer 不增加这三节。
  `usage signals` 独立使用 `ACTIVITY`、`WORKFLOW`、`TOOLING` 标题。无数据、部分归属
  和单项不可确定都退出 `0`；已测得的零显示 `0`，不可确定显示 `—`。JSON 使用
  `usage.signals` 标准 envelope，顶层 data 放 `period`、`client` 与 additive
  `activity`、`workflow`、`tooling`。Activity 含 `cost_basis` 与固定顺序的 kind/sub
  rows；Workflow 含 nullable `first_edit_seconds`、`files_touched`、`retries`、
  `edits_per_session`、`top_file`、`top_file_edits`；Tooling 含 calls、groups、kind rows
  与 top MCP server/count。两种输出只暴露有界 base name。
- `usage stats --metric cost` 的 complete total、average、bucket、dimension
  share 和 peak 只在范围内每个 event 都完整计价且 spend-eligible 时提供；已完整
  计价但不可归属的 event 仍保留 catalog 覆盖，却不能让 provider real-spend 数字
  看起来完整。
- `usage stats` 的 `totals.sessions` 和各分组的 `sessions` 按窗口和筛选后的执行事件
  所触达的已证根去重。区间里只有子会话发生调用时也计其根。每会话 token、完整成本与
  已知成本平均值均使用对应根数。Guardian 独立小计计入用量和金额，发起会话的存储锚点
  不增加根数。缓存排行仍展示逐执行会话的自身用量。
- `usage sessions` 将 input、cached input、output、cache read、cache creation、5m
  write 和 1h write token 分成独立列。无法形成完整成本时，已知小计显示为
  `(partial)`，status 列列出 warning 和 unpriced component。
- Claude 保留原始 cache creation token 字段。未明确 TTL 的 token 按默认 5 分钟
  cache-write rate 计价，包括总额扣除已报告的 5m 和 1h bucket 后的正余数。
  采用默认值时无需额外 warning。
- Claude model 只在两侧都为 `claude-` 名称时把点号与连字符视为等价版本标点；
  Codex 名称和其他不相等的 model 不做模糊匹配。
- `usage stats --period` 支持 `today|7d|30d|week|month|6m|all`；`week` 仍表示本机
  时区从本周一 00:00 到当前时刻的当前自然周，与滚动 `7d` 明确区分。也可用本机日期
  `--from YYYY-MM-DD --to YYYY-MM-DD`（to 当日包含在范围内）。`group-by` 支持
  `auto|hour|day|week|month`，`metric` 支持 `tokens|cost|sessions`。JSON 稳定包含
  `range`、`timezone`、`totals`、`buckets`、`models`、`clients`、`providers`、`cache_sessions`、`activity`、`peak`、
  `coverage` 和确定排序的 `unpriced_models`。totals、bucket、model、client 均保留
  input、output、cached-read、cache-write 分量。`providers` 按 client + runtime provider
  分组：exact event 使用 run snapshot，estimated event 使用 session-start provider timeline，
  无法归属的 event 进入明确的 `unknown` bucket；同名 provider 不跨 Codex/Claude 合并，
  `--provider unknown` 只选择该 bucket。provider filter 在内存派生后收窄整个报告；工具
  activity 没有 run binding，因此过滤时仅按 session-start snapshot 做 session 级近似。
  **路由是上报元数据，不是分组键**：经 wrapper 的 event 与直连 event 同属一个
  provider 行，`--provider <name>` 两者都选中，经代理的订阅流量仍记在 `official`
  且 multiplier 仍为 `1`。provider 行附加可选 JSON 字段 `wrapper_events`（该 provider
  下经 wrapper 的 event 数），没有 wrapper 时该字段整个不出现，text 的 `PROVIDERS`
  行也不加任何后缀；有 wrapper 时 text 在该行明细后追加 `N via wrapper`。路由与
  provider 始终取自同一时刻：estimated event 用 session-start snapshot（provider 本来
  就来自它），exact run-bound event 用 **run 起始时刻**的 snapshot——run 记录了
  provider 名却没记录路由，按 run 起始取快照才能保证会话中途换路由时不会报错方向。
  若该时刻的 snapshot 指向另一个 provider（run 跨越了一次 provider 切换），该 event
  的路由不上报，宁可少报也不把路由算到别的 provider 头上。
  默认 text 使用响应式 Balanced 报告：compact KPI、以 100% 为固定基线的
  `MODELS`/`CLIENTS`/`PROVIDERS` share bars，以及以本序列 peak 为基线的 `TREND`
  magnitude bars。行内 share 只显示一次；tokens、cost、pricing status 和 sessions
  在对齐列中纵向可比，溢出字段进入 continuation 行；`CLIENTS` 与其它维度保持相同
  的详情深度。
  `MODELS`、`PROVIDERS`、`UNPRICED MODELS`、按 model 的 cache 明细和 cache session 文本
  各自按现有排序（模型/provider 按占比降序，其余保持原顺序）只显示前若干行——默认
  上限分别为 8、8、12、8、10——并在被截断时追加 `+K more <区块> in JSON` 提示；JSON
  始终包含全部行。`CLIENTS` 天然很小，不封顶。`--top N` 覆盖这五个区块当次输出的上限：
  不传保留各自默认值，`--top 0` 还原未截断的完整文本列表（等同 JSON 的行数），正整数
  `--top N` 把五个上限统一改成 N；无论 `--top` 取值如何，`--format json` 都不受影响。
  `TREND` 是时间序列，遵循独立的“最近连续窗口”规则（默认最多 48 个 bucket，超出时
  只保留最新的连续窗口并追加 `+K earlier buckets in JSON`），不参与排名式截断，也不受
  `--top` 影响。`CACHE HIT RATE` 使用结构化 model rows 和有上限的 subordinate session
  list；完整 session ID 保留在受控的 grouped detail commands 中。宽终端在两侧内容都足够
  时使用双栏，否则按内容量堆叠；窄终端保留 identity/primary value 并将次要字段下移。
  至少覆盖 7 个自然日且不是 hour buckets 时，底部显示全宽 7x24 Activity Heatmap。
  真实 TTY 可使用克制颜色，`--no-color`、重定向和机器格式不输出 ANSI 控制码。
- `AVG COST`、`PEAK` 和 `PRICED` 与其它 KPI 同处 header 区域；`AVG COST / SESSION`
  明确其平均基准。无数据、单 bucket、全 100% share、全未计价和 unavailable cost
  均渲染显式状态，不以空屏或 `$0.00` 代替未知。
- `usage stats --interactive` 只在显式传入时启用，要求 text、TTY stdin/stdout、可用
  TERM 且至少 48x10；资格检查在打开 store、扫描和 raw mode 之前完成。viewer 是只读
  的，提供 Overview、Trend、Models、Clients、Providers、Cache、Coverage 七个 section，
  每个 section 独立保留 page/selection/viewport，20 行分页。左右/Tab 切换 section，
  上下/Home/End 选择，PageUp/PageDown 翻页，`?` 切换帮助，`q` 或独立 Escape 退出；
  Ctrl-C、EOF、取消、resize 和错误都恢复终端。`--top` 先于 viewer 分页生效，不能与
  `--format json` 同用；不合格终端应改用普通 `usage stats`。
- Stats 的 `timezone` 是稳定的 IANA zone 名称；无法解析本机 zoneinfo 名称时使用
  `UTC+HH:MM` offset 标识。Hour buckets 使用带 offset 的 RFC3339 边界，因此 DST
  回拨时两个同名本地小时仍是两个独立 bucket。
- Codex cache hit rate 定义为 `cached_input_tokens / input_tokens`。Claude 的 logical
  input 定义为 ordinary input + cache read + cache write，cache hit rate 定义为
  `cache_read / logical_input`；cache write 只显示 token 量，不显示成第二种“命中率”。
  totals 和混合 bucket 不生成语义不一致的跨 client 单一比率。
- 未计价 model 只排除在费用计算之外，仍正常参与 token/share/session/event/cache/
  activity/tool 汇总。`usage stats --model <model> --activity` 展示 active session/day、
  时间范围、工具总数、完成/失败、可用耗时和按安全工具名的分布。派生阶段可暂时读取
  user message、allowlisted tool arguments 与 shell command；构造持久化记录前必须缩减。
  usage DB 保存 turn、bounded tool kind/MCP、read-shaped flag、`testing`/`chore`/empty
  command hint，以及每个文件的 machine-salted digest、capped base name 和 write flag；
  不保存原始参数、结果、message、命令文本、目录结构、完整目标路径、环境或 reasoning。
- `metric=cost` 只在对应范围全部计价时提供 `metric_value`、`share`、peak `value`
  和 `average_cost_per_session`。混合 priced/unpriced 数据将这些完整值设为 `null`，
  另由 `known_metric_value`、`known_share`、`known_value` 和
  `known_average_cost_per_session` 返回已知小计；Stats text 仅在相邻费用字段标记
  `KNOWN`，并以紧凑 `UNPRICED MODELS` 区块列出 model 与缺失组件，不再输出通用
  partial 脚注。完全无可用金额时显示 `unavailable`，JSON 用 `null` 保留未知状态，
  不以 `$0.00` 冒充完整费用。
- Schema v10 将已有和新写入的 `usage_events.event_at` 统一为 UTC RFC3339Nano，
  并从规范化事件重算 session `first_at/last_at`。SummaryRange、Stats、最早事件和
  session 边界均按绝对时间工作，不对保留 offset 的原始文本做范围比较。
- Schema v20 增加 turn/tool/file reductions 与预留的 `usage_work_signals`，parser
  version 5 重读既有 sources；schema v21 以 pending/classified、source ownership、
  message/intent reduction 和最终 category shape 重建 signals 表，并加入 bounded
  command reductions，parser version 6 再次重读 version-5 sources 完成分类回填。
  Work Signals 当时交付的 core database schema 为 v21；v0.7.0 的 core schema 为 35。
  Usage parser 8 在下一次正常扫描重放旧 Codex source，恢复缺失的工作信号；该次升级
  没有改变 Claude parser。派生工作分析可能补齐历史，原有事件身份和 token 事实仍保留。
- Usage parser 9 保存逐请求计价事实。升级后的第一次正常扫描把两个客户端仍存在的旧版本
  source（普通与压缩）各读取一次，不需要 `usage rebuild`。parser 8 的 source 与 parser 7 的
  Claude source 只为自己拥有、且来源仍能证明的请求补事实，原有事件、token、工具记录、
  工作信号、会话和归属不改写；来源已消失的请求没有新事实。补证计入 `updated`。中断或
  失败后再次扫描只处理其余 source。
- Stats 对范围事件只做一次索引扫描，并分别批量加载价格层与 metadata-only provider
  timeline；run multiplier、session attribution、历史 provider snapshot 和有效价格
  在内存中一次聚合，不按 event 追加 SQL，也不读取 credential value。

### 在用量报告中查看计价

运行 `agentdeck usage summary daily --no-scan` 或
`agentdeck usage stats --period all --no-scan`，查看已有记录。
有映射时，`MAPPED` 显示目标模型和所用依据。有未计价项时，`UNPRICED` 列出
这些模型，并在有相应文案时说明原因。`usage stats --top` 不会截断 `UNPRICED` 行。`--period all` 从当前状态库中最早的事件
或信号开始，两者都没有时从本地当天开始。

目录过期时，摘要、统计和会话报告会给出提醒。成功的 JSON 报告在外层
`price_catalog` 字段记录目录时效和可用性。目录过期时，`warnings` 中包含
`price_catalog_stale`。

### Usage Scan 性能契约

- 每次成功的 standalone `usage scan` 都保存与扫描结果同一时点的 usage source
  inventory/checkpoint，供后续 scan 和 watch 共用。
- Codex 活动和归档目录都读取 `.jsonl` 和 `.jsonl.zst`。同名时优先读取 `.jsonl`；
  同名目录、悬空链接等非普通文件不遮挡另一种格式。
  两种文件格式共用逻辑路径，游标按解码字节计算。历史压缩文件由普通扫描自动导入，
  中断后从已提交的文件继续。解码窗口上限为 64 MiB，单文件解码总量上限为 4 GiB。
  有损坏或读取失败的源时，其他源继续提交，原有事实和检查点会保留，watch 继续运行。
  `scan`、`session scan` 和 `usage scan` 在 text 与 JSON 中报告 partial，并逐个列出源的
  类别、相对用户目录的逻辑路径和原因。`doctor` 与桌面健康页按类别和原因合并计数。
- 压缩文件内容无效、截断、为空或超出解码上限时，扫描会记住这一文件代际，等文件、解码器或
  上限变化后再解码。打开、读取和权限错误会记录供诊断，后续扫描会重试，不能据此跳过同一代际。
  `usage rebuild` 与 `session rebuild` 会重新读取全部源。失败记录损坏时忽略并重建。
- Codex 源的 `.jsonl` 与 `.jsonl.zst` 都不存在时才判定源已移除，Claude 普通转录源只看 `.jsonl`，compact 伴随源按 `.jsonl.record` 判定。
  父级不是目录的路径视为不存在，文件名处是目录时也没有源。根目录本身可以是符号链接，路径沿用原拼写；
  根或其上级链接悬空或成环时按无法列出的目录处理。源文件自身是这种链接，或已入库的源位于根以下的
  这种目录链接之下时，按不可读源报告；已入库的源取自用量与会话两个索引，其中一个打不开时使用另一个。名称或其上最近的现存目录是这种链接时，源不判定为移除。
  目录无法列出时，其下同会话的源在恢复后重新读取以完成归位，其他会话不受影响。无法列出的目录按
  不可读源报告，其下的源不判定为移除。压缩文件的末尾残行不入库，也不影响该文件的完整覆盖状态。
- `watch` 在需要重试时输出 `scan_pending`（`reason=source_unreadable`）。只剩已记住的不可读源时，
  输出带相同 reason 的 `scan_completed`，并等待源文件变化后再扫描。已入库的源被这种目录链接遮住或恢复
  也算变化。`scan_pending` 之后的下一次轮询，以及启动时仍有待重试记录的 `watch`，都会扫描。
- 清单列出新增、追加、变更和移除的路径。常规扫描复用仍有效的检查点，跳过未变化来源的正文解析。
  需要重放时会重新读取。扫描仍可核验来源、提交覆盖状态和更新失败记录。
  独立扫描使用与本轮清单一致的检查点。
- 普通 JSONL 的 append-only file 从持久化 cursor 附近的校验 anchor 开始，只读取必要 overlap 与新增
  suffix。Codex 切换文件格式时会流式校验解码后的旧前缀，仅解析新增完整记录。
- 如果活跃日志在 inventory 之后继续纯追加，scanner 会验证已读取快照范围和 cursor
  anchor 未变化，提交该稳定前缀，并让后续 scan 从旧 checkpoint 补齐新增 suffix；
  不把正常追加报告为 source mutation。
- Scanner 在提交前重新读取并比较本次 bounded snapshot bytes 和 cursor anchor；即使
  size、mtime 与 inventory 相同，扫描期间发生的 in-place rewrite 也不能通过仅比较
  metadata 被接受。该验证仍只读取 anchor 与本次 suffix，不回读完整历史前缀。
- Truncate、replacement、identity change 或 anchor mismatch 只重建受影响 source，不能
  让一个文件的变化触发全部 usage sources 全量重扫。
- 已计入的用量不撤回，对所有客户端都成立。来源被截断、替换或改写时，在单个来源事务内
  重新读取并逐条合并：重读后不再出现的已计记录不会被删除，而是脱离原来源继续计入，
  保留原有的时间、Token、模型、项目、计价和归因；同一记录以后重新出现时按原键找回，
  不重复计费；同一记录的原位修订按新值更新，旧副本或空字段不会覆盖已确认的新值。
  工具记录和工作信号仍按来源重建。源文件消失时，用量事件、工具记录、工作信号、
  运行绑定和会话聚合继续保留。以后发现的副本按稳定键归位，不重复计费。会话搜索仍会移除
  已无文件支持的正文。
- 改动无法判定是哪一笔时，保留已计入的量，新出现的候选暂不计入；能确认独立的新记录照常
  计入，读取进度照常推进。此时用量覆盖为部分，报表警告 `source_coverage_partial`，
  `usage diagnose --format json` 以 `usage_evidence_conflict` 给出暂缓的候选数，不列出键、
  路径或内容。来源没有再变化时不会为此重读。
- 如果同一次扫描发现 Codex 日志被截短后又有追加，无法核实的累计差额会暂缓计入。
  但如果其他程序在 Codex 运行时原地截短日志，AgentDeck 恰好在下次追加前扫描了日志，
  而 Codex 仍沿用原来的累计值，下一次扫描就会重复计入被截去的用量，且不会提示。
  这部分多计的用量会一直保留，重新扫描或执行 `usage rebuild` 都不会纠正。
- 归属按客户端区分。不同客户端的会话号相同时互不去重、互不接管，也不会互相撤销用量。
- Claude compact 伴随文件因
  截断、删行或改写而少了调用时，也保留已计用量。
- Scanner 保留 partial-line、stable event key、source mutation 和 exact run byte-range
  契约。性能优化不能通过跳过必要 mutation detection 获得。
- `usage rebuild` 是显式全量验证/重建入口；它不再全局先删后扫，而是逐 source 在单个
  transaction 内替换旧 metadata。单个 source 不稳定或重建失败时保留该 source 的旧
  events、cursor、event-to-run binding、run-source byte-range metadata 和 session
  aggregation。相同 stable event key 出现在多个 source 时，canonical path 的确定性
  优先级决定 event owner；rebuild 按同一优先级处理，低优先级 source 不得跨 transaction
  改写尚未成功重建的 owner。Claude compact 伴随记录先核对相关普通日志，再按会话和请求去重。
  命令以 `partial: true` 返回
  `usage_source_unstable` 或 `usage_source_rebuild_failed` warning，并且不推进 watch
  checkpoint。`--quiet` 仍必须显示该 partial warning，只能静默没有 warning 的完整
  text 成功。普通 `usage scan` 和 watch 使用增量路径。
- 增加可注入 file reader/inventory 和性能回归测试，证明 unchanged scan 读取 0 个内容
  bytes、append scan 的读取量与新增 suffix 近似线性，而不是与历史文件总大小成正比。

## Price

价格命令从旧的 `usage price ...` 提升为顶层 `price ...`，不保留旧入口。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `price status` | 查看 active price catalogs、覆盖和 provenance；不联网 | 无 | 无 | `agentdeck price status` |
| `price history` | 查看 immutable catalog 历史 | 无 | 无 | `agentdeck price history` |
| `price list [model]` | 查看组件级合并费率及带条件的价卡规则，单位 USD / 1M tokens | `model` 可选精确过滤，`--provider <vendor>`，`--at <date-or-timestamp>` | 无 | `agentdeck price list gpt-6.2-astra --at 2026-11-18` |
| `price update` | 下载当前 models.dev 目录或导入本地固定快照 | `--file <json-or-gzip>` | 无 | `agentdeck price update` |
| `price override` | 导入本地官方组件覆盖或价卡 | `--file <json>` | `--file` 必填 | `agentdeck price override --file prices.json` |

`price override --file` 接受既有的组件覆盖数组，或包含 `schema_version: 1`、
`catalog_version`、`currency`、`models` 和 `sources[0].url` 的价卡对象。
价卡的来源为不含用户凭据的绝对 HTTPS URL。模型包含 RFC 3339 生效时间，
费率使用已知组件和非负价格。
价卡对象可附带含摘要的 `pricing_rules` v2 规则，每条规则保留自己的适用期和来源。
数组导入返回 `overrides`，价卡导入返回 `version` 和 `models`。

`price list --at` 接受 `YYYY-MM-DD` 或 RFC 3339 时刻，日期按 UTC 零点查询。
默认使用当前时刻。JSON 的 `tariffs[]` 提供对应日期的规则 ID、来源和适用期，以及
订阅、执行档和上下文等条件。完整列表包含查询时点已生效的日期 ID 和别名覆盖。
单次请求的适用费率见调用计价详情。

`price history` 的 `EFFECTIVE`、`price status` 中嵌入的 catalog 历史，以及
`price list --verbose` provenance 的 `EFFECTIVE` 在 text 中使用本机时区并在列名标出；
对应 JSON 始终保留 UTC RFC 3339。

默认从 models.dev 下载目录，使用 `--file` 可离线重放本地 JSON 或 gzip 快照。
2026-11-30 的价源变更移除了 LiteLLM 的 `--commit`。目录以来源 URL、获取时间和
原文 SHA-256 记录身份。至少需要 100 个有价原厂模型，OpenAI 与 Anthropic 各至少
10 个。单个坏条目计入 `skipped`。验证后原子激活所选版本，包括重放旧快照。失败时
原目录继续可用。

用户快照激活时间与内置快照获取时间择新。同一内容再次导入会刷新激活时间，保留首次
获取的来源记录。先在当前与备用 models.dev 快照中依次查找整条模型，再依次查旧内置
目录行、库内 LiteLLM 行和编译兜底。带日期的 ID 先查 models.dev 精确条目，再查 models.dev 无日期基名，
最后才使用旧目录。

历史请求在确证的官方变价区间使用该费率，其余使用当前目录。导入的官方覆盖
优先用于其生效日期内提供的组件。地区不参与选价。若走到身份表的映射分支，端点和凭据渠道都要具备证据，并符合该区间的范围。
`price status` 显示当前目录及模型、组件数。状态与历史的 JSON 保留完整来源和摘要。

### 查看和更新价格目录

1. 运行 `agentdeck price status`。目录时效可用时，查看 `CATALOG AGE`、
   `CONFIRMED ONLINE` 和 `LAST UPDATE`。有首次出现时间时还会显示
   `FIRST SEEN`。`model identities` 概括内置身份表。
2. 要了解某个日志标签的身份依据，运行 `agentdeck price list codex-auto-review`。
   有匹配的身份条目时会显示说明。如有费率，它们对应查询时点。
3. 要在线确认目录，运行 `agentdeck price update`。成功表示本次下载内容的新确认
   已记录。再运行 `agentdeck price status` 检查价格是否可读。
4. 如果 `price status` 仍报错，运行 `agentdeck doctor`，查看 `usage` 错误。
   重复下载同一版本不会修复已损坏的目录行。保留当前状态并报告读取错误。

如果手上已有有效的 models.dev JSON 快照，将其保存为 `models-dev.json`，
运行 `agentdeck price update --file models-dev.json` 导入。导入失败后，
若要再导入该文件，仍需带上 `--file`。不带 `--file` 会下载并确认
models.dev 的当前目录。文件导入可以切换
当前目录，但不会为导入的内容新增在线确认。

年龄从当前内容的在线确认时刻算起。内容和内置快照相同，内置获取时间可作为
确认依据。没有在线确认时，如有首次出现时间，年龄按该时间显示下限。经过
超过 30 天时目录过期。

各步使用同一个状态目录。要指定目录，把 `--state-dir` 放在子命令前。
例如 `agentdeck --state-dir ./custom-state price status`。

## Session

`session show --activity` 的明细在宽终端使用有界带标签表格，在标准宽度使用两行紧凑
记录，在窄终端使用堆叠标签；每条调用保留稳定序号。空、`unknown`、`unavailable`
和冗余可选字段不显示，优先显示 `DURATION`，仅在无法得到 duration 且完成时间仍有
信息时显示 `COMPLETED`。没有可显示安全字段的调用仍保留明确的 safe-metadata empty
state。

Session interactive 内容在最多 120 个 visible cells 的左对齐画布内渲染；48-79 列的
根列表使用完整的两行记录。详情列表的 bounded acquisition 根据当前 body 高度动态计算，
不固定为 20；逻辑 page、stable selection identity 与 visual viewport 相互独立。Resize
保留 selected identity，并至多执行一次 identity-anchored reload。Usage 与 Session 共用
结构化 Detail 的显式标签和 semantic color/no-color 合同；没有非冗余 Detail 时列表立即
回收其高度。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `session --interactive` | 以只读 TTY browser 浏览已索引 sessions，并进入分区详情；不会隐式执行 scan | `--interactive`；`--session-scope`（初始范围） | 不接受位置参数；要求 text 输出以及 TTY stdin/stdout | `agentdeck session --interactive` |
| `session scan` | 增量建立可清除的 session 搜索索引；启用时在 stderr 报告聚合进度 | 无 | 无 | `agentdeck session scan` |
| `session list` | 列出索引中的 sessions | `--client codex\|claude\|antigravity`；`--session-scope work\|auxiliary\|all`；`--page`、`--limit`、`--all` | 无 | `agentdeck session list --client codex --page 2` |
| `session search <query>` | 搜索 approved visible session text | `query`：搜索文本；`--client`：可选过滤；`--session-scope`；`--page`、`--limit`、`--all` | `query` 必填 | `agentdeck session search "provider timeout" --client codex --page 2` |
| `session show <session-id>` | 分区显示一个 session；可按需读取安全 activity/tool 元数据或 normalized invocation usage | `--client codex\|claude\|antigravity`、`--activity`、`--tokens`、`--interactive`、`--page`、`--limit`、`--all` | `session-id` 必填；跨 client 冲突时 `--client` 条件必填 | `agentdeck session show 019abc --client codex --tokens --page 2` |
| `session exclude` | 持久化索引排除规则 | `--kind project\|path\|session\|client`；`--value <value>` | 两个 flags 均必填 | `agentdeck session exclude --kind client --value claude` |
| `session rebuild` | 重建 purgeable index，不删除源日志；不可读源保留已有文档，其余源照常重建并返回 partial warning | 无 | 无 | `agentdeck session rebuild` |
| `session purge-index` | 删除 sessions.sqlite3，不删除源日志或 core DB | 无 | 无 | `agentdeck session purge-index` |

Antigravity 会话以 `(antigravity, conversation_id)` 为键，只把 `USER_INPUT` 与
`PLANNER_RESPONSE` 的用户可见文本写入 `sessions.sqlite3` 的 FTS5；`thinking`、系统与
临时消息、工具参数、结果和命令都不进入索引，会话正文不进入核心库。项目取摘要中的本机
`file://` `workspace_uris` 与 `project_id`，标题和预览经确认用户可见后才显示。
`session exclude --kind client --value antigravity` 只改变索引，不删除原生文件或历史用量。
`session exclude` 与 `session purge-index` 都先取扫描锁，再取状态锁。每把锁最多等五秒，
超时返回 `state_busy`，并指出占用的资源是 `scan` 或 `state`。取消命令会中止等待。
普通会话扫描与用量各自验证日志、分别提交。`session rebuild` 按首次读取处理选中的日志，
有可识别记录时可由带破损行的改写重建会话。只有残片而没有可识别记录时，保留旧文档并
报告来源失败。连接身份无法核验且有 Antigravity 来源或已存索引行时，整个会话重建在清理前
中止，保留原索引和失败记录，并报告 `source_proof_unverifiable`。请重试 `session rebuild`。
没有 Antigravity 来源和已存行的索引仍可重建。重建不会替用量解除拒收，会话扫描也不计入
用量的 `malformed`。

`session purge-index` 仅清除 session watch checkpoint，不影响 usage/extension checkpoint；
下次 session watch 会 bootstrap 重建索引。Codex、Claude、Antigravity 任意两端有同一 ID
时，`session show` 返回歧义错误并要求 `--client`。Session 的 `--client` 接受
`codex|claude|antigravity`。Credential 的 `--client` 只接受 `codex|claude`。
`session list` 与 `session show` 的 text 输出含 PROJECT 与 TITLE，JSON 增加
`project_label` 与可选 `title`。worktree 与仓库子目录归入主仓库；没有目录的 session
先继承其它来源、turn context 或父线程的目录，仍没有时归入 `Codex chats` 或
`Claude chats`。其它无实际项目的标签是 `ChatGPT Work`、`claude-mem`、
`Codex background`、`Claude background`、`Temporary folders` 与 `Home folder`。标题来自
Codex 的 session 索引或 Claude 的标题记录，为单行且最多 80 个字符，不进入 portable
backup、遥测或 App Group；没有标题时为空。`~/Documents/Codex/<日期>/<名称>` 及其
子目录都归入 `ChatGPT Work`。普通符号链接与其实际目录可能分别显示为独立项目。
仅来自遥测的 Codex session 只有归为辅助时才是
`Codex background`。JSON 中历史字段 `project` 与 `source_path` 仍是本机完整路径，
桌面、小组件、App Group 与遥测只含标签。
`session show --activity` 只在调用时读取所选 source，显示工具名、时间、状态和可用耗时；
存在 classified session signal 时先增加一行 `SIGNALS`：cost basis 可用时显示 activity
category，并继续显示 tool calls、files touched 与 first-edit latency；没有 signal row 时整行
省略，`cost_basis=none` 时只省略 category 而保留可计数值。这些数据不写入
`sessions.sqlite3`，参数、结果、命令文本、环境和 reasoning 始终不显示。Text 默认每页
20 条并显示总数与可复制的下一页命令（保留 `--state-dir`、`--client`、`--activity` 与
limit）；`--limit` 必须为 1 至 1000。JSON 仅在显式分页时加入确定的 `pagination`，否则
保持完整集合。`--activity` 始终先输出完整 session 的 signals、调用、状态、时长与按工具
汇总，再分页显示安全明细。
普通 text 的 Documents、Activity 与 Invocations 记录时间会在可换行的值中明确本机显示时区；
空值或无法解析的时间不会虚构时区，JSON 继续保留 UTC RFC 3339。

`session search` 的每条 approved document 都返回该记录自身已归一化为 UTC 的
`event_at`。可解析时间按时间倒序排列，缺少或无法解析的时间稳定排在其后；text
输出使用本地时区显示时间，`event_at` 为空时显示 `—`。显式使用分页 flags 时，JSON
输出在 `documents` 下返回该页内容，并在 `pagination.search` 中返回分页元数据。

`session scan` 和 `session rebuild` 的进度始终写入 stderr，因此 JSON stdout
保持可机读。启用时只报告 source file processed/total、approved document 和
skipped 的聚合计数；不输出 source path 或 source content，`--quiet` 会抑制它。

`session show` 始终显示 SESSION metadata 与 DOCUMENTS。`--activity` 增加既有
安全 activity aggregate/detail section。`--tokens` 增加完整 normalized usage
summary 和按时间排序的 invocation rows；显式分页时 JSON 返回
`pagination.invocations`。token 保持整数，price 保持 decimal string 或
unavailable。pricing/attribution warning 位于 `data.usage.warnings`，每条
invocation 的 warning 位于 `data.invocations[].warnings`；顶层 envelope 的
`warnings` 与 `partial` 只表示 command-level state，不能替代这两组 usage warning。
单条 invocation 若不可归属，则 provider cost 为 unavailable，而不是 `0`；其
catalog base 仍可显示。spend-eligible 但仅部分计价的 invocation 继续显示真实的
known provider subtotal，并标为 partial。

普通 `session show` text 使用有界的 section/record/labeled-continuation 画布，不再按
terminal 宽度切换为 ASCII table。`COLUMNS` 为正整数时决定 redirected text 宽度，
否则使用 100；TTY text 先读取 terminal width，并仍允许 `COLUMNS` 显式覆盖。每一行
都不超过该可见宽度。DOCUMENTS 展开当前有界 page 的 approved visible text；ACTIVITY
按 summary 与 safe call metadata 分层；TOKENS 先解释完整 summary，再把每个 normalized
invocation 的全部 token/cache component、catalog/provider cost、pricing status、unpriced
component 与 warning 放到续行。invocation sequence 仅表示 usage chronological position，
不宣称与 conversation turn 可靠对应。JSON envelope、字段、分页和 UTC 值不受 text 布局影响。

`session --interactive` 是根级、显式的只读索引浏览入口，不会隐式执行
`session scan`。索引为空时显示可复制的 `agentdeck session scan` 提示。列表中使用
Up/Down/Home/End 选择，PageUp/PageDown 翻页，Enter 打开现有详情 viewer；详情中的
Escape 返回列表，列表中的 Escape 退出，`q` 在任一层退出。进入根级 browser 或
`session show --interactive` 等待用户输入前都会释放 state lock。整个根级浏览流程
不显示 source path；列表显示 compact Project 标识，并将缺失 Model 明确标为 `unknown`。该入口只接受 text output 与 TTY
stdin/stdout，不属于 JSON 或 desktop DTO surface。

`session show --interactive` 打开只读 TTY viewer，其中包含 OVERVIEW、DOCUMENTS、
ACTIVITY 和 TOKENS section，以及各 section 独立的 lazy page state。它要求 text
output 和 TTY stdin/stdout，且不能与 `--activity`、`--tokens`、`--page`、`--limit`
或 `--all` 同时使用。自动化和 desktop 消费应使用普通 `--format json` command；
text 和 interactive viewer 都不是 DTO contract。

根 browser 与详情 viewer 共用亮色 semantic roles、active tab、selection、warning、status
和 no-color label contract。详情的 OVERVIEW、DOCUMENTS、ACTIVITY、TOKENS 各自保留
page、selection 与 viewport；selected document 展开有界 approved text preview 和完整页命令，
selected activity 只展开 safe metadata，selected invocation 展开全部 token/cost/pricing/warning
详情。48x10 是 interactive minimum；窄、短 frame 受控降级，宽 frame 只在 detail 确实需要
额外高度时使用 list/detail split。

这组有界的 session DTO 是 v0.4.0 的桌面依赖合同，已满足 v0.5.0 计划
`desktop-wire-contract` 的入口条件。desktop client 可消费 versioned JSON envelope
中的 session metadata/documents、optional safe activity、optional usage/invocations、
named pagination、warnings 和 partial state。后续 desktop wire contract 仍必须负责
一个 coherent snapshot、wire version 和 Go-owned redaction，而不是解析 CLI text。

### Codex 会话树

浏览器从折叠的根开始。Right 展开一层，Left 收起分支或返回直接父行。打开详情后按
Esc 回到原选中行和展开状态。普通 fork 是新根。已连的 Spawn、Guardian、Review 随
所在根的有效分类进入 Work、Auxiliary 或 All，节点自身的分类仍可查看。

拿到会话 ID 后，可以直接查看该节点的请求与树用量，子会话也适用。

```bash
agentdeck --format json session show "$SESSION_ID" --client codex --tokens --page 1 --limit 20
agentdeck --format json usage sessions
```

`session show --tokens` 与查看器的 Tokens 页依次呈现 `SELF`、`DESCENDANTS`、
适用的 `GUARDIAN`、`TOTAL`。后代项汇总已连后代的自身执行，Guardian 项汇总子树内
执行者待证的已入账 Guardian 响应。总计合计这三个分项。逐笔调用、分页和额度估值
都按所选节点的自身执行计算。

JSON 中树位于 `data.session_tree` 或 `usage sessions` 的 Codex 会话行
`data[].session_tree`。按 `parent_session_id`、`root_session_id` 和 `role` 读取关系，
按 `coverage` 和 `warnings` 判断完整性。用量块 `self`、`descendants`、`guardian`、
`total` 提供各自的实测 token 和计价。无 Guardian 小计或缺口时可省略 `guardian`，
仅有缺口时为 `null`。已知小计可在部分覆盖时保留，未知用量块用 `null`，已证为空用零。
`usage sessions` 的平面顺序和行内自身字段沿用，非 Codex 行省略树对象。

父关系缺失、冲突，旧来源已消失，或当前解析器已读过但日志缺少可用角色证据时，读数可以带
`session_tree_unresolved` 和 `root_session_id: null`。
便携恢复后仅有历史用量、没有会话树节点的记录也报告 `session_tree_unresolved`。
节点仍可按 ID 查看，`usage sessions` 文本把这些行列在 `UNLINKED SESSIONS` 中。
角色缺证时，只有仍可读且尚未被当前角色解析结果覆盖的旧来源才提示
`session_tree_reindex_required`，可用 `agentdeck session scan` 补证。已知不可读的来源
另报告 `source_unreadable`。同键用量冲突会报告 `session_tree_response_conflict`，分页只数可计量调用，
空页或空数组仍可带命令级 `partial` 与 `warnings`。

从 v0.9.0 升级后，用量解析版本从 10 升到 16，Codex 会话解析版本从 6 升到 7。
两个索引首次扫描时会从头重读仍可读的 Codex 日志，包括压缩文件，可能比平时耗时。
已接纳的原生 `token_usage_record` 不计入 `ignored_non_usage`。原生响应能证明完整覆盖
旧记录的累计区间时，保留各原生响应，不再加上旧增量。部分重叠时不推算差额。原位重读可纠正已证实的
重复计量，首次升级扫描前已删除或迁走的来源，其冻结差额可能仍留在总量中。

只支持核心 Schema 40 的旧版无法打开升级后的核心库。即使库格式兼容，也应避免交替
使用新旧写入程序。旧版可能把 Guardian 金额显示在发起会话自身，重新混计父子用量、
重复计入继承记录，或漏掉仅在父侧记录的 Guardian 调用。
切回新版后，`agentdeck session scan` 和 `agentdeck usage scan` 会重读需要更新且可读的
来源，以当前归属替换旧投影。暂不可读的来源保留已提交结果和覆盖提示。

请尽量使用同一种主目录路径启动 AgentDeck。若在符号链接与实际路径之间切换，
首次使用另一种路径扫描时，可能再次统计先前跳过的损坏行。常规扫描不会合并重复登记的
来源和会话。仅凭跳过行数增加，无法判断用量是否重复。

### 会话分类与范围

会话分为 `work`、`auxiliary`、`unknown`，用于把后台维护会话从工作视图中隔离；所有用量、
token 与费用完整保留，`usage summary`、价格、额度及 `usage stats` 的消耗块始终为 all。
内置规则自动识别后台会话为 auxiliary，不需要配置；其余默认 Work；
用户任务子代理不被隐藏。范围：`work` = work + unknown，`auxiliary`，`all` = 两者并集。

| 命令 | 行为 |
| --- | --- |
| `--session-scope work\|auxiliary\|all` | 用于 `session list/search/--interactive`、`usage signals`，以及 `usage stats` 的会话/Activity/Workflow/Tooling 块；文本默认 work，JSON 默认 all；`--all` 仍只表示取消分页，可与之组合；`session show` 按精确 ID 不受范围过滤 |
| `session classify <id> --client <client>` | 只读显示 effective/automatic、原因码、规则版本、覆盖与 revision，不显示来源正文或路径 |
| `session classify <id> --client <client> --set work\|auxiliary` | 保存一条可逆覆盖；不能设为 unknown；与 `--clear` 互斥 |
| `session classify <id> --client <client> --clear` | 按 core 覆盖键撤销，client 必填，不要求会话可见；回执的分类字段为 not queried |
| `session classify list [--page N] [--limit N]` | 列出有效覆盖（含 unmatched），默认 20、上限 200，按 client/session_id 排序 |
| `session classify --request <request-id>` | 只读读回原操作回执，不重发写入；无确认结果返回 `outcome=unknown` |
| `session classify --id <id> --client <client>` | ID 与保留子命令（如 `list`）同名时使用；不得与位置 ID 同时提供 |
| `session scope get` / `session scope set work\|auxiliary\|all` | 读取或保存桌面与 Widget 的默认范围；不改变 CLI 默认 |
| `session origin-source set claude-mem --data-dir <absolute>` | 配置 claude-mem 元数据根；不修改插件，回显不含路径，不宣称映射已验证 |
| `session origin-source disable claude-mem` | 停用适配器并使其自动证据失效；不删除覆盖、源日志或用量，不触发扫描 |
| `session origin-source status` | 只读列出 `claude-mem` 与内建 `codex-otel-background` 两项状态；不扫描、不打开插件库、不写状态 |

写入（classify `--set/--clear`、`scope set`）支持 `--expected-revision` 与 `--request-id`；省略时 CLI
生成请求 ID 并先读当前 revision 再 CAS。冲突不自动重试为覆盖最新值。同请求 ID 同负载重放原回执；
同值重复写入返回 NO CHANGE，不递增 revision。回执显示 Request ID、Target、Outcome、Revision 与
publication_pending；保存成功但视图尚未发布时显示 `Views: pending publication`。错误码：
`origin_conflict`、`origin_identity_unavailable`、`origin_write_failed`、`origin_write_unknown` 退出 `1`
（后者在 `error.details.request_id` 保留请求 ID，用 `--request` 核对后再重试）；输入错误退出 `2`。

旧索引分批补全时间、分类依据和工作目录。单条超长日志仍会读取其中的短元数据字段。
同一来源更正开始时间时，每份副本保留最近八个不同的历史值。覆盖匹配任一副本的当前值或历史值。
开始时间未知时可用会话 ID 建立受限覆盖。内容被替换时清空历史值。旧版本写过的游标会触发有界事实补全，完成时补记尾锚。

分类原因码是封闭枚举：`maintenance_origin`（auxiliary），`origin_metadata_missing`、
`task_child_unconfirmed`、`conflicting_origin`、`origin_source_unavailable`、`origin_rule_unsupported`、
`origin_input_mismatch`，以及 `default_work`。命中哪条规则由规则版本表达：
`claude-mem-observer-path-v1`（工作目录在 claude-mem 的 `observer-sessions` 下）、
`claude-local-command-v2`（SDK 在 `/` 启动的 Claude 会话只有本地命令，没有提问和模型调用；手动执行的命令仍是工作）、
`codex-guardian-review-v1`（Codex 自动评审）、`claude-mem-sdk-map-v1`（可选映射）与
`codex-otel-tui-background-v1`，以及 `antigravity-brain-update-v1`（摘要明确标为
`BRAIN_UPDATE`、根会话即本行且无父会话的 Antigravity 维护会话，须与本轮获准日志一同
发布；缺日志、摘要损坏、副本不一致或日志含用户输入时保持工作）。`session classify
--client antigravity` 与 `--session-scope` 同样适用：可读根会话默认 work，子会话只有能
关联父步骤的 `invoke_subagent` 自动辅助用途或同代维护/后台证据时才归 auxiliary，仅有
父子关系或缺标题、代理名时仍按未确认子任务保持 work。claude-mem 未配置、不可读或版本不符都是中性状态。内建 Codex 来源只读 AgentDeck 自身的 OTel 会话标记，不可 set/disable
（调用为参数错误）；要把这类会话计入工作，用单会话 `--set work`。

`origin-source status` 的 JSON command 为 `session.origin_source.status`，`data.sources` 固定两项、
顺序固定，字段为 source、kind、configured、enabled、available、supported_version、rule_version、
reason_code，claude-mem 另有 last_run_at，Codex 另有 receiver 与 background_sessions。来源状态原因码
（与分类原因码分开）为 `source_not_configured`、`source_disabled`、`source_not_yet_read`、
`source_unavailable`、`source_version_unsupported`、`source_config_unreadable`、`otel_receiver_disabled`、
`no_background_sessions`、`otel_receiver_unknown`、`core_unavailable`。只有 core、来源配置或接收器配置
不可读时 `partial: true`；命令除参数错误外均退出 `0`。状态是已提交结果，不代表插件当前运行状态。

会话按最后活动时间归入 `[开始, 结束)` 窗口，本地日界沿用原有时区和夏令时。带时间窗口的汇总、
项目统计和桌面周期视图只计窗口内的毫秒，排序按裁剪后时长。旧版桌面字段仍以整秒输出。
有窗口时，无法解析最后活动时间的会话不入选。已入选的会话若起止时间不可读或结束早于开始，仍计入会话数，时长记为缺失，不计入平均值或中位数。
无时间窗口的汇总、单会话详情和 `SESSION SPAN` 使用完整跨度。

不指定分页参数的 JSON 保留完整数据数组。显式分页时，列表的
`data.pagination.sessions.total` 数匹配会话行，搜索的 `data.pagination.search.total`
数匹配文档，两者都保留入选的子会话或其文档。`shown` 为当前页条数，`has_more` 为
true 时提供 `next_page`。顶层 `session_selection` 提供 `requested_scope`、`effective_scope`、
`source_default`、`availability`、`unknown_count`、`read_vector` 和 `publication_id`。
`unknown_count` 在分页前数自身分类为 `unknown` 的入选节点，搜索的
`session_selection.selected_session_count` 数命中文档所属的唯一节点。数组元素的 `origin`
继续提供节点自身的分类。`usage stats` 文本在范围行中分别标注
分析块的 `Scope:` 与消耗块的 `Usage scope: all`，并说明 `All usage and costs remain unchanged.`。会话、分类与范围命令不隐式扫描；`usage stats` 与
`usage signals` 保持原扫描行为，范围参数不增加扫描。

分类来源不可读或输入过期时，受影响会话保持 unknown；可读取的 selection 仍为 available，
但 JSON envelope 的 `partial` 为 true，`warnings` 包含对应覆盖原因码。文本在范围行下显示
独立的 `PARTIAL` 警告、原因及 `Check: agentdeck session origin-source status`。
交互式浏览器同样在范围行下保留警告，空集合及范围菜单也不例外；48 列起优先保留 PARTIAL
和可容纳的原因，宽度足够时才显示检查命令。三种范围均适用，auxiliary 为空不代表覆盖完整。

交互式浏览器按 `s` 打开范围菜单，方向键选择，Enter 应用，Escape 取消；这只是本次浏览的
范围，不保存默认值。加载新范围失败时保留此前列表与范围，并显示失败状态；首次加载失败
不显示伪造的空列表。

桌面内部只读接口 `agentdeck --format json desktop session-scope --scope work|auxiliary|all`
返回显式范围的视图，`--client all|codex|claude|antigravity` 默认 all，`--period today|7d|30d` 默认 today。
`--batch` 返回受支持 client/period 组合（4 × 3 共 12 项同代视图）的整批视图，不能与显式 `--client` 或 `--period` 同用。
`--generation-id` 限定已提交代次，`--as-of` 接受 RFC 3339 时间，`--recent-limit` 为 1–20。

```bash
agentdeck --format json desktop session-scope --scope work --client codex --period today --recent-limit 5
```

`counts.sessions` 数有入选节点的已验证根。仅有后代在所选日期活动也会计入其根。
每个根用自己的项目归组，可见组的 `sessions` 加 `projects_more.sessions` 等于根总数。
`recent[]` 按根自身的 `last_at` 倒序返回根及其元数据，`--recent-limit` 只截断最近列表。
`origin_coverage.unknown_count` 数根集内分类未知的根。

宿主优先复用 bootstrap 携带的批次，
必要时才调用批量回退。Widget 从同代 App Group 的 `session_scope_summary` 读取根数。
Work 和 All 在覆盖完整时传递可用未知根数，其余编码为显式 `null`；Auxiliary 的已接受条目
为零未知根。缺少此摘要时会话行显示不可用，费用行继续读取全量用量摘要。

可移植备份只保留默认范围与用户覆盖（`codex`、`claude`、`antigravity` 三端），不含自动分类、适配器运行摘要、回执或本机数据根；
恢复后覆盖为 unmatched，待当前来源身份精确重新绑定后才生效。`session purge-index`
不删除 core 中的默认与覆盖。

## Scan

`agentdeck scan` 通过每个 state root 唯一的按需 worker 同时扫描 usage 与 session。
省略 `--scope` 等待两个 domain；`--scope usage|session` 仅选择前台等待与显示，另一
domain 仍在后台完成。Text 成功输出固定为 `Scan complete: usage.`、
`Scan complete: session.` 或 `Scan complete: usage and sessions.`；所选 domain
失败时输出 `Scan incomplete: <domains> failed.` 并非零退出。Ctrl-C、超时或终端断开
只分离当前 subscriber，不取消已接受的全局工作。

Text/JSON 的 progress 使用英文 stderr，最多每秒五次：等待当前扫描、检查源文件、
导入已提交的 aggregate counts、计算统计数据。非 TTY 不含 ANSI cursor control，
`--quiet` 只抑制 progress。Final JSON 保持单一标准 envelope，`data` 含 `scope`、
`usage` 与 `session`。

`--format ndjson` 明确选择 version-1 scan event stream。每行固定包含
`schema_version=1`、`command=scan`、UTC `generated_at`、`type`、`scope`、`data`
与 `partial`。progress 的 `sequence` 单调递增，`stage` 为
`waiting|checking|importing|statistics|completed`；最后恰有一行 `type=result`。
未知、乱序、损坏、截断或超限事件视为失败。进度只含聚合状态与计数，不含来源路径、
会话正文、凭据或猜测百分比。用量和会话各在自己的 `source_issues` 报告本轮遇到的
全部来源失败，既保留此前收集的失败，也纳入提交校验才发现的失败。单个来源在提交前
发生可恢复的变化时，只拒收该来源，其他合格来源仍能在本轮提交。问题列表只列实际失败
的来源。公开列表沿用文件名标签，按路径、类别和原因相同的条目去重。
用量的 `changes.malformed` 只汇总本轮已提交的用量结果中各客户端跳过的无效行。
会话的 `scan.skipped` 也包括未变化的来源。域已完成时仍可有来源问题，整轮 `partial` 也可能由
会话域引起。判断用量扫描的来源覆盖时查看用量域自己的来源问题。

## Quota

`agentdeck quota` 查看已存的订阅额度。额度读取与官方渠道门禁允许时，它还读取一次 Claude
本地配置文件 `.claude.json` 中的非凭据账号与额度缓存字段，在内存中投影，只有确认同账号时
才与已存窗口合并。它不运行客户端命令，不写数据库，也不读取凭据。文本中每个窗口带自己的观测时间与来源；剩余与总次数都读不到时不输出
`reset allowance` 行。JSON 的 Claude 部分：

- `source` 与 `windows[].source` 可为 `claude_local_cache`；`identity.source` 与
  `identity.plan_display.source` 可为 `claude_local_config`。
- `windows[].key` 可为 `seven_day_model:<slug>`，`label` 为模型显示名。
- `attribution_confirmed` 可为 true：身份已识别且为当前、至少有一个窗口、每个窗口都有
  同账号证据。此时 `identity.quota_association` 为 `confirmed`；已识别但条件不足为
  `unconfirmed`；其余为 null。
- `claude_max` 与 `default_claude_max_5x` 组合的 `identity.plan_display.name` 为
  `Claude Max 5x`，`short_name` 为 `Max 5x`；其他安全值按原值显示，不安全的值不显示。

桌面刷新在本地取不到可比对的账号时可用 `claude auth status`；`agentdeck quota` 此时沿用
已存身份。StatusLine 捕获会核对
捕获时的账号：与订阅基线明确不符的丢弃，无法比对的保留但不作为同账号证据。

Claude CLI 的会话和全模型周额度行可分别带有 `1h 3m of 5h` 和 `day 4 of 7` 这样的进度段，
也可沿用旧格式或混排。进度不改变已用百分比和重置时间。五小时进度须同时写出小时和分钟，
周进度须为第 1 至 7 天。共享行格式不符时仍报告 `shape_invalid`。

后台 `claude -p /usage` 按缓存年龄调度，配额设置中的读取间隔是它的基础间隔：连续两次没有
实质变化后加倍，最多 60 分钟。窗口已过重置时间、距上次尝试至少两分钟，且重置晚于该次尝试
或距今不超过 15 分钟时，可触发补探。手动刷新不受间隔与退避限制，仍受
门禁与单飞约束。设置了 `CLAUDE_CONFIG_DIR` 或本地文件不可用时，按原来的节拍运行。

JSON 消费者须容忍未知的来源值、窗口键与原因值。

要测量某个用量会话对应的额度变化，
使用 `quota sample start|finish|cancel --client <codex|claude> --session <id>`（Antigravity 见下文）。
Claude 的 start 与 finish 执行 `/usage`，成功后重读本地文件：有效缓存前进且有可用窗口时取
结构化端点及其观测时间，否则取文字。普通缓存写入要求与订阅基线同号，文字端点还要求探测前后
均确认同号；前后两次都读不到本地账号对象时，文字端点沿用旧写入规则。不满足时只保存端点。两端摘要不同判为换号，
来源混合为 `window_unverified`，缺少摘要按账号未验证处理；按模型窗口只显示观测差值，不给
金额（`pool_unresolved`）。每个客户端同时保留一个进行中的测量。开始与结束可发起实时探测，还需启用
额度读取并满足官方渠道门禁。重复开始或结束会返回已有测量。取消只清除匹配的
进行中测量。

`agentdeck --format json quota sample start --client codex --session <id>`
返回 `data.action`、`data.status` 和 `data.started_at`。结束返回首尾时间及
`data.quota_valuation`，取消只返回动作和状态。
未入账用量返回 `unsettled` 并保留进行中的测量。换号导致测量失效时返回
`measurement_missing`，消息说明账号已变化。其他拒绝原因通过统一错误 envelope
返回。

`agentdeck session show <id> --client <codex|claude|antigravity> --tokens` 读取已存测量，
在全会话成本下显示额度窗口的观测变化和条件估值。交互 Tokens 页使用同一
结果，`--page` 只改变逐笔调用列表。测量片段会标记其范围，窗口缺少可比端点、
适用价格或独占使用证据时显示可用读数及原因。JSON 位于
`data.usage.quota_valuation`，其中 `observed_delta_pp` 以百分点计。

### Antigravity 额度

Antigravity 额度需开启读取并选中 `antigravity`；默认读取关闭、默认选端为 Codex 与
Claude、间隔 5 分钟，`quota.interval` 只接受 5、15、30 分钟。日常只读已存投影、获准的
静态配置和用户授权的 StatusLine 捕获，与 AgentDeck Provider 选择无关。

Antigravity 的 usage 输出不带账号，不带邮箱的 StatusLine 帧同理。本代身份已识别、有可比较基线且基线密钥就是本机当前密钥时，usage 读到的窗口以及不带可比较邮箱
的 StatusLine 帧的窗口沿用该账号，
归属与套餐不会在每次读取后消失；账号更换尚未被观测到时，下一帧 StatusLine 之前的读数会显示在
旧账号名下。没有这样的身份或读数结束了签出状态时保持未确认。

- **原生路线门禁。** 依次读取 CLI 根 `settings.json` 与经版本验证的
  `cache/onboarding.json` 非凭据字段：`modelProvider == "gemini"` 为
  `non_subscription`；`gcp.project`/`gcp.location` 非空或已证企业/ADC 路由为
  `route_conflict`；未知非空 `modelProvider` 或不可判定配置为 `route_unknown`，暂时隐藏
  读数并暂停主动读取、捕获与测量，但不删除前代个人记录；缺省或空 `modelProvider` 且无
  冲突为默认个人 OAuth 路线，无观测时为 `never_probed`。只有官方查询快速返回的
  `Authentication required.` 或经版本验证的 StatusLine 退出信号才确认 `signed_out`。
  首次阻断为 `applicable: false`、`failure` 与 `quota_context` 均为 null，文本
  `Antigravity: not applicable, <reason>`；前代额度因换号、退出、非个人路线或密钥重置失效时
  为 `applicable: true`、`quota_context {invalidated_at, reason}` 且无窗口。
- **StatusLine 捕获。** `agentdeck desktop quota-statusline enable|disable --client
  antigravity --format json` 管理独立的同意 `quota.statusline.antigravity`（默认关闭）、
  私有恢复记录、指纹与所有权，省略 `--client` 仍为 Claude。启用只把
  `~/.gemini/antigravity-cli/settings.json` 的 `statusLine` 换成
  `{"type":"command","command":"<AgentDeck> quota capture --client antigravity","enabled":true,"stack_with_default":true}`，
  保留原值（或缺键）、默认栏与链式命令；预览、写入、补偿和读回持有
  `quota-refresh.lock`。停用按所有权与指纹恢复，结果为 `write_refused`、
  `disable_write_refused`、`config_changed`、`owner_mismatch` 或 `restore_incomplete`
  等安全原因。`desktop quota-settings` 增加按端的 `statusline_clients` 与
  `statusline_restores`，旧字段继续表示 Claude。隐藏的 `quota capture --client
  antigravity` 先逐字节转发原命令 stdin/stdout，再在 200ms 内只打开已有核心库写入，
  任何失败都放弃本次捕获并退出 0。
- **窗口与身份。** 只读 `quota.<bucket>` 的 `remaining_fraction`、`remaining_amount`、
  `reset_time`、`reset_in_seconds`、`disabled`，以及顶层 `plan_tier`、`banked_resets`、
  `email`；`context_window.*` 永不用于额度。有限且在 `[0,1]` 的 `remaining_fraction`
  换算为 `used_percent`，其余为 null；`remaining_amount` 只作无单位原始整数出现在 JSON；
  `disabled` 桶写入同代墓碑并排除出投影、归属、采样与提醒。`reset_time` 有效且晚于 Unix
  纪元时采用；不晚于纪元时按未报告处理，且不再参考旁边的秒数；没有有效 `reset_time` 时
  采用观测时间加正数 `reset_in_seconds`。时长与名称来自“当前生产 profile”列出的四个已知
  桶名，其他桶为通用名称和未报告的时长。`plan_tier` 随 StatusLine 帧或带可比较邮箱的读数所确认的身份一起保存，
  可在词之间含单个空格（如 `Google AI Pro`），该放宽只适用于 Antigravity 来源，与账号地址
  重复的名称被拒绝。重置次数为 `not_reported`。邮箱只在 Go 内用独立 `quota-identity-antigravity.key` 派生
  HMAC，原值不落盘；`attribution_confirmed` 要求当前身份新鲜、至少一窗且全部窗口（含因
  篇幅省略者）同号。确认换号、退出、非个人路线或密钥变化在同一事务推进代次并清除窗口、
  套餐、Credits、提醒、身份关联与测量。
- **版本与形状准入。** 主动查询只执行 `exec.LookPath("agy")` 得到的官方 `agy`，仅
  `exec.ErrNotFound` 时检查经链接、所有权、写位、sticky 与 Darwin ACL 校验的
  `~/.local/bin/agy`；拒绝 App Bundle 与 ACP 路径。子进程使用白名单环境（去除
  `GEMINI_HOME`、`ANTIGRAVITY_*`、`AGY_*`、凭据、代理与路由变量），不经 shell，stdin
  直接 EOF。能力按可信可执行文件身份缓存在状态根的私有文件
  `quota-capability-antigravity.json`（0600，不进核心库、设置或备份），键为真实路径、
  dev、inode、大小、mtime、ctime、mode、uid 以及构建的版本格式与响应解码器的摘要。
  只有缓存缺失或失效、预算足够，且构建带有版本格式和该入口可用的解码器（usage 解码器；
  人工入口另可为旧版 `/quota` 形状）时，每个周期最多执行一次 `agy --version`。解析为
  1.5.22 及以上为 `usage`；更早版本只有为该确切版本登记了 `/quota` 形状才是
  `legacy_quota`，否则为 `unsupported`；查询失败、超时或无法解析为 `unknown` 并按现有
  退避（从一个间隔起倍增，上限 1 小时）重查。`unknown` 只在退避期内有效，其他结论保持到
  可执行文件身份或登记集合变化。`usage` 不需要为确切版本登记：响应按结构准入。旧版 `/quota`
  仍只在为确切版本登记了形状时执行，目前没有登记。启动前发现
  可执行文件被替换则放弃本次查询并作废缓存。
- **人员显式手动。** 只有人员亲自运行
  `agentdeck desktop quota-refresh --format json --manual` 或用指针/VoiceOver 激活菜单栏
  「手动刷新」才可查询。门禁通过时（已签出的个人路线仍可人工查询以确认重新登录），`usage` 能力执行一次 `agy usage --json`，
  `legacy_quota` 执行一次 `agy -p "/quota" --output-format json`，usage 失败不改用 `/quota`。
  本次额度查询成功后，须已登记 Credits 形状，且本次结果或当前同代同账号观测证明适用，
  才可在同一截止时间内再执行一次 `agy -p "/credits" --output-format json`。
  只发布 `credits_reported` 与
  `credits_source=antigravity_credits`。缺能力或形状时额度命令执行零次，
  `gate_reasons.antigravity` 为 `probe_failed`；已执行但解码器不接受的响应为
  `parse_failed`（`failure_detail=shape_invalid`）；任一输出流出现
  `Authentication required.` 立即回收进程组并提交 `signed_out`。usage 响应不带账号，
  因此处于签出状态时，返回至少一个可用窗口的人工读取会结束签出状态，读数按未确认保存；
  计划读取不查询已签出的客户端。已有查询在途时人工请求为
  busy。`--manual`、`--local-only`、`--legacy-manual` 两两互斥，冲突为
  `invalid_argument`、退出 2。
- **共享周期门禁。** 只有无标志的 `desktop quota-refresh` 评估计划读取，桌面启动、唤醒、
  来源变化、定时完整刷新与 30 秒检查共用同一到期判断。到期需读取开启并选中、路线门禁通过
  且当前代未签出、投递守卫已校准、距 `usage_attempted_at` 满一个间隔、不在失败退避期，
  且没有比一个间隔更新的合格未禁用窗口（StatusLine 或已存 usage）。到期时先记录尝试时间，
  再最多执行一次版本查询和一个 `agy usage --json`，与 Codex/Claude 共用 50 秒预算和单飞；
  遇到在途查询时本次跳过。计划读取不执行 `agy -p`、不查 Credits、不落定采样端点，旧版、
  未知或不受支持的能力不查询。成功发布 `antigravity_quota` 窗口并清除退避；普通失败、
  超时与 `parse_failed` 保留同代旧窗口及年龄并退避；`signed_out` 后暂停计划读取，直到
  StatusLine 或人工刷新确认重新登录。人工和计划读取在发布前重新核对读取开关、当前选端、
  原生路线与账号代次。已被替换代次的迟到结果会被丢弃，保留当前账号的窗口和归属。
- **旧入口与本地路径。** `--local-only`、隐藏的 `--legacy-manual`（⌘R、Provider 切换及
  其他非按钮旧手动入口）、`watch` 与 `quota sample` 只在本地重验资格、已存读数与年龄。
  FSEvents 和会话日志事件处理本地变化，排入的来源变化完整刷新走共享周期门禁。
  Codex/Claude 在 `--legacy-manual` 下保留原手动策略。
  `agentdeck quota` 在一个只读事务中读取已存投影与获准静态信息，不写库也不执行 `agy`：
  未知百分比显示 `—`，未知重置为 `reset time not reported`，文本不显示原始余量，适用时
  另列 `Credits: reported  (via antigravity_credits)`。含 Antigravity 的刷新按已提交的
  SQLite 代次校准该端投递守卫；提醒 envelope 带按端 `data.state_root_ids`，旧单值只绑定
  Claude，Antigravity 缺证明时过滤该端，禁用、未知百分比或无重置时刻的窗口不提醒。
- **当前生产 profile。** 发布构建按响应结构准入官方 usage 读取，与 Codex、Claude 的读数
  准入方式一致，不再按 `agy` 版本逐个登记响应形状。`agy --version` 每个可执行文件只读一次
  并缓存：输出整体须为 `MAJOR.MINOR.PATCH`，且只用来判断 `usage` 子命令是否存在，因为早于
  1.5.22 的 `agy` 会把 `usage` 当成提问并启动会话。1.5.22 起，计划读取和人员显式手动读取
  执行 `agy usage --json`，仅当 `status` 为 `SUCCESS`、命令为 `usage`、`num_turns` 为 `0`、
  桶 id 不重复且每个桶带 0 到 1 之间的 `remaining_fraction` 时接受，否则返回 `parse_failed`；命令本身失败返回 `probe_failed`。
  因此 `agy` 更新不需要 AgentDeck 发新版。`gemini-5h`、`gemini-weekly`、`3p-5h`、`3p-weekly`
  四个桶在 usage 读取与 StatusLine 捕获中统一命名为 `Gemini` 与 `Claude and GPT`，时长为
  300 与 10080 分钟；其他桶保留通用名称和未报告的时长。usage 的桶按桶 id 排序，与 StatusLine
  的顺序一致；usage 响应的键名不区分大小写也必须互不相同。重置时间不晚于 Unix 纪元或剩余
  秒数为零时按未报告处理。usage 响应不带账号和套餐，单凭它不确认身份。`/quota` 与
  `/credits` 形状未登记：早于 1.5.22 的 `agy` 不查询，Credits 从不查询。结构依据
  `agy` 1.5.25 与 1.5.26 的实测；合成夹具不登记为原生证据。未注入登记表的测试进程不执行
  任何 `agy` 命令。
- **测量。** `quota sample start|finish|cancel --client antigravity --session <id>` 从不执行
  命令，也不消费登记前的读数。`quota_antigravity_samples` 保留一条活跃记录
  （`pending_start`、`active`、`pending_finish`）和一条最近完成记录。无活跃记录的 `start`
  保存 `pending_start` 并退出 0（`Waiting for a start reading`）；已结算的 `active` 上
  `finish` 保存 `pending_finish`（`Waiting for a finish reading`）；重放返回既有状态，
  同会话无活跃记录时 `finish` 回读最近完成。`finish` 遇到 `pending_start` 或未结算为
  `unsettled`，他会话活跃为 `measurement_conflict`，无可重放为 `measurement_missing`
  （确认换号时文案为 `The sampled account changed`），读取关闭或未选为 `probe_disabled`，
  非个人、未知路线或已签出为 `not_official`，均退出 1。`cancel` 只清除匹配的等待或活跃
  记录，退出 0 并返回 `data.status=missing`。等待端点只由 `conversation_id` 完全相同、
  入口时间不早于登记的 StatusLine 捕获，或登记后发起并绑定该端点的人员手动查询落定；计划、
  后台和只读路径不落定。落定要求原 token、账号代次及至少一个合格窗口。已证账号冲突会
  拒绝端点。缺可比账号证据时，其他条件合格的端点仍可落定，估值保留 `account_unverified`。
  终点另要求用量已结算且最后一次调用早于端点起始。估值新增 `pending_start`（`coverage=unknown`、`windows=[]`）与
  `pending_finish`（仅 `before`，`measurement_in_progress`）；来源标签为
  `Antigravity status line` 与 `Antigravity /quota`（后者也用于 `agy usage --json`）；异源为
  `window_unverified` 且 `assumptions: []`，未证池为 `pool_unresolved`。
- **操作者门禁。** 真实客户端验收分别登记。G1 是安装后的验收检查，不再拦住 usage 读取
  （它按结构准入随版本发布）；G2 至 G4 未通过只阻塞对应能力。G1 官方查询（版本格式与
  脱敏 usage JSON、无提示与新会话、每次人工动作一次查询加条件 Credits、至少两个间隔内每个
  到期周期最多一次 usage、关闭或取消选中后停止、快速签出、旧版人工回退与周期降级）；G2 原生
  StatusLine；G3 WidgetKit；G4 登录隔离。门禁只记录版本、脱敏结构、状态和可复查条件。
  自动化测试与代理永不运行真实 `agy`，包括 `agy usage` 和 `agy --version`。

## Desktop

### 在菜单栏和小组件中查看计价

打开菜单栏归因视图的 **By model**，将指针移到模型上，查看计价依据及已有的
未计价原因。Trust 中号布局在有映射时显示已映射标识数，未计价标识数大于
零时也会显示。大号布局可显示简短的计价依据。

在 **Health** 中查看 **Price catalog age**。如果有 **Copy update command**，
可以复制命令后到终端运行。使用自定义状态目录时，把同一个 `--state-dir`
参数加到 `price update` 前。

在线更新成功后，可刷新菜单栏查看新确认。用 `agentdeck price status` 检查
价格目录是否可读。若仍报错，用 `agentdeck doctor` 查看 `usage` 错误，保留
当前状态并报告读取错误。小组件不显示目录过期提醒。

`desktop snapshot` 是 macOS host 可调用的稳定 JSON-only helper
入口。它不扫描源日志、不创建或迁移数据库、不修改权限，也不联网：

```bash
agentdeck --format json desktop snapshot --wire-version 1 --recent-limit 5
```

`--wire-version` 当前只支持 `1`；不支持的版本返回
`unsupported_wire_version`。`--recent-limit` 默认为 `6`，允许 `1` 至
`20`；越界返回 `invalid_recent_limit`。两类输入错误都使用 JSON error
envelope 写入 stderr 并退出 `2`。省略 `--format json` 或选择 text/NDJSON
同样作为输入错误拒绝，desktop host 不得解析 text output。

成功响应使用标准 envelope、`command: "desktop.snapshot"` 和独立的
`data.wire_version: 1`。`data` 始终包含 `provider`、`usage`、`sessions`、
`health`、`subscription` 五个 section 及各自的 `available`。旧 wire-v1 payload
缺少 `subscription` 时解码为 unavailable，不提高 `wire_version`。
应用端可选的 `data.pricing.scopes[].periods[]` 按客户端和期间提供
`pricing.cost`，以及 `models`、`tiers`、`providers`。模型行包含
`client`、`model`、`cost`、`share`、`calls` 与可选 `unpriced_reasons`。
旧 payload 继续使用原金额展示。App Group v1 仍从 `data.usage` 构造，
旧金额与覆盖字段保留既有口径。
`sessions.work_signals` additively
包含 `activity`、`workflow`、`tooling` 三个 family；每个 family 都有自己的
`available` 与按 `period`、`client` keyed 的 bounded `items[]`。producer 固定生成
`today|7d|30d` x `all|codex|claude|antigravity` 共 12 个 positions；Activity 保持四个 category 的固定顺序，
Workflow 使用与 `usage signals` 相同的六个 nullable fields，Tooling 最多五个 non-empty
fixed-kind rows 和 top MCP pair。旧 payload 缺少整个 `work_signals` 时三族均解码为
unavailable；单族缺少一个 position 不会让同 scope 的其它已捕获族失效，也不提高
`wire_version`。任一只读 section 失败时，
其余 section 仍返回；命令退出 `0`，envelope 标记 `partial: true` 并加入
稳定的 `*_unavailable` warning。只读数据库 close 失败会加入
`state_close_failed` 或 `sessions_close_failed`，但不丢弃已解码 section。
空数组和 map 不返回 `null`。

wire v1 与 App Group schema v1 以增量方式加入 Antigravity：用量、会话、计价、工作信号、
会话范围与 Widget summary 使用 `all|codex|claude|antigravity`，Provider 投影仍为两端。
缺 `antigravity` scope 的旧 payload 对该端为不可用而非空，明确的空 scope 才显示为空。
订阅窗口的 `used_percent` 为数值或 `null`，Codex/Claude 读数仍为数值；每个窗口都有
`shared`，Antigravity 窗口总带 `remaining_amount`（无单位非负整数或 null）、`pool_key`、
`precision_pp`，来源为 `antigravity_statusline` 或 `antigravity_quota`。可选
`selected_clients` 表达已选额度客户端（无选端为 `[]`，未知时省略）；Credits 只以
`credits_reported`、`credits_source` 出现，不含余额。App Group 额度窗口排除
`remaining_amount`、池、精度与 Credits。未知来源与原因按字段降级。

快照中的 provider 只含 client、provider 名、selected time 和
`via_wrapper`；usage 只含本地当天范围、聚合 token/count、nullable cost、
pricing completeness、unpriced count 与 warnings；recent sessions 只含
client、session ID、project label、model 和 first/last time；health 只含
聚合状态与安全的 check metadata。响应不含 credential/reference、endpoint、
header、config content、source path、完整 project path、raw session content、
prompt/response、tool argument/result 或 machine identity。

完整和 partial 的 canonical v1 envelopes 位于 `desktop/fixtures/v1`。Go
contract tests 与后续 `AgentDeckShared` Swift `Codable` decoder tests 必须读取
同一文件，不能维护两份样例。

**应用更新（Sparkle 2）。** 官方发布构建的 `AgentDeck.app` 使用 Sparkle 2 的
标准行为检查、下载、校验并原位替换新的正式版，交互安装后重启应用（「退出时安装」不主动
重启）。退出时安装后到再次打开 App 之前，小组件可能暂时没有新版扩展登记。这一段没有验证旧组件是否照常显示。
当前用户无法写入安装位置时，Sparkle 安装器可请求 macOS 管理员授权。入口位于菜单栏图标右键菜单的「检查更新…」
（后台发现更新且未在前台显示时为「有可用更新…」）以及设置「通用」页的「应用更新」组。
未经用户同意不发出任何更新请求，同意来源只有三种：第二次启动时的 Sparkle 标准询问、
设置中的「自动检查更新」开关、以及用户主动点击「检查更新…」。前两种同意定时自动检查；
第三种只同意这一次检查（以及用户在随后的标准窗口中选择安装时下载对应更新包），不改变
自动检查开关，也不算同意后续自动检查（若尚未答复首次询问，下次启动仍会照常询问）。
系统信息上报保持关闭，请求仅访问本仓库 GitHub Release 的 `appcast.xml` 与对应正式版
ZIP（发布说明内嵌），不发送 AgentDeck 用量、账号或状态数据；「自动下载并安装」开关
默认关闭。仅官方发布构建包含更新器；开发构建、本地构建与普通自动化测试不含更新器，也
不显示菜单项与设置组。CLI 不提供 `update` 命令；跨核心 schema 升级不做自动本机备份，
安装成功不等于数据可降级（见[升级前备份与退回](#升级前备份与退回)）。Homebrew Cask
用户可同时使用应用内更新与 Homebrew 两种升级方式（Cask 声明 `auto_updates true`）。
除上述 Sparkle 更新请求外，Swift 应用不直接发起 HTTP，也从不直接读取客户端凭据；
开启订阅配额读取后，内嵌 CLI 的探测会启动已认证的 Codex/Claude 客户端，人员显式手动
或到期的计划读取还可按 Antigravity 额度规则启动官方 `agy`，客户端可能与厂商服务通信。

### OTel 用量采集

采集默认关闭，接收端仅监听本机 loopback，默认随 App 起停。开启不安装后台服务，
也不启用独立常驻引擎。状态中的配置、listener、最近事件与实际计量是不同事实。
无用量事件按入库顺序查看最近 4096 条（含导入记录），取其中接收器记录的最大接收时间。
窗口内没有接收器记录时，查询无用量接收器记录的精确最大接收时间。

| 命令 | 行为 |
| --- | --- |
| `telemetry status` | 只读接收端、计量、coverage/gaps、Codex Memories 与 exporter 状态；unknown 不推断为关闭或断连 |
| `telemetry config-preview` | 预览连接配置，不写入；本地 token 默认隐藏 |
| `telemetry config-preview --reveal-local-token` | 显式显示可复制的本地 token；勿放入共享日志 |
| `telemetry enable` | 启用采集偏好，不改 Codex 配置；App 未运行时不能据此声称 listener 正在运行 |
| `telemetry enable --write-codex-config` | 显式同意追加受管 `[otel]` 段；已有 exporter 或不可写时拒绝；成功后需重启 Codex 生效 |
| `telemetry disable` | 关闭采集，仅移除未被改动的受管段；用户自配或已修改的配置保留；不删除用量与 journal |
| `telemetry import <otel-json-file>` | 显式导入真实 OTLP JSON，执行相同校验与去重；unsupported/malformed 输入失败，pending 不计入总量 |

支持 text 与 JSON；成功输出到 stdout，错误到 stderr。成功诊断不表示历史完整。
Codex Memories 明确 off 时无需采集；unknown 不阻止开启。Memories on 且未采集时
提示 `codex_memories_usage_not_counted`。只保存用量、模型与必要身份，不保存提示、回答或工具输出。
JSONL 与 OTel 按每条观测对账，同一次执行只计一次，不会因重复导入或双来源而重复累加。
OTel 先计入时，JSONL 只与同一线程里可能是同一次执行的 OTel 用量比较；两边都有响应 ID
且不同，或这条 OTel 没有响应 ID、由本机接收器收到的时间早于这次执行经核实的本机开始时间
（它带记录时间时，记录时间还须有效且不晚于接收时间），都算不同执行。没有可能重叠的
OTel 时，这条 JSONL 单独计入；只有唯一一条可能重叠、响应 ID 相同，且模型、UTC 记账日和
各项 Token 都一致时，才由 JSONL 接替这条 OTel；其余情况保留已计入的 OTel，这条 JSONL
暂不计入，等待进一步证据。JSONL 先计入时，只有两边都有响应 ID 且不同才算不同执行：
没有响应 ID 且可能与之重叠的 OTel，以及响应 ID 唯一对上、模型、UTC 记账日和各项 Token
都一致的 OTel，都不再计入，以后也不会重新计入；有可能重叠但对不上的 OTel 暂不计入；
没有可能重叠的 OTel 按常规结算后计入，但同一线程仍有未发布来源检查点的旧式 Codex 日志用量时，它仍可能不计入。
一条 JSONL 到达不会撤出整个会话的 OTel 用量；会话里的 OTel 用量全部被接替后，该会话才
不再标记为 OTel 计量。仅有元数据不会抑制或替换 OTel 用量，删除来源也不会撤回任一方已
计入的用量。

### 桌面应用

v0.5.0 随发布提供 `AgentDeck.app`，一个 macOS 26 菜单栏应用；v0.6.0
沿用内嵌 CLI 作为数据与受管写入边界。应用以阅读为主，显式写操作包括
provider 切换和配额/提醒设置。

- **边界**：应用先异步恢复通过身份、版本和本地日期校验的 serving publication，
  再安排后台工作。空库优先导入今天，允许先显示明确标注的 partial 数据；未完成域
  保持 unavailable，不补零。打开与切换面板只读内存 publication，不等待扫描或额度探测。
  既有 version-1 `scan` NDJSON 与 `desktop snapshot` wire-v1 保持兼容，内部发布通知
  不混入公共 v1 事件流。helper 运行期间显示等待、检查、已提交
  导入计数和统计阶段。通过校验的发布可在刷新进行中交付；失败时保留最新可展示的
  快照和重试入口。关闭 popover 只分离显示，
  worker 继续，重开后读取当前 coordinator state。它不解析 text 输出、不直接读
  数据库、不直接读取凭据，除官方发布构建经用户同意发出的 Sparkle 更新请求外，也不直接发起
  HTTP。显式启用的 OTel 接收由受管 helper
  监听本机端口。可选的配额刷新会让
  Go helper 启动已认证客户端探测，可能产生客户端的厂商网络流量。Go helper
  与既有 AgentDeck 状态始终是权威，应用持有的一切都是它们的可丢弃投影。
- **升级后恢复旧快照**：当前核心 Schema 44 只复用同为 Schema 44 的桌面发布，且用量库
  和会话库均须支持覆盖存储 2。核心 Schema 43 也只复用同代发布。
  核心 Schema 42 改变了用量归属，只复用同为 Schema 42 的桌面
  发布，升级后由首次发布重新生成。核心 Schema 41 可在首次刷新前恢复符合条件的 Schema 40
  桌面发布，仍显示为旧数据并保留该快照自己的日期和覆盖范围。同一状态根、两库身份、
  会话 schema、本地日期、时区、内容格式及编译计价指纹都须符合要求。新结果未准备好
  会话区时，只有两种构建保留同日有效且已有会话区的磁盘缓存，一种是只构建当天数据，
  另一种是核心 41 替换旧的 40 发布。本次仍返回新生成的部分结果，下次启动时可读取
  保留且仍通过校验的缓存。普通同版本全量构建可用部分结果替换磁盘缓存，App 当前
  仍可继续显示内存里已通过校验的数据。缓存不可用时，启动可先显示当天已提交的数据，
  并由后续正常发布重建缓存。恢复快照不会显示上一轮的跳过计数。
- **升级后首次整理历史**：日志较多时，今天的数据可能先显示，7 天和 30 天的结果
  要等历史扫描完成。扫描期间，尚未发布的时段显示正在准备。今天还没有已确认的
  用量且来源覆盖不完整时，三个时段都可能显示准备中，金额暂不可用。历史窗口
  已发布后，切到没有数据的客户端不会重新触发整理提示。进度包含已提交和已跳过
  的文件，关闭弹出面板后扫描仍会继续。
- **本轮用量扫描提示**：启动扫描、手动刷新或后台更新完成后，若 App 能核对本轮的
  用量结果已完成、计数为正且来源覆盖明确，客户端切换上方会显示「本轮用量扫描 ·
  所有客户端合计」和「跳过了 3 条格式损坏的记录」。英文为
  `This usage scan · All clients combined` 与 `Skipped 3 malformed records`。
  有计数提示且用量域报告来源问题时，另显示「部分来源未能读取，仅统计本轮已返回的记录。」
  英文为 `Some sources couldn’t be read. Only reported counts are included.`。
  数字不随客户端或时段切换而变，也不能用来推断丢失了多少调用或金额。
- **提示何时消失**：App 实际开始下一次完整刷新时撤下旧数。计数为零、缺失或不合法，
  用量未完成或失败，来源范围未知，或没有可信的本轮终态时均隐藏。App 未收到的 CLI
  扫描、只刷新额度和重开面板不会改变本轮提示。退出后不会补显旧数。会话单独失败且进程退出与终态一致时，
  有效用量提示仍可显示，保留失败说明和重试。有可展示的快照时沿用它自己的日期，
  没有数据的首次失败不生成日期。参见[菜单栏中英文标本](../../prototype/README.md#菜单栏本轮用量汇总)。
- **菜单栏表面**：弹窗宽度固定为 420 点。quota、usage、breakdown、attribution、
  sessions 五个面板，加上不受筛选的 rhythm 区块。通知条显示刷新、Widget 发布和 schema
  等提示，部分提示可打开「运行状况」详情。页脚仅有右下角的「运行状况」入口。
  成功数据时间、完整刷新尝试与 Widget 发布状态相互独立：
  running/失败保留已有数据，Widget 发布失败不会把当前菜单栏数据标为 stale 或 badge。
  client（All、Codex、Claude、Antigravity）与 period 两个筛选器统辖适用的数据面板。
  顶栏的 Provider 按钮在同一弹窗内打开切换页，可查看 Codex 和 Claude 当前使用的
  provider 与连接方式。三个 work-signal 模块读取所选
  Client x Period item，渲染 captured summary cards 与 Activity、Workflow、Tooling
  details；每族只有在自身 unavailable 时保留 `Not captured yet`，可读但无该族数据的
  scope 使用 empty 或 `—`，不隐藏同 scope 已捕获的 sibling families。
- **显式写操作**：切换当前 provider 与更改 quota/提醒设置走内嵌 helper 的
  受管 CLI 路径；健康恢复按钮只复制命令或安全步骤，不替用户执行。阅读面板
  与 `desktop snapshot` 保持只读。
- **刷新调度**：启动刷新不受偏好影响。本地数据自动更新由文件事件触发，没有刷新周期：
  开启时，来源文件变化发起一次有限更新；唤醒或重新开启时发起一次有限校对，覆盖没有
  事件报告的变化；更新进行中到达的这些请求合并为恰好一次后续更新。关闭时 App 既不
  监听也不轮询日志文件。手动刷新与 provider switch 始终可用；quota 保持独立的
  single-flight lane 与调度，不发起数据更新。额度刷新的启动、唤醒、来源变化、定时完整
  刷新与 30 秒检查都以无标志的 periodic 调用 helper，共享 Antigravity 计划读取的同一
  到期判断；⌘R（独立键盘命令，刷新按钮不再绑定快捷键）、provider switch 及其他非按钮
  旧手动请求使用 `--legacy-manual`，对 Antigravity 只读本地；只有指针或 VoiceOver 激活
  顶栏「手动刷新」按钮才发送 `--manual`，每次动作一次，请求合并不能升级权限。
  Antigravity 的 FSEvents 监听三个原生根和已准入 T3 ACP 根的摘要库与侧车、两个获准日志名，以及 CLI 根的
  `settings.json`、`cache/onboarding.json`（含发现 ACP 新实例与新会话所需的目录层级）。其中 ACP 的文件、目录和丢事件只请求来源变化，不触发直接的本地额度重检；文件事件本身处理本地来源，可排入一次完整刷新，
  后者按共享周期门禁判断额度是否到期。
- **退出**：App 退出停止自身 watcher、接收端与 App-owned 工作，在 checkpoint
  暂停历史补齐；已经接受的有限 CLI 工作仍完成其范围。关闭 popover 不等于退出 App。
- **设置**：常规偏好包括自动更新本地数据（沿用原周期刷新偏好的存储：已存的值，包括
  明确的关闭，继续保留；没有存值时为开启，与此前版本一直进行的文件监听一致）、菜单栏显示值（cost / tokens / icon）、菜单栏范围（全部 client 或
  跟随面板筛选）与开机启动。开机启动控件渲染的是 `SMAppService` 报告的状态，
  而非开关的意图，因此系统拒绝是可见的而不是被默认成功。官方发布构建在「通用」页
  菜单栏组之后另提供「应用更新」组，包含「自动检查更新」开关、「自动下载并安装」开关
  （默认关闭；自动检查关闭时显示为关且禁用）、当前版本、上次检查时间与「检查更新…」按钮，
  直接绑定 Sparkle 设置；开发构建、本地构建与普通自动化测试不显示该组。配额设置另有
  读取开关、读取间隔（后台探测的基础间隔）、状态行授权、提醒开关、阈值和重置通知六项控件；依赖
  读取或系统通知权限的控件会显示不可用状态，不将关闭或失败解释为零配额。
  额度客户端为三个独立复选框（Codex、Claude 默认选中，至少保留一项）；状态行授权、
  忙状态、恢复与行内反馈按 Claude、Antigravity 分别跟踪，只消费 helper 返回的
  `statusline_clients`/`statusline_restores`，App 不直接读取
  `~/.gemini/antigravity-cli/settings.json`，开关在读回确认后才显示成功。读取间隔说明
  Antigravity 计划读取需要受支持的 `agy`，否则只读本地。会话来源弹窗使用同一三端列表。
- **本地化**：英文与简体中文同时提供。
- **状态**：应用不创建 state root、不执行迁移、不修改已提交的 SQLite 内容。
  卸载它不会影响 `~/.agentdeck`。

### macOS 小组件

在 macOS 的「编辑小组件」中搜索 AgentDeck，选择卡片和尺寸；用卡片的「编辑小组件」
调整它的客户端或时段。扩展声明六种小组件、17 种卡片与尺寸组合：

| 小组件 | 尺寸 | 可设置内容 |
| --- | --- | --- |
| 金额（Magnitude）、构成（Composition） | 小、中、大 | 客户端和时段 |
| 可信度（Trust） | 小、中、大 | 客户端；固定看今天 |
| 节奏（Rhythm） | 小、中、大 | 客户端；固定看 30 天 |
| 额度（Quota） | 小、中、大、超大 | 客户端；大号、超大号还使用第二客户端 |
| 客户端用量对比（Client comparison） | 仅超大 | 今天（默认）、7 天、30 天；无需选客户端 |

前四种用量卡可选全部客户端（默认），或单选 Codex、Claude、Antigravity。
信息文字以 11 pt 为设计目标，空间紧时先重排；浅色和深色下，填充与轨道、轨道描边
与底色的对比度目标均为 3:1。百分比条按实际比例填充：真零显示 `0%` 和实线空轨道，
未知显示 `—` 和虚线轨道。正值的填充不足一个物理像素时，轨道外有独立提示；正值按
原有精度舍入成 `0%` 时，读数旁会标 `>0`，供辅助功能读取的名称也会说明实际大于零。
中号和大号可信度卡会区分实际的 `0%` 计价覆盖、没有需要计价的调用和计价数据不可用。

**额度卡怎么选。** 小号看一个客户端最紧的一窗；中号保留该客户端实际报告的全部可读
窗口、每窗重置时间和状态（例如 Antigravity 的四窗），先重排，必要时才缩字。大号按
选择显示一个端块或上下排列两个端块。超大号固定给 Codex、Claude、Antigravity 各留
一列：有效主端先排，有效且不重复的第二客户端接着排，空位按 Codex、Claude、
Antigravity 的顺序补齐。
超大号的两个选项只改变顺序，一端没数据仍保留该列并说明原因。中、大、超大号不以
`+N` 省略可读窗口。最紧凑的布局仍放不下时，卡片会裁切溢出的区域，并提示
「当前尺寸无法容纳全部额度窗口」。
进度表示**已用**额度，75% 和 90% 仍是变色阈值；每端的已过期、
未确认或保留窗口的部分缺失可分别识别。读取开启、已选且适用的客户端，身份为
`identified` 且 `freshness=current` 时，各尺寸可显示已发布的脱敏登录，到
`current_until` 撤下。失效且无可读窗口时，只可显示符合条件的新一代当前登录，
并标注登录关联未确认。套餐在大号和超大号按其资格显示。

**已有大号额度卡。** 新卡的主端、第二客户端默认是 Codex、Claude。编译出的两个选择
列表只声明三个真实客户端，旧 `none` 只用于兼容。已放置的旧大号，如果系统实际交付
空的第二客户端且公开配置无法区分旧来源，保留主端单列；要增加第二个端块，主动选一个
不同的真实客户端并保存。重复选择或旧 `none` 仍是一列；未知值保留其不可用位置，
在超大号则跳过该选择并提示。系统如果已经返回具体的第二客户端（例如 Claude），卡片
按该值显示；它不等于空值，也不证明用户编辑过。整份配置读不出来也不表示第二客户端
为空。

**怎么看客户端用量对比。** 新增时选择独立的超大号「客户端用量对比」，不是把额度卡
或金额卡调大。三行按 Codex、Claude、Antigravity 排列，取自同一份快照的同一时段；
token 条以可用端中的最大值为共同刻度。缺客户端或缺所选时段时，该行说明不可用。
真实的零只来自可用的时段汇总。完整金额照常显示，包括 `$0.00`。金额不完整但有可信
的正额小计时，显示约数并标明「成本不完整」；没有可信金额则显示 `—` 和「无估价」。
计价覆盖单独按该端该时段已计价次数除以已计价与未计价次数之和：有未计价调用而没有
已计价调用是真正的 `0%`；两项都为零则显示 `—` 和「无需计价的调用」。缺计价数据
只影响覆盖，不会抹掉可用的金额或 token。

今天的走势用发布当天的小时桶，7 天与 30 天用截至发布当天的日桶。跨过午夜也不会把
旧快照的日期挪到今天。旧快照缺客户端时保留其不可用行，缺逐时数据时只少今天的走势
和高峰；其他可用读数保留。只有今天的启动发布也可能暂时没有 7 天或 30 天读数。
自发布数据的生成时间满 15 分钟进入变旧状态，超过 6 小时显示「已过期」和最后更新时间，
仍保留读数。共享文件读取失败时保留「客户端用量对比」的标题和已选时段，不以旧读数
代替这次读取。文件缺失或容器不可用时可打开 App 重试；文件不可读时等待下次刷新，
快照版本过新时按提示升级 App。

**刷新与验收。** App 原子写入脱敏的 App Group v1 快照，小组件只读这份文件；只更新
额度时可沿用上次的用量和生成时间。成功写入后，App 按各类卡片实际消费的数据请求
刷新；仅会话摘要变化只影响金额卡，额度变化影响额度卡。时间线请求系统在
3–5 分钟后再读取，没有有效提示时用 4 分钟，实际何时刷新由 WidgetKit 决定。
旧文件的额度选择、会话行等兼容规则见 [CLI 设计](cli-design.md#macos-widgets)。
从 v0.9.0-rc.4 原位升级至 v0.10.0-rc.1 后，实机确认额度卡的 Client 下拉列表
包含 Antigravity，Trust 中号和大号可查看计价说明，两种超大号卡片排版正常。
其他旧版升级路径没有实测，旧卡的选择以系统实际返回的配置为准。

### 桌面安装

```bash
brew install --cask kitdine/tap/agentdeck-app
```

Cask 安装 `AgentDeck.app`，并把内嵌 helper 与打包在 bundle 内的三种 shell
completion 暴露出来，因此 Cask 安装同时提供 `agentdeck` 命令。全局
`agentdeck` 命令只能由一个安装拥有：若已装有 CLI-only formula，Cask 会在
`preflight_steps` 阶段拒绝安装并给出两步迁移——

```bash
brew uninstall agentdeck
brew install --cask kitdine/tap/agentdeck-app
```

两个方向的迁移都不触碰 `~/.agentdeck`，Cask 卸载也只移除 App 自有产物。
`agentdeck-app-rc` 是对应的 opt-in RC 通道。直接下载的 `.dmg` 与 `.zip` 同样
随发布提供，两者携带同一个已公证并 staple 的 bundle。

新 Cask 由 Homebrew 创建、替换、回滚和删除 App，postflight 只登记已安装 helper。
单纯复制下载的 App 不等于取得状态所有权；使用支持的 Cask 或本地 App 安装方式。
Cask 不提供 `--takeover`，也没有授权修复命令。卸载退出 App、条件注销目标小组件后
由 Homebrew 删除 App/链接，不删除回执；登记路径消失后回执为过期状态，
doctor 使用既有 `receipt_missing`，下一安装不需接管即可登记。

同路径、同 channel 的正常 Cask 升级不需要额外所有权操作。postflight 仍先请求排他锁；
只有因 `owner_running` 取锁被拒、channel 为 homebrew_cask、没有暂存 source、
且有效回执已登记完全相同的 helper 路径和 channel 时，才不改回执而成功退出。
因此会话占用期间的这一升级仍可成功，ID/时间保持原值；正常取锁后重登则生成新值。
该放行不适用于其他路径、方式、formula 或 make/本地 App。

Cask 声明 `auto_updates true`，Homebrew Cask 用户可同时使用应用内 Sparkle 更新与
Homebrew 两种升级方式：Homebrew 升级由 Homebrew 替换并执行 `postflight` 登记；
应用内 Sparkle 更新在同路径原位替换 bundle，不执行 `postflight`，保留原有回执与
helper/补全链接，因此 `brew info` 与 Caskroom 记录的版本可能落后于实际版本。Sparkle
更新后再执行 `brew upgrade` 的行为由 Homebrew 处理。

### Cask 故障排查与已知限制

| 现象 | 安全下一步 |
| --- | --- |
| formula 冲突 | 按原提示卸载已安装的 CLI formula，再安装桌面 Cask；不要同时装两个通道 |
| `owned_by_other` | 保留当前安装；或先用原安装方式卸载它（如 make uninstall / make uninstall-macos-app），再重试本次 Homebrew 操作；不要给 Cask 添加 takeover 参数 |
| `owner_running` | 退出 App、停止 watch/telemetry、暂停相关客户端后重试；此拒绝用于回执尚未匹配本 Cask 路径/channel 等不满足放行条件的情况 |
| brew HOME 与系统账户主目录不一致 | 恢复正常调用环境后重试；不把回执改写到临时 HOME，也不手工复制回执 |
| 旧包升级在 `remove: no plugin at …` 失败 | 先保留旧 App、安装记录和回执，确认是否执行旧 Cask 的卸载定义；见下方边界，不直接删除或强制覆盖 |

首次安装登记被拒时，Homebrew 回滚本次安装。升级若因持续的 owned_by_other 或
HOME 不一致而登记失败，旧版本 postflight 也可能在回退时再次失败，最终 App 被移除；
修正原因后需重新安装，不能承诺失败升级总能恢复旧 App。

Homebrew 的文件替换不受 AgentDeck 所有权锁约束，所以不保证替换瞬间没有旧 CLI/worker
会话，也不保证和本地 App 同路径交错时的延迟清理安全。回执按路径/channel 判定，
不区别同路径新旧二进制世代。PlugInKit 的退出 0 伴诊断或输出格式变化仍有歧义风险；
条件注销不是所有真实 Widget 注册状态均已验证的保证。
Homebrew 的升级与重装会先执行同一份卸载，且不告知脚本当前是哪一种；卸载脚本在父进程链里
找到最近的 `brew.rb`，其命令为 `upgrade`、`reinstall`、`install` 或其别名 `instal`（对已安装的 Cask 执行
`brew install` 也是升级）时不注销 Widget，避免 App 在同一路径被替换期间
桌面上已放置的小组件被移除；判断不出时照常注销。升级执行的是已安装版本保存的卸载定义，
因此从带有该判断的版本起的下一次升级才生效。

从已发布旧 Cask 首次升级时，Homebrew 执行安装记录中的旧卸载定义。如果
`brew upgrade --cask agentdeck-app` 在 `remove: no plugin at …` 处失败，保留旧 App
及安装记录。对仍能启动的 `v0.6.5` 正式版，正常打开旧 App，等待其嵌入的 Widget
完成登记，退出 App，再重试原升级命令。可用只读查询
`/usr/bin/pluginkit -m -A -D -vv -i com.kitdine.agentdeck.widget` 确认结果包含
该旧 App 内 Widget 的确切路径。若启动或登记失败，保留原安装并提交缺陷报告。
更新 tap、新模板、brew reinstall 或 --force 都不保证绕过此问题；
不要自动编辑 Caskroom、手工删 App/回执或追加系统注册命令。

## Extension

Extension ID 是稳定资源标识，继续使用位置参数。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `extension scan` | 扫描 Codex/Claude/Antigravity 原生 plugin、MCP 和 skill；报告 found/added/updated/removed/unchanged 和排序汇总 | 无 | 无 | `agentdeck extension scan` |
| `extension list` | 列出发现的 extensions | `--client`、`--kind`：可选过滤 | 无 | `agentdeck extension list --client codex --kind skill` |
| `extension show <id>` | 显示 extension metadata 和 diagnostics | `id`：extension ID | `id` 必填 | `agentdeck extension show codex:skill:user:sample` |
| `extension doctor` | 只读分类陈旧库存、重复身份、管理漂移、原生路径不可用、发现失败和指纹同步不完整；输出原因与安全后续步骤 | 无 | 无 | `agentdeck extension doctor` |
| `extension adopt <id>` | 记录 AgentDeck 管理 metadata，不复制原生内容 | `id` | `id` 必填 | `agentdeck extension adopt codex:skill:user:sample` |
| `extension release <id>` | 释放管理 metadata，不删除原生 extension | `id` | `id` 必填 | `agentdeck extension release codex:skill:user:sample` |
| `extension enable <id>` | 请求启用；adapter 无可靠写入契约时返回 `extension_read_only` | `id` | `id` 必填 | `agentdeck extension enable codex:skill:user:sample` |
| `extension disable <id>` | 请求禁用；adapter 无可靠写入契约时返回 `extension_read_only` | `id` | `id` 必填 | `agentdeck extension disable codex:skill:user:sample` |

Antigravity 扩展 ID 形如 `antigravity:<kind>:<scope>:<native-id>`，类型为
`plugin|skill|mcp`。用户层只读 `~/.gemini/config/` 下 `plugins/`、`skills/`、
`mcp_config.json`、`config.json`、`skills.json`、`plugins.json` 中经验证的段，以及
`~/.gemini/antigravity/mcp_config.json`；项目层依次检查已准入项目根的 `.agents/`、
`.agent/`、`_agents/`、`_agent/`，按首个匹配层去重并保留冲突诊断。`GEMINI.md`、
`AGENTS.md`、`.agents/rules/*` 与 `hooks.json` 不是扩展类型。无经验证的原生开关时均为
`read-only`。`extension list --client antigravity` 过滤，`scan` 与 `doctor` 纳入全部支持端，
`show` 使用全限定 ID；扫描不启动扩展或 MCP，也不复制内容、密文或命令。

Skill discovery follows valid directory links for ordinary skills, `.system`
child skills, and a linked `.system` directory. Link target content changes and
target switches retain the canonical extension ID and produce deterministic
`updated`/drift results. A broken or cyclic link fails the scan atomically:
the prior inventory, managed flag, and adopted fingerprint remain unchanged.
After the link becomes valid again, scanning resumes without losing adoption.
Hidden skill directories remain excluded except for the explicit `.system`
namespace, and watch fingerprints never recursively follow link cycles.

## Backup

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `backup create [path]` | 创建加密 `.adb` backup；passphrase 不进入参数或环境变量；text 成功信息追加本机时区的 `created` | `path`：可选；`--include-sessions` | 无；path 默认受管 backup 目录 | `agentdeck backup create --include-sessions` |
| `backup list` | 列出默认 portable backup 目录；`MODIFIED` 在 text 中使用本机时区并在列名标出 | 无 | 无 | `agentdeck backup list` |
| `backup inspect <path>` | 解密、校验并显示 manifest，不恢复；`created` 在 text 中使用本机时区并在值后标出 | `path` | `path` 必填 | `agentdeck backup inspect backup.adb` |
| `backup restore <path>` | 恢复到空 state root；失败时补偿本次创建内容 | `path` | `path` 必填；目标 state root 必须为空 | `agentdeck backup restore backup.adb --state-dir /tmp/restored` |

Portable backup 只导出 `provider_credentials` 与 `credential_secrets` 当前 join 到的
credential，并只在内存和 age 加密 stream 中处理明文。`credential.key` 永不进入 archive；
restore 为目标机器创建新 key，并在一个 transaction 中替换 snapshot ciphertext。

### 升级前备份与退回

在新版 App、CLI 或后台进程第一次打开状态库之前完成备份。新版 CLI 执行
`backup create` 时可能先迁移源库。

以下命令请逐条执行。创建时输入非空备份口令，检查和恢复时各输入一次同一口令。
每次输入后按回车。终端没有口令提示，输入也不回显。请妥善保管口令。

1. **创建备份。** 用平时打开待升级数据的旧版 CLI。平时指定状态目录的，创建时带同一个
   `--state-dir`。创建命令不会覆盖同名归档，重做时另选文件名。

   **状态目录路径含 `%` 时，先用 v0.9.0 备份核心库，不要加 `--include-sessions`。**
   旧版可能把 `run%41` 当成 `runA`，误读相邻目录的会话库，检查核心 Schema 也发现不了。
   原地升级会保留现有会话索引，不需要重建。只有从仅含核心库的备份恢复时，才先重新设置
   原有的 `session exclude` 排除规则，再用 `agentdeck session rebuild` 从原始日志建立索引。
   旧会话检查点和日志中已不存在的内容无法还原。

   平时使用默认状态目录的，执行这一条。

   ```bash
   agentdeck backup create ./pre-upgrade.adb
   ```

   平时指定状态目录的，改用下面的命令。将 `./daily-state` 换成你平时指定的目录。
   仅当路径不含 `%` 且需要备份会话索引和检查点时，才在创建命令末尾加 `--include-sessions`。

   ```bash
   agentdeck --state-dir ./daily-state backup create ./pre-upgrade.adb
   ```

2. **检查归档。**

   ```bash
   agentdeck --format json backup inspect ./pre-upgrade.adb
   ```

   从核心 Schema 40 升到 41 时，确认 `data.database_schemas["agentdeck.sqlite3"]`
   为 `40`；从 41 升到 42 时确认为 `41`。该字段只确认数据库格式。备份源由创建命令的状态目录决定。若创建时指定了 `--include-sessions`，
   确认 `data.database_schemas` 中也有 `sessions.sqlite3`。

3. **确需退回时，先恢复到空目录。** 优先使用仍支持当前核心 Schema 的构建。需要旧版时，
   用匹配的旧版将所选升级前备份恢复到另一个空状态目录。

   ```bash
   agentdeck --state-dir ./restore-check backup restore ./pre-upgrade.adb
   ```

   保留当前状态。切换前，把恢复出的数据与当前状态逐项对比，核对备份执行期间及之后
   新增、修改和删除的内容。清单的创建时间只作参考。

备份保留所含数据库的便携索引事实和检查点。清除 Antigravity 本机发布证明只作用于
私有副本。恢复时也会在目标可供扫描前去除证明，目标机须有新的合格发布才能借证。

本版使用 `--include-sessions` 时，只读打开所选状态目录下的会话库，目录名中的 `%41`
按原文处理，不会改读名字中对应位置为 `A` 的目录。会话库不存在时不会创建它。

只支持核心 Schema 40 的旧版无法打开 Schema 41 核心库，也无法恢复含该库的归档；只支持
Schema 41 的旧版同样无法打开或恢复 Schema 42。只支持 Schema 43 的旧版无法打开或恢复
Schema 44。备份保留已计入的用量、已确认的对应关系、
脱离来源的记录和暂缓的候选；恢复后，暂缓的候选在新机器取得有效的本机证据之前仍保持暂缓。
`backup inspect` 仍可能成功，恢复前请核对 `data.database_schemas`。独立会话库仍显示 Schema 1，
因此这个版本号无法防止旧写者破坏新证明。避免在同一个状态根混用新旧 App 或 CLI。
手工改低 schema 数字不能完成降级。

从第一次解析状态路径到数据库连接全部关闭且清理完成前，保持状态目录、上级目录和
数据库文件的位置不变。移动或替换这些路径前先结束 App、监视进程及其他读写者，
包括仍持有空闲连接的进程。路径在两次检查之间被换走再换回时可能无法察觉。
SQLite 正常轮转侧文件与客户端替换外部日志仍受支持。
安装回执、ownership.lock、安装方式私有清理清单与 helper 副本不属于便携状态，
不进入备份；恢复数据不会为目标机器或新路径认领安装身份。

便携备份保留三个客户端的 `origin_overrides` 和 `origin_preferences`。恢复时校验客户端、
会话键、选择值、`revision` 和唯一性约束。额度状态只属于本机。导出私有副本与恢复目标都清空 `quota_windows_v2`、
`quota_envelopes_v2`、`quota_identities`、`quota_alert_notices_v2`、
`quota_session_samples`、`quota_antigravity_samples` 及存在的旧额度表，并删除全部
`quota.statusline*` 设置（含 `quota.statusline.antigravity`），保留读取与选端偏好。身份密钥、
原始身份或探测数据、StatusLine 管理与回滚记录、指纹、投递守卫与代次、App Group 和
`quota-capability-antigravity.json` 都不进入归档。恢复不复制 Antigravity 原生会话文件，
也不写 Antigravity `settings.json`，目标机从自身原生来源和重新授权重建。

## Doctor、Watch、Run、Version、Help 与 Completion

运行 `agentdeck doctor`。能识别当前目录时，查看 `price_freshness`，了解
目录是否已过期或时效未知。最近一次尝试失败时，如果失败时刻缺失、晚于
时效依据，或者依据缺失或在未来，该行可解释失败。

如果 `price status` 仍报错，查看同一报告中的 `usage` 错误。时效恢复后
这个读取错误仍可能存在。保留当前状态并报告读取错误。

| 命令 | 含义与典型用例 | 参数与 Flags | 必填规则 | 示例 |
| --- | --- | --- | --- | --- |
| `usage hook setup\|status\|remove` | 安装、检查或移除 Codex/Claude 的 AgentDeck-owned session-route Hook entries；不修改无关 hooks，Codex trust 限制由 status 明示 | `--client codex\|claude\|all` | 可选；默认 `all` | `agentdeck usage hook setup --client codex` |
| `doctor` | quick read-only diagnostics；检查 key 权限、按 sealed key version 推导的 key ID、算法/版本、nonce 和 secret ownership，不解密。quick 与 full 都会在开启了 Antigravity 额度捕获而其设置里已没有 AgentDeck 登记的状态行命令时，报告 `antigravity_capture_inactive` 与重新开启的命令；某个客户端的额度锁文件被替换或损坏、新读数无法保存时，报告 `quota_delivery_unavailable`，恢复方式是 `agentdeck desktop quota-refresh --manual --format json` | `--full`：额外认证全部 credential ciphertext，并增加 usage、session、extension 和价格深度检查 | 无 | `agentdeck doctor --full` |
| `state migrate` | 显式将本地核心库与会话库迁移到当前 schema；doctor 永不自动迁移 | 无 | 无 | `agentdeck state migrate` |
| `watch` | 前台监控 local sources；复用各 domain 已成功 scan 的 checkpoint，不重复 bootstrap 已完成的扫描；text 行首时间使用本机时区并在值后标出，NDJSON 保持 UTC | `--interval <duration>`；`--domains <list>` | 均可选；interval 默认 `1m`，domains 默认 `usage,session,extension` | `agentdeck watch --interval 30s --domains usage --format ndjson` |
| `run <codex\|claude> [-- <args...>]` | 兼容的低层 launcher；启动客户端并建立 exact/estimated usage attribution，允许无 child args；session resume 以 Hook boundary 为主 | client：位置参数；dash 后参数可为空 | client 必填 | `agentdeck run codex --` |
| `version` | 输出 release、commit、branch、Go version 和 UTC build time | 无 | 无 | `agentdeck version --format json` |
| `help [command-path]` | 显示 root 或指定命令帮助 | command path 可选 | 无 | `agentdeck help credential update` |
| `completion <bash\|fish\|zsh>` | 只输出指定 shell completion script | shell | shell 必填；PowerShell 不支持且不出现在 help/completion 中 | `agentdeck completion zsh` |

新版在持有者信息写完整后才原子发布锁。旧版或断电留下的空锁、残缺锁会阻止继续扫描，
程序保留原文件。用 `agentdeck doctor` 核对 `state_lock` 和 `scan_lock`。若显示
`lock_legacy`，先确认没有进程持有该锁，再按提示手动处理并重试。不能仅凭文件年龄判断。

`version` 的 `UTC Build Time` 是例外：它是构建时注入、用于跨机器比较的 immutable
release/support identity，不是运行时领域 instant，因此保持固定 UTC 格式，并在字段名中
明确标出 UTC。

Doctor quick/full 使用同一 Core Schema 契约。当前最大支持版本为 42。只读路径读取
Schema 39 时为原生 Antigravity 字段补默认值或空值，读取缺少证明列的旧库时按无证明
处理。39→40 和 40→41 各自在状态根锁内以单个事务迁移，失败回滚，已达到的版本跳过。
40→41 为用量检查点增列并更新版本。旧检查点
继续保护既有前缀，不回填证明，也不重扫历史。41→42 同样在状态根锁内以单个事务完成，
不会为补记来源身份重读来源日志。会话库按自己的列迁移处理，版本仍为 1。
超前版本在原库可写打开或创建原库侧车文件之前被拒绝。例如 Schema 99 报告
`database` check、`schema_ahead`、`count=99` 和 `supported_count=42`，缺省
`recovery_command`，文本提示升级 AgentDeck。

v0.7.0 的历史支持版本是 35。当时旧 Schema 12 报告 `schema_outdated`、`count=12`、
`supported_count=35` 和可复制的 `agentdeck state migrate`。完整 Schema 35 报告 `ok`
及 `count=35`。声明受支持版本却缺少 `usage_tool_calls` 时报告 `schema_incompatible`。

缺失状态或无法打开 core 库而提前结束时，JSON envelope 设置 `partial: true`，
`warnings` 包含 `checks_skipped`，text 明示剩余检查未运行。成功输出诊断报告仍退出
`0`；普通读写命令因 `schema_ahead` 拒绝时退出 `1`。已有元数据损坏处理不改成
未来版本错误。Text 和 JSON 都不输出原始 SQL、SQLite 查询或驱动错误。
`state migrate` 的 text 成功信息明确确认完成，JSON 返回 `migrated: true`。
普通命令确定要写入旧版状态时也会自动按顺序迁移；并非只能手动迁移。
Schema 35 会清空旧会话分类缓存并使相关派生投影失效；下一次正常扫描重新分类前，
既有会话可能暂时显示 `unknown`。保存的分类偏好和人工覆盖不会被清除。
已发布 v0.6.5 支持 core schema 30，v0.7.0 支持 35；可重建的 sessions 索引单独按列检查，
不能将 35 当作它的版本。降级二进制不会降级数据库，恢复时使用兼容版本或已验证的升级前备份。

正常 telemetry settle 会按当前接纳规则，每批最多重新评估 2,000 条以前因 producer
不受支持而保留的 capture-only observation；有 conversation 的记录再进入归属结算，
缺失 conversation 的仍不计量。该过程保留 observation 身份，并继续遵守 JSONL 优先归属。
旧安装升级到 v0.7.0 时，安装渠道必须先登记 ownership；Cask postflight 负责登记。
未登记的非 owner 遵循隔离开发状态根和客户端写入拒绝规则，不会自动接管真实状态。

### 安装与状态访问诊断

`installation` 始终排在 `state` 前：拥有者为 ok、reason 是安装 channel；
未安装为 warning / `not_installed`，reason 说明缺失、损坏或其他拥有者等原因。
formula keg 的可复制恢复命令是 `agentdeck install claim`。JSON 复用已有 check 字段，
不显示自身或另一个拥有者的安装路径。

已安装且未短路的报告还运行 `managed_command_owner`，检查受管 Hook/statusline
绝对路径是否指向当前拥有者。`managed_command_owner_mismatch` 会标明受影响客户端，
按 recovery_command 重新 setup Hook/statusline。基于 PATH 的命令只标为
`path_resolved`，因为实际客户端环境的 PATH 无法由 doctor 复现，不是已核验其实际程序。

该检查也覆盖 Antigravity StatusLine 命令（本安装的结构化
`quota capture --client antigravity` argv）。`reason` 按 `claude,codex,antigravity`
去重排序。仅 Antigravity 失配时 `next` 为
`Antigravity status-line command points to another AgentDeck installation and is ignored.`；
混合失配先输出
`<Claude / Codex / Claude and Codex> managed commands point to another AgentDeck program and are ignored.`，
再接 Antigravity 句与
`For Antigravity, use agentdeck desktop quota-statusline enable --client antigravity --format json.`。
JSON `recovery_command` 与文本 `recovery:` 只给首个命令：两端 Hook 为
`agentdeck usage hook setup --client all`，单端 Hook 为对应端，Claude 状态栏为
`agentdeck desktop quota-statusline enable --format json`，其余为 Antigravity 恢复命令。
Antigravity 不新增独立检查名，doctor 不探测额度也不接管客户端配置。

未安装程序显式请求真实根时，doctor 不访问该目录，只输出 installation 与
state（error / `state_ownership_refused`）两项，成功 envelope 的 partial 为 true，
warnings 为 `["checks_skipped"]`，仍 exit 0。文本说明
`the requested state directory was refused; no other diagnostics ran`。
已安装的程序等不到所有权锁时，doctor 同样只输出这两项，installation 为 ok，
state 的 reason 为 `ownership_busy`，下一步是等另一个程序结束后重试。锁文件打不开时
state 的 reason 为 `ownership_lock_unavailable`，下一步是检查锁文件的访问权限。
隔离根不存在则保留原 state_missing 短路语义；不把未执行检查当作已通过。
已安装正常访问以及 schema_ahead 的版本对、退出码和只读诊断契约不变。

Hook/statusline 因安装所有权拒绝时 stdout/stderr 为空、exit 0，不写拒绝记录。
`hook-refusals.json` 仍只记录原有 schema_ahead 场景，不记录安装拒绝。

若此前 Hook 投递被拒绝，doctor 还会在数据库检查前读取 `hook-refusals.json`，
显示 `hook_deliveries_dropped` 和丢弃计数，且只在记录的 `stored` 仍高于当前支持版本时
显示。任何成功读写打开 core 库的命令都会尽力清除记录；失败打开保留它。升级到支持
该版本的二进制会停止显示警告，但不等于删除文件；doctor 等只读入口不会清除它。
记录不进入备份，并发下的计数不是精确投递账本。

Doctor 正常完成路径还会追加只读 `launchservices` check（resource
`launchservices_registration`）；已有提前返回、partial、check 顺序及退出语义保持。
Host 使用 NSWorkspace URLs 与 Finder 正对照，Widget 单独使用 targeted PlugInKit；
这不是全库扫描，也不证明 OS 实际选中了哪一份。

五个 code 为 `launchservices_consistent`、`launchservices_conflict`、
`launchservices_stale`、`launchservices_unknown` 和 `launchservices_not_applicable`。
conflict 与 stale 是 warning，其余是 ok；读不全或超时的 unknown 不算问题，unknown 优先于 stale、
consistent。某一 source 已完整读取并含有与其 canonical 不同的 build 时报 conflict，另一 source 读不全不会把它盖住。缺失或不完整的 source/control/metadata 不能报告一致。Quick/full 共享
总获取预算 500ms/1.5s；详细状态、limits 与 optional `registration_details` 见
[稳定契约](cli-design.md#launchservices-registration-diagnosis)。Desktop health 不传递
本地 paths/builds/raw details。建议是手工安全指导，没有自动 unregister、清理、
daemon 重启、真实数据库重建或可执行的 OS `recovery_command`。

这是主版本规则已批准的 v0.6.5 Doctor-output 例外，固定输出/count 的脚本需要适配。
它不扩展为其他 schema/数据格式变更豁免，也不代表安装、Widget timeline 或真实系统
恢复验收；性能失败与版本兼容性限制仍由对应契约记录承担。

2026-10-07 批准的另一项狭窄 v0.6.5 版本合同例外只覆盖 PR24 已交付的
`sessions.sqlite3` 中 `session_sources.parser_context TEXT NOT NULL DEFAULT ''`
列及其从 v0.6.0 的增量迁移。它是可重建 session 索引的 parser checkpoint，
不改变 core schema、账户/provider/credential 数据或外部客户端配置。
该决定不免除升级、v0.6.0 回读和往返兼容性验证；旧版本可忽略额外列并重解析索引。
其他 schema/持久化格式变化仍受一般版本规则约束。真实数据与安装升级、Widget 验收及
同 SHA 发布 preflight 仍是独立边界，详见[版本合同](cli-design.md#version-number-semantics)。

### Watch 扫描规则

- Usage、session、extension 使用独立 domain checkpoint；成功执行相应 standalone scan
  后，watch 启动不能再次扫描该 domain 的 unchanged backlog。
- 某个 domain 没有 checkpoint 时，watch 只对该 domain 执行首次 bootstrap；例如只运行
  过 `usage scan` 时，usage 不重复扫描，但尚未建立的 session index 仍可首次扫描。
- `watch` text 以本地时间和领域语义显示完成/跳过摘要；NDJSON 保持版本化、机器可读事件。各 domain 的 changes 都表示真实 added+updated+removed 逻辑变化，extension 不使用 found 总数。Usage 以逻辑 events/records、session 以当前可见 documents 为单位；删除重复 source 且仍有副本接管时为 0，删除最后来源时为实际消失的逻辑行数，而不是 source path 数。
- Session 的可见 document 序列按 kind/text 内容做确定性差分，不按数组位置或 source path 识别：开头、中间或末尾插入/删除一条只计一个逻辑变化，单条内容替换计一个 updated，重复文本仍保持确定对齐。
- `--domains` 允许只监控需要的 domain。`--domains usage` 不得隐式运行 session 或
  extension scanner，各轮扫描也不得创建或打开 `sessions.sqlite3`。
- 后续 poll 先比较廉价 inventory，仅把新增、append、mutated、removed paths 交给对应
  scanner；单个 changed path 不能触发全域内容读取。
- Standalone scan 与 watch 必须共用同一个 inventory、checkpoint 和 incremental scanner
  实现，不能维护两套变化判定逻辑。
- Watch 以与扫描相同的原生发现和准入覆盖全部已准入的 Antigravity 根（三个原生根与已枚举的 T3 ACP 实例根），从不启动额度命令，并对稳定的根级问题做有界重试（持续报告 `source_unreadable`，状况变化前不反复重扫）。

## 默认 Text 输出

- collections：统一的 `+`、`-`、`|` ASCII grid，单空格 padding、逐行 separator，并按终端显示宽度对齐。
- `provider status` collection：`CODEX ACTIVE` 与 `CLAUDE ACTIVE` 直接显示当前
  credential shorthand，未激活和内置 official credential 显示 `-`。
- detail：标签字段，不输出 Go DTO 或 JSON。
- empty：明确说明没有结果。
- mutation：说明完成的动作和资源名，不输出 credential value。
- doctor：显示 `healthy`、`degraded` 或 `unhealthy`，分别统计 warnings/errors。
- usage scan：解释 ignored、unsupported、malformed、imported、updated 和 source reset。
- `--quiet`：只抑制非必要 text 成功信息，不改变 JSON、错误或 exit code。

## JSON 与敏感信息

### 稳定错误码

JSON 失败 envelope 的 `error.code` 是机器契约；完整代码表和 exit 语义见
[`cli-design.md`](cli-design.md#output-and-errors)。本轮受影响的命令如下，均保持 exit
`1`，并只在 stderr 写入失败 envelope：

| 命令 | `error.code` | `error.message` 契约 |
| --- | --- | --- |
| `provider show <missing>` | `provider_not_found` | 命名调用者传入的 provider；不含 SQL 文本 |
| `provider use <missing> --client codex` | `provider_not_found` | 与 `provider show` 相同 |
| `credential show <provider> --credential <missing>` | `credential_not_found` | 命名调用者传入的 provider/credential reference；不含 SQL 文本 |
| `backup inspect <absent>` | `backup_not_found` | 只说明 backup archive 缺失，不回显 path 或 errno |
| `backup inspect <unreadable>` | `backup_unreadable` | 只说明 backup archive 不可读，不回显 path 或 errno |
| `session show <unknown>` | `session_not_found` | 保留 `no session "<id>" is known`；stale-index 提示也保持原文 |
| `extension show <missing>` | `extension_not_found` | 保留 `extension_not_found: <id>` |
| 普通命令被真实状态/客户端配置守卫拒绝 | `state_ownership_refused` | 不含路径；details 仅 resource（state_root 或 client_config）与 reason；reason 为 `ownership_busy` 时，message 说明另一个 AgentDeck 程序正在升级或使用数据；为 `ownership_lock_unavailable` 时，message 说明所有权锁文件打不开；其他 reason 说明本程序不是已安装的程序 |
| `install claim` 被拒绝 | `install_claim_refused` | 不显示其他拥有者路径；details 仅 reason（not_current_formula_keg、owned_by_other、owner_running） |

两个 `backup inspect` 分类都发生在 passphrase 已成功读入、命令开始打开 archive 之后。
passphrase 输入本身失败仍属于未分类 CLI 输入层故障，继续返回 `runtime_error`；它不是
`backup_not_found` 或 `backup_unreadable`。

- 保持版本化 envelope；本轮不因 official provider 提高 `schema_version`。
- CLI 参数重构不改变 credential value 从不进入 JSON/text/log 的安全契约。
- Provider definition JSON 只显示 aggregate `clients` 和 `credential_count`，不包含
  endpoint、multiplier、reference 或嵌套 credentials；readiness 和 credential metadata
  只由 `provider status` 的复数 `credentials`、`credential ...` 或 doctor 检查。
- Usage 新分类采用 additive JSON 字段；JSON 仍保留 `unsupported`，它不是各分类的总和，
  语义见 `usage scan` 目标计数表，text 输出不显示它。
- Work Signals 使用 additive `usage.signals` 与 `sessions.work_signals` 字段；输出只含
  category、aggregate、bounded base name 和 tool/MCP reductions，不含原始 message、
  argument、result、command、directory、完整目标 path 或 machine identity。
- Doctor 增加权威 `status` 和 warning/error counts；旧字段只作为 JSON 兼容字段，
  text 不再依赖单一 boolean。

## 实现与评审边界

- 直接删除旧的 `provider edit`、`provider credential ...`、`usage price ...` 和旧位置
  参数语法；不创建 aliases 或隐藏兼容命令。
- Multiple credentials 使用 provider/credential/client binding 数据模型和 active
  credential selection；在 AgentDeck state 内，credential value 持久化时只以 SQLite
  认证密文存在。
- Credential creation、reference generation、加密与 transaction 写入只有一个 service
  implementation；`provider add` 仅负责编排首次设置或已有 provider 的 credential 新增。
- Usage/watch 性能修复必须保留 source mutation 与 byte-range attribution 契约，并覆盖
  standalone scan 后启动 watch 不重复扫描的回归测试。
- `official` 同时内置于 Codex 与 Claude，不参与 credential 模型，不写 providers
  表或 credential references。
- 不读取、修改或测试真实 HOME、auth.json、credential key file 或 `.vscode/`。
- 实现后必须更新 CLI spec、Phase 9、README 双语、JSON/text golden，并运行 targeted
  tests、`git diff --check`、完整 `make release-verify`，最后清理生成产物。
