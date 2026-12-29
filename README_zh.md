# AgentDeck

[English](README.md) | [简体中文](README_zh.md)

> 一个以 macOS 为首要平台的本地 CLI，用一套命令管理 Codex 和 Claude 的
> provider、用量、会话、扩展、诊断与加密备份。

AgentDeck 面向需要使用多个 Codex 或 Claude provider 的开发者。它提供统一的本地
控制入口，不需要把凭证或会话数据上传到托管服务。自定义 Provider 定义与认证密文
保存在 SQLite 中，并由机器绑定的私有 key file 保护；客户端会话日志始终作为只读
数据源。内置 Codex
`official` provider 复用 Codex 已有的 OpenAI 或 ChatGPT 登录状态。

> **稳定版本：** [`v0.6.5`](https://github.com/kitdine/agent-deck/releases/tag/v0.6.5)
> 从已验收的 RC2 提升，对应 commit
> `819bd4365aef59242a6a38034c379931548d4671`。包含会话、额度、扫描与 Widget 修复、
> 正常 Cask 安装后的 Widget 注册，以及只读 LaunchServices 诊断。Core schema 保持 30；
> 会话索引增加已批准的 `parser_context` 检查点列。兼容性与备份说明见
> [发布说明](https://github.com/kitdine/agent-deck/releases/tag/v0.6.5)，分发验证与已知限制见
> [项目状态](docs/status.md#release)。

```bash
make build
./dist/agentdeck --help
```

## 为什么使用 AgentDeck

- **统一 CLI：** 通过同一套命令树管理 provider 切换、用量、会话、扩展、诊断与备份。
- **本地优先：** 常规命令不依赖托管的 AgentDeck 服务，也不会暴露网络端口。
- **凭证隔离：** AgentDeck 只以 AES-256-GCM 认证密文把自定义 Provider 密钥保存在
  SQLite；本机私有随机 seed 与稳定机器身份共同派生加密 key。
- **可恢复变更：** Provider 配置写入使用操作日志和脱敏备份，中断后可以诊断和恢复。
- **适合自动化：** 命令支持 text 和 JSON 输出，`watch` 还支持带版本的 NDJSON 事件。

## 当前能力

| 命令 | 功能 |
| --- | --- |
| `agentdeck provider` | 管理 provider、completed-operation selection snapshot、状态与恢复。 |
| `agentdeck credential` | 管理多个命名加密 credential 及 provider/client binding，不暴露 value。 |
| `agentdeck usage` | 增量扫描本地用量记录，汇总费用和 token，并诊断归因。 |
| `agentdeck price` | 查看、更新和覆盖本地价格目录。 |
| `agentdeck session` | 扫描和搜索允许索引的可见会话文本，管理排除规则、重建或独立清除索引。 |
| `agentdeck extension` | 发现 plugin、MCP server 和 skill，检查健康状态，显式接管或释放管理状态。 |
| `agentdeck watch` | 在前台增量扫描用量、会话和扩展，并输出带版本的 NDJSON 事件。 |
| `agentdeck backup` | 创建、列出、认证、检查和恢复使用 age 加密的可移植备份。 |
| `agentdeck doctor` | 执行快速或完整的只读诊断，并给出可操作的恢复建议。 |
| `agentdeck run` | 将一次明确的 Codex 或 Claude 子进程执行与对应的用量记录关联。 |
| `agentdeck version` | 输出版本、commit、构建时间和 Go runtime identity，便于问题诊断。 |

只有当 adapter 提供明确的原生开关时，扩展的 enable/disable 才会执行写操作；否则保持
只读。可移植备份只能恢复到不存在或为空的 AgentDeck 状态目录。

## 环境要求

- macOS，当前稳定机器身份 adapter 以 macOS 为首要实现
- Go `1.26.0`
- GNU Make

依赖已提交到 `vendor/`，常规构建和测试不会下载 Go module。

## 从源码构建

构建本地开发二进制文件：

```bash
make build
./dist/agentdeck --help
```

构建支持的两种 macOS 架构：

```bash
make build-all
```

生成文件位于：

```text
dist/agentdeck_darwin_arm64
dist/agentdeck_darwin_amd64
```

## 使用 Homebrew 安装

从 AgentDeck tap 安装最新的 macOS 版本化 release：

```bash
brew install kitdine/tap/agentdeck
agentdeck version
```

稳定 formula 安装 release binary，并在 Homebrew 标准目录下安装
bash、zsh、fish completion 脚本，但不会修改 shell rc 文件。下方源码安装流程还支持
由 AgentDeck 管理 rc 文件中的启用配置。

需要原生菜单栏应用与 Widget 时，改为安装桌面 Cask：

```bash
brew install --cask kitdine/tap/agentdeck-app
```

Cask 已包含 CLI 与 completion，同一时间只安装一个 AgentDeck 渠道。从 RC 桌面渠道
切换时，先卸载 `agentdeck-app-rc`（不要使用 `--zap`），再安装 `agentdeck-app`；
升级前保留私有恢复备份。Homebrew 不会删除 `~/.agentdeck/` 下的用户状态。

## 从源码安装

为当前用户安装源码构建版本：

```bash
make install
export PATH="$HOME/.local/bin:$PATH"
agentdeck version
```

安装过程会识别实际调用 Make 的 fish、zsh 或 bash，生成对应 completion，并在该
shell 的用户 rc 文件中加入唯一的 AgentDeck 标记 source block。需要时可以覆盖检测
结果或 rc 路径：

```bash
make install COMPLETION_SHELL=fish
make install COMPLETION_SHELL=zsh COMPLETION_RC="$HOME/.config/zsh/.zshrc"
make install COMPLETION_SHELL=none
```

`COMPLETION_SHELL=none` 明确表示只安装 binary。无法识别 shell、rc 路径不安全或
managed block 冲突时，安装会停止且不会留下部分 binary 或 rc 修改。

默认安装路径与 AgentDeck 用户状态相互独立：

```text
~/.local/bin/agentdeck                  # 可执行文件
~/.local/share/agentdeck/               # 安装归属 manifest
~/.agentdeck/                           # 数据库、索引和备份
```

需要其他用户级目录时，可以指定 `PREFIX`：

```bash
make install PREFIX="$HOME/tools/agentdeck"
```

后续升级和卸载该安装时，必须继续传入相同的 `PREFIX`：

```bash
make install PREFIX="$HOME/tools/agentdeck" FORCE=1
make uninstall PREFIX="$HOME/tools/agentdeck"
```

安装默认拒绝覆盖已有二进制文件或 manifest。确认当前 binary identity 后，显式执行升级：

```bash
make install FORCE=1
agentdeck version
```

强制升级时，installer 先用 manifest hash 证明已安装文件未被修改，再验证新旧两个
可执行文件都实现了 AgentDeck version 契约，并在替换前输出双方的 build identity 和
SHA-256。manifest 只提供安装归属与篡改检查，不代表 release 真实性；源码安装不是
签名 release。

安全删除未被修改的安装：

```bash
make uninstall
```

卸载前会核对 binary、生成的 completion 和完整 managed rc block。block 外的用户
修改会被保留；任一受管 artifact 或 block 被修改后都会 fail closed。卸载始终保留
rc 文件、`~/.agentdeck/`、加密凭证、客户端配置和备份。
空的安装目录可能继续保留，因为它们不是 manifest 所有的 artifact，卸载不会声明对
这些目录的所有权。

## 快速开始

先执行只读诊断并查看命令帮助：

```bash
./dist/agentdeck doctor
./dist/agentdeck provider --help
./dist/agentdeck usage --help
```

扫描并查看本地用量和会话：

```bash
./dist/agentdeck usage scan
./dist/agentdeck usage summary
./dist/agentdeck session scan
./dist/agentdeck session search "project name"
```

发现本地扩展：

```bash
./dist/agentdeck extension scan
./dist/agentdeck extension list
```

自动化场景可以使用 JSON，前台 watcher 可以使用 NDJSON：

```bash
./dist/agentdeck --format json provider list
./dist/agentdeck --format ndjson watch
```

执行会修改状态的操作前，先运行 `agentdeck <command> --help` 查看准确参数和安全约束。

## 构建身份

报告问题时应附上 binary identity：

```bash
agentdeck version
agentdeck --version
agentdeck --format json version
```

text 输出按便于诊断的固定标签分行展示：

```text
Release Version: v0.0.0-dev
Git Commit Hash: <完整 commit SHA>
Git Branch: main
Go Version: go1.26.5
UTC Build Time: 2026-07-15 08:33:55
```

Make 从 Git 派生构建身份：版本取最近 tag（没有 tag 时为 `v0.0.0`），仅当 HEAD
正好位于干净 tag 时不加后缀，否则加 `-dev`；同时注入完整 commit SHA、当前 branch
和实际 UTC 构建时间。仍可显式覆盖 `VERSION`、`COMMIT`、`BRANCH` 和
`BUILD_TIME`。绕过 Make 直接执行 `go build` 时保留安全的 `dev`/`unknown`
默认值。

## Shell completion

completion 命令只负责把脚本输出到 stdout。`make install` 负责持久启用；临时启用或
交给自定义 completion manager 时可以直接使用 generator：

```bash
agentdeck completion fish | source
agentdeck completion zsh > /tmp/_agentdeck
agentdeck completion bash > /tmp/agentdeck.bash
```

如果持久 completion 未生效，应检查所选 rc 文件中
`# >>> agentdeck completion >>>` 到 `# <<< agentdeck completion <<<` 之间的
managed block。不要手工修改该 block；内容与 ownership manifest 不一致时，安装和
卸载会按设计 fail closed。

## Provider 配置示例

Codex `official` 是默认可见的内置 provider；它没有数据库记录，也不需要 AgentDeck
credential，并复用 Codex 已有的 OpenAI 或 ChatGPT 登录状态：

```bash
./dist/agentdeck provider show official
./dist/agentdeck provider use official
```

AgentDeck 会在 `~/.codex/config.toml` 中设置
`[model_providers.custom].name = "official"`，并移除 custom base URL 与 bearer token；
永不读取、修改或删除 `~/.codex/auth.json`。Claude 不提供 `official` provider。

下面使用虚构的 endpoint。`provider add` 会无回显提示一次 credential，自动生成完整
reference `work-default-ref`，并在创建 provider 的同时把同一个凭证绑定给 Codex 和
Claude。

```bash
./dist/agentdeck provider add work --endpoint https://api.example.com --clients codex,claude
./dist/agentdeck provider show work
```

`--credential` 是唯一的 credential shorthand flag，并不是 reference。AgentDeck 始终
生成 `<provider>-<credential>-ref`，包括 `default` 部分，且不会拼接 client。对已有
provider 再次执行 `provider add` 会新增缺失的命名 credential：

```bash
./dist/agentdeck provider add work --credential codex --endpoint https://api.example.com/v1 --clients codex --multiplier 0.4
```

Endpoint、multiplier 和 client bindings 均归每个 credential 所有。Codex-bound
credential 可以传入末尾带 `/v1` 的地址，存储时会自动去除，写入 Codex config 时再
精确追加一次；Claude-only endpoint 的末尾 `/v1` 保留。带 userinfo、query string 或
fragment 的 endpoint 会被拒绝。相同 metadata 和 secret 已存在时不会再次提示并直接
成功；metadata 不同则必须使用 `credential update`。

顶层 `credential add` 是面向已有 provider 的显式入口，`credential update --rotate`
用于轮换；两者与 `provider add` 共用同一个 credential service。校验与加密发生在单个
SQLite transaction 提交前；credential metadata 与认证密文一起成功或一起回滚。
自动化可以通过 stdin 提供一行 credential；credential 不接受 CLI 参数或环境变量。

选择 provider 时只需提供名称和 client。AgentDeck 会自动识别
`~/.codex/config.toml` 或 `~/.claude/settings.json`，并在当前 AgentDeck 状态目录下
创建唯一的脱敏备份：

```bash
./dist/agentdeck provider use work --client codex
./dist/agentdeck credential add work --credential personal --endpoint https://api.example.com --clients codex
./dist/agentdeck provider use work --client codex --credential personal
```

只有 completed provider-use operation 才会成为 active attribution。删除已经使用过的
custom provider 会移除 live definition、credential metadata 与 ciphertext，但保留不可变
历史 usage snapshot。

非标准客户端安装只需覆盖配置路径：

```bash
./dist/agentdeck provider use work --client codex --config-path /custom/codex/config.toml
```

受管备份位于
`<state-dir>/client-backups/<client>/<operation-id>.redacted.toml|json`，权限为
`0600`，并记录在 operation journal 中。用户不需要选择或复用备份路径。

AgentDeck 只修改约定的 provider 字段，并保留其他客户端配置。

## 本地数据与隐私

AgentDeck 默认使用 `~/.agentdeck/` 作为持久化状态目录：

```text
~/.agentdeck/
├── agentdeck.sqlite3   # provider、用量、扩展和备份元数据
├── credential.key      # 机器绑定的私有 credential seed，权限 0600
├── sessions.sqlite3    # 可独立清除的可见会话索引
└── client-backups/     # provider 切换产生的受管脱敏备份
```

可以用 `--state-dir <path>` 创建隔离状态。请选择支持在同一目录内创建硬链接的文件系统。
如果文件系统不支持硬链接，需要获取状态锁或扫描锁的命令会报 `publish lock`。

AgentDeck 会保留调用时的当前目录作为
project-scope extension 发现上下文；运行时不会使用安装目录，也不会切换到
`~/.agentdeck/`。

- 在 AgentDeck state 内，自定义 Provider 凭证值持久化时只以 SQLite 认证密文存在；
  `credential.key` 永不进入 portable backup。Codex `official` 不需要 AgentDeck credential。
- AgentDeck 永不管理 Codex `auth.json`。
- Codex 和 Claude 会话日志是只读输入。
- 会话索引只保存允许收录的可见对话字段。
- 清除会话索引不会删除客户端源日志；它只清除 session watch checkpoint，下次 session
  watch 会 bootstrap 重建索引。
- Usage/watch inventory 只处理 added、appended、mutated 或 removed source；
  `watch --domains usage` 的各轮扫描不打开或创建 session store。遇到旧版状态时，它会在
  首轮之前先升级，只有这时才可能触及 session store。
- 默认 text 使用显式人类可读 renderer；`--quiet` 只抑制成功的非必要 text 输出，
  不抑制 JSON 或错误。
- 常规命令不会探测 provider host，也不会访问网络。
- 只有显式执行 `agentdeck price update` 时才允许访问网络。
- 自动化测试使用临时 home、合成机器身份、合成日志和隔离的加密 credential store。

## 开发与验证

开发时执行有针对性的检查，交付前执行完整 release gate：

```bash
make test
make test-race
make vet
make release-verify
```

`make release-verify` 会运行 Go 测试、race detector、`go vet`、两种 macOS 架构构建、
arm64 stripped 二进制体积门禁以及仓库隐私扫描。

清理生成的二进制文件：

```bash
make clean
```

## 项目结构

```text
cmd/agentdeck/   Cobra CLI 入口与端到端契约测试
internal/        Provider、用量、会话、扩展、备份和平台实现
scripts/         发布隐私检查
.agent-instructions/  按需项目、证据、评审、Beads 与分支规则
docs/specs/      已批准的行为和架构契约
docs/topics/     按主题组织的需求、设计、任务与评审
docs/status.md   当前发布与跨 topic 执行状态
vendor/          已提交的 Go 依赖
```

## 文档与状态

- [文档索引](docs/README.md)
- [执行状态](docs/status.md)
- [文档工作流](docs/documentation-workflow.md)
- [CLI 设计与契约](docs/specs/cli-design.md)
- [CLI 命令手册](docs/specs/cli-manual.md)
- [Agent 规则与路由](AGENTS.md)

仓库代码、测试、配置、Git 历史和以上 active 文档共同构成项目事实来源。

## Release 分发

版本化 GitHub Release 为 arm64 和 amd64 提供带 checksum 的 macOS 归档。
稳定版 `kitdine/tap/agentdeck` 与可选的 `kitdine/tap/agentdeck-rc` formula 安装这些
不可变 artifact，而不是从持续变化的 Git 分支构建。每个支持的稳定版或严格
`vX.Y.Z-rc.N` release 都会验证渲染后的对应 formula、安装、formula test 以及
bash、zsh、fish completion，并在 tap 仓库创建仅更新相应渠道 formula 的 PR。

## 参与贡献

改动应遵循 active 设计和计划的范围，保持隐私边界，并在交付前运行
`make release-verify`。仓库特有的开发和授权规则见 [AGENTS.md](AGENTS.md)。

## License

本项目采用 [MIT License](LICENSE) 许可。
