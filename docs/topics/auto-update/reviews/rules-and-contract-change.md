---
status: active
topic: auto-update
subject: rules-and-contract-change
---

# rules-and-contract-change 任务评审

## Round 1 — 2026-12-20

# 评审：auto-update / rules-and-contract-change（任务 1，第 1 轮）

## 评审方法

- 方式：独立冷上下文、只读的单人评审。逐条对照 C1–C6，用 rg 全文检索残留的旧说法，逐处判断字面范围之外的改动，并运行文档与契约检查。工作树内没有修改任何受跟踪文件。
- Harness／模型／档位：Claude Code（经 T3 Code 派发）／Claude Opus 5.5（`claude-opus-5-5`）／会话默认档位。与作者（Antigravity gemini-4-neon high）的 harness 和模型都不同。
- 被评审对象：分支 `t3/auto-update-design`，HEAD `b335d8a8`；未提交改动涉及 `.agent-instructions/project-rules.md`、`docs/specs/cli-design.md`、`docs/specs/cli-manual.md`。
- 指纹（`git diff HEAD | git hash-object --stdin`）：开始时 `19ba9e8f589514888b98d3d8f1505df705fbbe8b`，结束时 `19ba9e8f589514888b98d3d8f1505df705fbbe8b`，与要求一致，评审期间没有变化。
- 判据：`docs/topics/auto-update/tasks.md` 任务 1；`docs/topics/auto-update/requirements.md`「需要变更的现行规则与契约」中的 C1–C6；主控转述的产品负责人 2026-12-20 口径。另用 `architecture.md` 与 `ux/desktop-update.md` 核对事实，不重审设计本身。

## C1–C6 逐条结论

| # | 位置 | 结论 |
| --- | --- | --- |
| C1 | `project-rules.md` 第 269–289 行，Allowed connectivity | 符合。限定为官方发布构建，只含 Sparkle 2 的检查、下载与安装；三种同意来源及各自含义都在，包括手动检查只同意这一次、不改开关、不同意后续自动检查、未答复的首次询问照常出现。生产构建只请求 `appcast.xml` 与对应 ZIP，发布说明内嵌；关闭系统信息上报，不发 AgentDeck 状态，自动下载安装默认关闭。Debug、本地构建与普通测试没有更新器，隔离验收构建只能用回环 feed。没有扩大，也没有缩小 |
| C2 | `cli-design.md` 第 3240–3262 行，Desktop Snapshot Contract | 符合。「There is no update discovery」已替换为 Sparkle 段落：请求范围同 C1；写明替换 bundle、交互安装后重启、可经管理员授权替换当前用户不可写的安装；其余桌面数据路径仍只经内嵌 CLI 读取本地状态。另写入了已批准的口径：不提供 CLI `update`、跨 schema 升级不自动备份、替换成功不等于数据可降级 |
| C3 | `cli-design.md` 第 3289–3291 行，Boundary | 符合。改为「makes no network request outside the Sparkle update requests defined under Desktop Snapshot Contract」 |
| C4 | `cli-design.md` 第 140–152 行，Superseded；第 5024–5031 行，联网原则 | 符合。Superseded 补记了 2026-12-20 采用 Sparkle，并链接到两个小节（锚点已过 check-docs）。联网原则改为价格更新与 C1 所述的 Sparkle 更新，含隔离验收回环例外。C4 所说的「Standing principles 第 4974 行」实际位于 Security and Privacy，作者改的正是这一行 |
| C5 | `cli-design.md` 第 612–674 行，Desktop Channel | 内容符合：每个正式版生成自己的 `appcast.xml`；EdDSA 只签最终 ZIP，不签 XML；只有最高正式版是 latest；RC 不进 appcast；`CFBundleVersion` 由标签推导；Cask 声明 `auto_updates true`；Homebrew 与 Sparkle 两条路径分开写，Sparkle 路径不跑 `postflight`、保留回执、`brew info` 可能落后，`brew upgrade` 的行为由 Homebrew 负责。附带改写的签名顺序句有措辞错误，见 F1 |
| C6 | `cli-manual.md` 第 1513–1529 行 | 内容基本符合：菜单项及「有可用更新…」态、设置组、首次询问、自动下载安装开关、只有官方发布构建带更新器、Homebrew 两种升级方式都已写入；反向标题「没有更新检查」已移除。要求保留的「Swift 不直接读凭据、配额探测会启动第三方客户端联网（含 `agy`）」原文保留，只在 HTTP 一句前加了 Sparkle 例外。重启一句说得过宽，见 F2 |

## 残留旧说法检索

在三个文件中用 rg 检索了以下中英文词条：`no network`、`network request`、`no update`、`update discovery`、`update check`、`never (downloads|installs|replaces|relaunch|requests)`、`requests? privilege`、`release page`、`发布页`、`没有更新`、`不发起`、`从不下载`、`从不`、`提权`、`不联网`、`opens the release`、`latest stable`、`stable-release`、`outbound`、`联网`、`网络请求`、`HTTP`、`per-user`、`exactly four`、`run number`、`build_number`、`CFBundle`。

- 没有找到与新行为相反的现行条文。剩下的命中分三类：Superseded 中带日期的历史叙述（`cli-design.md` 第 140–143 行）；本来就成立的 CLI 侧说法，如归档打包不联网（第 552 行）、`desktop snapshot` 命令不联网（第 3204 行）、`price status` 不联网；已加上 Sparkle 例外的条文。
- 仓库外的引用：`cli-design.md` 之外的文件都不再出现「There is no update discovery」「exactly four preferences」「only opens the official release page」等原文。

## 字面位置之外的改动

| 位置 | 判断 |
| --- | --- |
| `cli-design.md` 第 89–96 行 Non-Goals | 必要。原文「never requests privilege」与 C2 的管理员授权相矛盾。改写后的事实准确。原来的「installed per-user」被删掉了，但同一条目已经声明不提供系统级特权安装器，没有丢失约束 |
| `cli-design.md` 第 3506–3516 行 Settings | 必要。原文「exactly four preferences」与新增的应用更新组相矛盾。改为四项核心偏好，另加仅官方发布构建出现的更新组。括号里只列了主要控件，完整内容以 UX 文档与手册为准，不构成矛盾 |
| `cli-design.md` 第 5024–5031 行 Security and Privacy | 这就是 C4 所指的那一行，属于范围内 |
| `cli-design.md` 删除「Compatibility messages can advise upgrading AgentDeck.」 | 可以接受。这句话原本用来区分升级建议与更新发现。桌面端的升级提示仍由 Schema-ahead presentation（第 3467 行起）和 `schema_ahead` 契约（第 4551 行）承担，没有丢失约束 |
| `cli-design.md` frontmatter 升到 54，Changelog 新增 54 行 | 必要，符合该文件 Changelog 的规定（契约行为变化时加行并升版本）。条目内容与正文一致 |
| `cli-manual.md` 第 1566–1568 行桌面边界 | 必要。原文「不直接发起 HTTP」与 Sparkle 相矛盾，现已加例外 |
| `cli-manual.md` 第 1626–1629 行设置 | 属于 C6 的「设置说明」。组的位置、两个开关、默认值、禁用态、版本行、上次检查时间与按钮都与 `ux/desktop-update.md` 一致 |
| `cli-manual.md` 第 1741–1745 行桌面安装 | 属于 C6 的「Homebrew 用户可同时使用两种升级方式」。与 C5 及 architecture「安装回执、所有权与 Homebrew」一致 |
| `cli-manual.md` frontmatter `updated` | 必要 |

没有发现无关的改写或重排；措辞语言与各文件一致。

## 发现

### AU-T1-R1-F1（P3）签名顺序句自相矛盾，且漏掉 helper

- 位置：`docs/specs/cli-design.md:620-622`
- 事实：现写为「signs the built bundle inside-out — nested code (including Sparkle framework components before `Sparkle.framework`, the Widget extension, and the enclosing App) sealed before the enclosing signature」。
- 问题：括号把「the enclosing App」列为 nested code，又说 nested code 要在 enclosing signature 之前签名。App 本身就是外层签名，这句话因此自相矛盾，读起来像 App 要在外层签名之前再签一次。列举里还漏掉了内嵌 helper；按 `tasks.md` 任务 5 与 architecture「打包与签名」，签名顺序是 helper → Sparkle 内部组件 → `Sparkle.framework` → Widget → App。基线原句「nested code sealed before the enclosing signature」是正确的，这次改写反而让契约表述变得含糊。
- 修法方向：把 App 移出括号，写作 nested code（embedded helper、Sparkle 内部组件先于 `Sparkle.framework`、Widget extension）在外层 App 签名之前签名；也可以直接保留基线原句，只补一句 Sparkle 组件由内而外逐个签名。

### AU-T1-R1-F2（P3）手册把「重启应用」写成无条件发生

- 位置：`docs/specs/cli-manual.md:1513-1514`
- 事实：现写为「使用 Sparkle 2 的标准行为检查、下载、校验、原位替换新的正式版并重启应用」，没有限定条件。
- 问题：requirements「业界做法」表的「重启」一行规定交互安装后重启新版，「退出时安装」不主动重启。cli-design 第 3257–3258 行据此写成「relaunches the app after an interactive install」。用户开启「自动下载并安装」后走的是退出时安装，不会重启，手册的写法多承诺了一项行为，与契约不一致。
- 修法方向：改为交互安装后重启应用；开启自动下载并安装时，在退出时安装、不主动重启。也可以与 cli-design 同样写成「交互安装后重启」。

## 所跑命令与结果

| 命令 | 结果 |
| --- | --- |
| `git diff HEAD \| git hash-object --stdin`（开始与结束各一次） | 两次都是 `19ba9e8f589514888b98d3d8f1505df705fbbe8b` |
| `/usr/local/bin/python3.14 scripts/check-docs.py` | exit 0：「Document structural checks passed」，没有 missing local link 或 anchor |
| `make check-whitespace` | exit 0 |
| `git diff --check` | exit 0 |
| `bash scripts/check-desktop-refresh-integration.sh` | exit 0：「desktop refresh integration contract: PASS」 |
| `scripts/run-go-test.sh ./internal/usage -run TestAntigravityRound10PricingDocsIncludeReasoningSuffix`（HOME、状态目录与日志目录都用临时目录） | PASS |

钉住文本的检查：rg 检索 Go、Python、Ruby、Shell、Swift 与 Makefile，找到两处字面断言。`scripts/check-desktop-refresh-integration.sh` 对 `cli-design.md` 与 `cli-manual.md` 有若干字面断言；`internal/usage/antigravity_pricing_test.go` 中的 `TestAntigravityRound10PricingDocsIncludeReasoningSuffix` 断言 `cli-design.md` 含有定价后缀列表。两者断言的都不是被改的段落，上面已确认通过。`internal/usage` 不是小包，所以只按测试名定向运行。`scripts/ci/docs_tools_test.py` 只用合成内容，不读这几段文字。没有发现对 Allowed connectivity、「没有更新检查」或「exactly four preferences」做字面断言的测试。

## 评分

8.5 / 10。C1–C6 的实质内容全部到位，范围控制得当，没有残留的反向条文，各项检查全部通过。剩下两处 P3 措辞问题：一处让签名顺序契约自相矛盾，一处在手册里多承诺了重启行为。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-20

### 复评：auto-update / rules-and-contract-change

#### 方法与被评审状态

- 独立冷上下文、单人只读确认复评。以 `docs/topics/auto-update/tasks.md` 任务 1、`requirements.md` 的 C1–C6 及第 1 轮两项发现为判据；通读三文件补丁，核对修订句与现有打包脚本、获批架构和重启契约，并抽查 C1–C6 的其余内容。
- Harness／模型／档位：OpenCode（经 T3 Code 派发）／`openai/gpt-6.2-sol`／`high`。
- 分支：`t3/auto-update-design`；HEAD：`b335d8a86cb909dab3b87d427a011fe10dd1c457`。候选仅涉及 `.agent-instructions/project-rules.md`、`docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 三个受跟踪文件。
- 范围指纹 `git diff HEAD -- .agent-instructions docs/specs | git hash-object --stdin` 在开始和结束均为 `b7298d65f9ec75c2a586e59e28c94f81802af394`。

#### 上轮发现处置

| 编号 | 处置 | 证据 |
| --- | --- | --- |
| `AU-T1-R1-F1`（P3） | CLOSED | `docs/specs/cli-design.md:620–623` 补回内嵌 helper，并把外层 App 明确放在嵌套代码签名之后。`scripts/package-macos-app.sh:169–176` 现有顺序为 helper → 框架 → Widget → 外层 App；`docs/topics/auto-update/architecture.md:47–54` 在框架步骤内要求先签 Sparkle 内部组件、再签 `Sparkle.framework`。候选列举与两者相符。Sparkle 内部逐个签名是任务 5 的目标行为，当前脚本尚未实现该步骤；这里按任务 1 的目标契约判读。 |
| `AU-T1-R1-F2`（P3） | CLOSED | `docs/specs/cli-manual.md:1513–1515` 将重启限定为交互安装后，并明确「退出时安装」不主动重启。与 `docs/specs/cli-design.md:3256–3258` 的交互重启条件及 `docs/topics/auto-update/requirements.md:39` 一致。 |

#### 变更范围与新发现

通读 `git diff HEAD -- .agent-instructions docs/specs` 并与第 1 轮记录的逐项覆盖、位置和摘录核对，未发现上述两处之外的实质变化。第 1 轮保存了 `git diff HEAD` 的指纹 `19ba9e8f589514888b98d3d8f1505df705fbbe8b` 和文字摘录；仅用摘录未能复原该指纹，因此未确认轮间逐字节等同。

抽查未见与批准口径明显相悖之处：未经同意零更新请求，主动检查只授权当次，系统信息上报与默认自动下载安装均关闭，开发／本地／普通测试无更新器，无 CLI `update`，Cask 声明 `auto_updates true`。两处修订未引入新的矛盾或残留。新发现：无。

#### 验证结果

| 命令 | 结果 |
| --- | --- |
| `/usr/local/bin/python3.14 scripts/check-docs.py`（禁用字节码写入） | 退出 0；文档结构检查通过，无 `missing local link` 或 `missing Markdown anchor`。 |
| `make check-whitespace` | 退出 0。 |
| `git diff --check` | 退出 0。 |
| `bash scripts/check-desktop-refresh-integration.sh` | 退出 0；`desktop refresh integration contract: PASS`。 |

上述检查覆盖文档和静态集成契约；实际更新、签名及安装行为不在本轮验证范围。

#### 评分

**10 / 10。** 两项 P3 均关闭，四项检查通过，无新增或仍开放的发现。

Verdict: PASS
Completion gate: VERIFIED
