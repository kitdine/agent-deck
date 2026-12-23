---
status: active
topic: versioned-client-adapters
subject: quota-descriptors
---

# quota-descriptors 任务评审

## Round 1 — 2026-12-20

### 📋 任务评审

📊 综合评分 8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 必须修复的问题

**VCA-T6-R1-F1 · P2 · 未关闭**　`internal/quota/descriptor_test.go:11–15,35–40` 的覆盖测试从固定输入取得客户端子集。

- `internal/quota/settings.go:241–260` 只返回传入且通过准入的客户端。测试传入 `codex,claude,antigravity`，循环自然不会覆盖准入清单中新出现的成员。当前三端都有正确描述，缺口在于测试无法持续验证清单完整性。
- M14 让设置解析器接受并返回合成客户端 `fixture-quota-client`，同时保留现有三端和产品描述。原描述测试退出 0。补充探针确认解析器真的返回了该客户端，然后查询到缺少描述，触发 `--- FAIL: TestReviewDescriptorProbeAuthority`。
- 💡 让契约测试从生产额度准入的可枚举来源取得完整列表，并对每个成员要求存在描述。若需要提取共享清单，由主控确认最小文件范围，保留既有准入行为。继续单独断言 OpenCode 缺席。

#### 🟡 测试改进

**VCA-T6-R1-F2 · P3 · 未关闭**　`internal/quota/descriptor_test.go:20–24` 重复写入缓存字段字面量，遗漏对真实解码器的绑定。

- `internal/quota/descriptor.go:20` 当前正确登记 `cachedUsageUtilization`，与 `internal/quota/claude_local_config.go:201–238` 一致。M15 只把解码器识别的字段改为合成值，描述及其测试都保持旧值，原描述测试退出 0。这里的逃逸统计针对描述测试。
- 💡 用描述中的字段名组装包含匹配账号和已知取样时间的合成配置，交给真实 `decodeClaudeLocalConfig`，断言读到缓存及取样时间。临时补充用例在原候选通过，在 M15 触发 `--- FAIL: TestReviewDescriptorClaudeCacheDecoder`。原测试已通过 M16 防止单方面改错描述值。

#### 🟢 符合设计的部分

设计依据为 `docs/topics/versioned-client-adapters/requirements.md:90`、`architecture.md:435–445` 及同目录 `tasks.md:152–164`。五个来源均引用 `internal/quota/model.go:25–32` 的现有常量。

| 客户端 | 探测来源与形态取值 | 分类的现有权威 |
| --- | --- | --- |
| Codex | `SourceCodex` → `codexRateLimitsResult`。实际 RPC 结果类型见 `internal/quota/codex.go:141–153,253` | `CodexFailureMalformed.String()` → `malformed`，见 `internal/quota/codex.go:41–79`，现有 RPC 错误分类见 `internal/quota/codex_identity.go:323` |
| Claude | `SourceClaudeLocalCache` → `cachedUsageUtilization`，见 `internal/quota/claude_local_config.go:201–238`。 `SourceClaudeProse` → 实际 `claudeProseLinePattern.String()`，见 `internal/quota/claude.go:139–153,235` | `DetailShapeInvalid`、`DetailMissingLine` → `shape_invalid`、`missing_line`，见 `internal/quota/identity_contract.go:115–121` 及 `internal/quota/claude.go:192,237` |
| Antigravity | `SourceAntigravityQuota` → 登记项 `registeredAntigravityProfiles.usage.id`，即 `usage-json/v1`，见 `internal/quota/antigravity_capability.go:52–55`。 `SourceAntigravityStatusLine` → `antigravityStatusLineV1`，见 `internal/quota/antigravity_statusline.go:16–30` | `antigravityUnsupported`、`antigravityUnknown` → `unsupported`、`unknown`，见 `internal/quota/antigravity_capability.go:22–29,117–152` |

- 架构表对 Codex 指定现行响应结构，对 Claude 指定现行行形态，并显式纳入本地缓存来源。采用现有类型名、字段名和正则符合这些要求。Antigravity 复用现有形态登记与 V1 类型。五个形态标识均可在现有实现定位。
- Antigravity 两个登记分类来自设计指定的能力词表。现有额度解码失败和 StatusLine 写入还各有运行时原因及明细，见 `internal/quota/antigravity_exec.go:166–183` 和 `internal/quota/antigravity_capture.go:331–372`。
- 额度范围内的补丁只有新增的 `descriptor.go` 和 `descriptor_test.go`。原有测试和探测、调度、身份、展示均未改动。查询每次新建 map 和 slice，修改结果后再次查询可得到完整描述。测试按客户端精确比较既有分类，并检查 OpenCode 和未知客户端返回空描述与 false。

#### 📝 总结

- 独立冷会话评审，Codex `gpt-6.2-sol`，档位 `high`。方法为契约逐项核对、定向源码追踪、整包测试和独立 overlay 变异。该工作树无本地 CodeGraph 索引。
- 分支 `t3/versioned-client-adapters`，HEAD `9d76b7129ab0aa77fd9d0ffbcc7f0e24ac8f4539`。起止 `git diff HEAD -- internal/quota | git hash-object --stdin` 均为 `d2f45e2c8470cb7487d097d98d295d47977d5477`。同工作树的任务 2 改动在评审范围之外。
- 实现的当前三端取值与只读行为成立。两项测试缺口待关闭。证据边界保留为 `NOT_VERIFIED`。

##### 变异清单与结果

每次 overlay 只改变一个行为，运行原 `TestQuotaDescriptor`。16 个中 14 个退出 1 且实见 `--- FAIL:`，2 个退出 0，0 个编译失败。补充结果独立记账。

| 编号 | 行为变化 | 原描述测试 |
| --- | --- | --- |
| M01 | 删除 Codex 描述 | 击杀 |
| M02 | 删除 Claude 描述 | 击杀 |
| M03 | 删除 Antigravity 描述 | 击杀 |
| M04 | Codex 分类改为现有的 `spawn` | 击杀 |
| M05 | Claude 分类改为词表外的 `shape_broken` | 击杀 |
| M06 | Claude 去掉 `missing_line` | 击杀 |
| M07 | Antigravity 分类改为现有能力值 `usage` | 击杀 |
| M08 | 给 OpenCode 返回一份描述 | 击杀 |
| M09 | Codex 返回共享的形态 map | 击杀 |
| M10 | Codex 返回共享的分类 slice | 击杀 |
| M11 | Claude 去掉文本探测来源 | 击杀 |
| M12 | Antigravity 主动来源改为 `usage-json/v0` | 击杀 |
| M13 | Antigravity StatusLine 类型名改为 V2 | 击杀 |
| M14 | 设置解析器接受额外客户端，描述缺席 | 逃逸，确认 VCA-T6-R1-F1 |
| M15 | Claude 缓存解码器改认另一个字段，描述仍报旧字段 | 逃逸，确认 VCA-T6-R1-F2 |
| M16 | 只改 Claude 描述中的缓存字段 | 击杀 |

补充断言对原候选均通过。M14 和 M15 分别触发对应补充测试的 `--- FAIL:`，均无编译失败。

##### 命令及结果

测试在临时 HOME、状态目录和客户端配置目录中运行。进程环境使用工具链与系统目录，测试依赖隔离夹具。测试日志和 overlay 已清理。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/quota/...` | 退出 0，349.295 秒。415 个顶层通过，含子测试共 1,229 项通过，0 项失败，3 项跳过。跳过项为 `TestClaudeIdentityKeyProcessHelper`、`TestQuotaDeliverySwiftPeer`、`TestQuotaDeliveryFixture` |
| `go vet ./internal/quota/...` | 退出 0 |
| `gofmt -l internal/quota` | 退出 0，无输出 |
| `git diff --check` | 退出 0，无输出 |
| `scripts/run-go-test.sh -overlay="$R/overlay.json" ./internal/quota/... -run '^TestQuotaDescriptor$'` | 16 次，14 次断言失败，2 次退出 0 |
| `scripts/run-go-test.sh -overlay="$R/overlay.json" ./internal/quota/... -run '^TestReviewDescriptor(ProbeAuthority\|ClaudeCacheDecoder)$'` | 无变异的对照退出 0，两个逃逸变异分别退出 1，实见对应断言失败 |

## Round 2 — 2026-12-20

### 📋 任务复评

📊 综合评分 10/10

Verdict: PASS
Completion gate: VERIFIED

#### 🔁 上轮发现处置

- **VCA-T6-R1-F1 · P2 · CLOSED**　在 `internal/quota/settings.go:80-81` 提取包内共享切片 `var probeClients = []Client{ClientCodex, ClientClaude, ClientAntigravity}`，供 `Settings.Validate`（`settings.go:101`）、`ParseProbeClients` 准入校验（`settings.go:248`）与规范排序循环（`settings.go:257`）共同引用。对照 `HEAD`（`9d76b712`）逐项核对确认属于纯重构，行为完全等价：
  - **客户端顺序**：`probeClients` 保持 `codex, claude, antigravity`，`ParseProbeClients` 按同一顺序输出，不返回与 `probeClients` 共享底层数组的切片。
  - **错误文本**：`Settings.Validate` 仍返回 `unsupported quota client %q` 与 `duplicate quota client %q`；`ParseProbeClients` 仍返回 `%q is not a quota client selection (codex, claude, antigravity)` 与 `%q repeats quota client %q`，逐字未变。
  - **去重规则**：`Settings.Validate` 的 `seenClients` 映射与 `ParseProbeClients` 的 `seen` 映射逻辑未变。
  - **默认值与公开接口**：`DefaultSettings()` 仍默认 `[]Client{ClientCodex, ClientClaude}`；未改变导出符号或签名。
  - **测试覆盖与变异验证**：`TestQuotaDescriptor`（`internal/quota/descriptor_test.go:34-55`）双向校验 `want` 与 `probeClients`，对每个 `probeClients` 成员要求存在描述且返回独立副本，并继续单独断言 `opencode` 与 `unknown` 无描述；`TestQuotaDescriptorProbeAuthority`（`descriptor_test.go:66-87`）用合成客户端临时替换 `probeClients`（通过 `defer` 恢复；包内无 `t.Parallel` 调用，无并发竞争），证明 `ParseProbeClients` 准入/规范排序与 `Settings.Validate` 均以 `probeClients` 为唯一来源。变异抽查 M1–M4（向 `probeClients` 追加无描述客户端，以及让 `ParseProbeClients` 准入、`ParseProbeClients` 排序或 `Settings.Validate` 绕过 `probeClients`）均稳定击杀并实见 `--- FAIL:`。
- **VCA-T6-R1-F2 · P3 · CLOSED**　`internal/quota/descriptor_test.go:12,20` 移除对 `"cachedUsageUtilization"` 字面量的重复书写，改由 `TestQuotaDescriptorClaudeCacheDecoder`（`descriptor_test.go:89-100`）从 `descriptorFor(ClientClaude)` 读出 `SourceClaudeLocalCache` 字段名，构造带匹配 `accountUuid` 与已知 `fetchedAtMs`（`1735689600000`）的合成配置交给真实 `decodeClaudeLocalConfig` 解析并断言 `config.usage != nil && config.usage.FetchedAtMS == 1735689600000`。变异抽查 M5（仅改解码器字段名）、M6（仅改描述字段名）与 M7（删除描述中的 `SourceClaudeLocalCache` 键）均稳定触发 `--- FAIL:`，同时 M8 确认 `TestQuotaDescriptor` 仍捕获 Claude `shapes` 共享 map 退化。

#### 🆕 新发现清单

无（0 项）。

#### 🟢 复核与范围核对

- 对照 `docs/topics/versioned-client-adapters/requirements.md`（G7、D4、AC8）、`architecture.md`（额度登记表）与 `tasks.md`（任务 6 `quota-descriptors`，L1），Codex、Claude、Antigravity 三端只读描述的探测来源、形态标识与形态不符失败分类均直接取自现有实现与词表，无新造词；`opencode` 无描述且未被额度准入清单接受。
- 候选改动严格限定在 `internal/quota/` 下的 3 个文件：`descriptor.go`（+36）、`descriptor_test.go`（+100）与经主控批准最小提取重构的 `settings.go`（+6/−3），未触及探测、调度、身份、展示或已有测试文件。同工作树 `internal/` 其他目录的未提交改动属并行任务，已按范围隔离未纳入评审。

#### 📝 评审元数据与验证

- **评审者与模型**：独立冷上下文只读复评；Antigravity harness，Gemini Neon 模型，档位 `high`。
- **评审方法**：对照 `HEAD` 逐行核对 `settings.go` 纯重构等价性、设计权威与契约逐项核对、定向源码交叉校验、`internal/quota` 整包与 `cmd/agentdeck` 额度回归测试，以及基于 `go test -overlay` 的 10 项单点变异抽查（不改动工作树）。
- **候选指纹**：分支 `t3/versioned-client-adapters`，`HEAD` `9d76b7129ab0aa77fd9d0ffbcc7f0e24ac8f4539`；评审起止两次运行 `git diff HEAD -- internal/quota | git hash-object --stdin` 均为 `5581120e03e9b1f9b15410e7422f49791a2b654f`，与预期一致。

##### 变异抽查结果

每次使用独立 `go test -overlay` 仅注入一处行为变异，执行 `scripts/run-go-test.sh -overlay=<tmp> ./internal/quota/... -run '^TestQuotaDescriptor'`。10 项变异全部击杀（10/10 退出 1，均实见 `--- FAIL:`，0 项编译失败）。

| 编号 | 注入变异 | 结果 | 击杀用例 |
| --- | --- | --- | --- |
| M1 | 向 `settings.go` 的 `probeClients` 追加无描述客户端 `fixture-quota-client` | 击杀 | `TestQuotaDescriptor/fixture-quota-client` |
| M2 | `ParseProbeClients` 准入判断回退为硬编码三端，绕过 `probeClients` | 击杀 | `TestQuotaDescriptorProbeAuthority` |
| M3 | `ParseProbeClients` 规范排序循环回退为硬编码三端切片 | 击杀 | `TestQuotaDescriptorProbeAuthority` |
| M4 | `Settings.Validate` 准入判断回退为硬编码三端，绕过 `probeClients` | 击杀 | `TestQuotaDescriptorProbeAuthority` |
| M5 | 仅将 `claude_local_config.go` 解码字段改为 `fixtureUsageCache` | 击杀 | `TestQuotaDescriptorClaudeCacheDecoder` |
| M6 | 仅将 `descriptor.go` 中 Claude 缓存字段改为 `wrongCacheField` | 击杀 | `TestQuotaDescriptorClaudeCacheDecoder` |
| M7 | 从 `descriptor.go` 移除 Claude 的 `SourceClaudeLocalCache` 条目 | 击杀 | `TestQuotaDescriptor/claude`、`TestQuotaDescriptorClaudeCacheDecoder` |
| M8 | 让 `descriptorFor(ClientClaude)` 返回共享 `shapes` map | 击杀 | `TestQuotaDescriptor/claude`、`TestQuotaDescriptorClaudeCacheDecoder` |
| M9 | 为 `opencode` 返回一份描述 | 击杀 | `TestQuotaDescriptor` |
| M10 | 将 Antigravity 失败分类中的 `unsupported` 替换为 `usage` | 击杀 | `TestQuotaDescriptor/antigravity` |

##### 所跑命令与结果

所有测试均在隔离的临时 `HOME`、临时状态目录、`XDG_*`、`CLAUDE_CONFIG_DIR` 与 `CODEX_HOME` 下执行，未接触真实状态目录、真实 App Group 或运行中安装，未运行 `agentdeck quota` 或 `agy usage`。临时目录、overlay 与测试日志均已在命令结束时自动清理。

| 命令 | 结果 |
| --- | --- |
| `go vet -mod=vendor ./internal/quota/...` | 退出 0 |
| `gofmt -l internal/quota` | 退出 0，无输出 |
| `git diff --check -- internal/quota` | 退出 0，无输出 |
| `scripts/run-go-test.sh ./cmd/agentdeck -run Quota` | 退出 0，177.269 秒；83 项顶层通过，含子测试 178 项通过，0 失败，1 跳过（`TestDesktopQuotaMixedEnvelopePeer`） |
| `scripts/run-go-test.sh ./internal/quota/...`（无并发负载单独运行） | 退出 0，341.070 秒；417 项顶层通过（含 `TestQuotaDescriptor`、`TestQuotaDescriptorProbeAuthority`、`TestQuotaDescriptorClaudeCacheDecoder`），含子测试 1,231 项通过，0 失败，3 跳过（`TestClaudeIdentityKeyProcessHelper`、`TestQuotaDeliverySwiftPeer`、`TestQuotaDeliveryFixture`）。注：此前与 `cmd/agentdeck` 及 10 轮 overlay 编译并行运行时，3 项无关子进程超时测试触发 4s/5s deadline 失败；移除并发竞争后单独运行全包一次性通过 |
| `scripts/run-go-test.sh -overlay=<tmp> ./internal/quota/... -run '^TestQuotaDescriptor'`（M1–M10） | 10/10 退出 1，均实见 `--- FAIL:` 且无编译失败 |
