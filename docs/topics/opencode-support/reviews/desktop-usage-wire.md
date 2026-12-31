---
status: active
topic: opencode-support
subject: desktop-usage-wire
---

# 任务 7 桌面用量 v1 编码评审

对象均为 `t3/opencode-usage-design` 的 HEAD `1fc0eb26d5fac57077d460cab37370955138ba01` 加未提交候选：已跟踪的 `internal/desktop/{desktop,serving_cache}.go`、`internal/desktop/session_scope_test.go`，自第 3 轮起另含 `internal/desktop/antigravity_proof_serving_test.go`；未跟踪的 `internal/desktop/opencode_usage_test.go` 与 `desktop/fixtures/v1/snapshot-opencode-{zero,missing,reconciliation-mixed}.json`。各轮的范围指纹为已跟踪差异的 `git diff HEAD | git hash-object --stdin`，起止一致。

评审者五轮均为 Codex 主账号的 Sol（high 档）同一评审线程，首轮为独立冷会话，只读。首版与前两轮修复的作者为 Codex Plus 账号的 Sol（high 档）；该账号额度用尽后，第 3、4 轮修复由 Claude Opus 5.6（high 档）冷会话接手。两个 Codex 账号按用户 2026-12-29 的决定算作不同 harness。方法是逐条对照任务节与需求、架构条款，在临时目录的合成标准槽数据库上经扫描与三条发布入口（直接 v1、Today、完整 serving）复现，运行 `./internal/desktop` 整包，并用 overlay 做变异。

## Round 1 — 2026-12-30

### 📋 任务评审

📊 综合评分 81/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

范围指纹 `c92ee38b06e890d1726034b314402570aba56951`。

#### 🔴 必须修复的问题

- `OCS-T7-R1-F1`（P1）带冒号的模型名（如 `qwen3:8b`）使整个桌面 v1 快照编码失败，三条发布入口均复现，健康端数据也随之不可用。

#### 🟡 建议改进

- `OCS-T7-R1-F2` 至 `OCS-T7-R1-F4`（P3）测试缺口，2 个变异存活。

#### 未验证

原生 App、Widget、App Group 写入与 Swift 解码归任务 9；全仓、race 与真实数据不在本轮范围。

## Round 2 — 2026-12-31

### 🔄 修复复评

📊 综合评分 80/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

范围指纹 `067e95625c1bb295da17d781347798e9a37c140b`。首轮 `OCS-T7-R1-F1` 至 `OCS-T7-R1-F4` 关闭：普通 ASCII 冒号按既有 OpenCode 限定名规则放行，补齐的断言击杀了此前存活的变异。

#### 🔴 必须修复的问题

- `OCS-T7-R2-F1`（P1）vLLM 以绝对路径作模型 ID 时三条入口发布失败。
- `OCS-T7-R2-F2`（P2）含父目录的相对路径进入公开字段。
- `OCS-T7-R2-F3`（P2）Bedrock ARN 把云账号带入公开字段。

三项的输入来自 vLLM 与 OpenCode 自动发现的公开行为，属真实可达。根因相同：按字符黑名单判定，且一处不合格即整快照失败。处置为改用正向形态规则，不可公开时只让该模型组按既有不可用路径降级。

## Round 3 — 2026-12-31

### 🔄 修复复评

📊 综合评分 79/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

范围指纹 `cb15913db55283ca9e94bb1eeb955d3c6c5b41a9`。`OCS-T7-R2-F1` 至 `OCS-T7-R2-F3` 关闭：不可公开时该期间的 OpenCode 模型明细缺席，总量、计价、小计与覆盖不变。私有 serving 内容版本升为 4，公开 wire 仍为 v1。

#### 🔴 必须修复的问题

- `OCS-T7-R3-F1`（P2）provider 名与名称形态不能证明一个模型名可以公开。
- `OCS-T7-R3-F2`（P2）先截取前若干行再隐藏，使 All 的基础模型行丢掉健康端条目。
- `OCS-T7-R3-F3`（P2）约 1000 个不同模型时负载超出 8 MiB 上限。

#### 处置

- `OCS-T7-R3-F1` 不修。用户 2026-12-31 决定：OpenCode 模型名中的普通名字与 `namespace/model` 形式同 Codex、Claude 一样照原样显示，只有带目录的路径、URL 与云账号资源标识不显示。此前实现中按 provider 名要求别名证据的更严限制一并取消。
- `OCS-T7-R3-F3` 不处理并关闭。用户 2026-12-31 决定：该上限是 `main` 上既有的限制，不在本任务修复，也不延后记账。
- `OCS-T7-R3-F2` 修复。

## Round 4 — 2026-12-31

### 🔄 修复复评

📊 综合评分 88/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

范围指纹 `f8d1452f48a13d0eed211022a3caf2ce238454e9`，`opencode_usage_test.go` 的 blob 为 `48aa3a13b9349a77560caf62107b27a27a278a6f`。`OCS-T7-R3-F2` 关闭：隐藏时 All 的基础模型行从各健康端的前若干条重新合并、排序、截取。`OCS-T7-R3-F1`、`OCS-T7-R3-F3` 按用户决定关闭。按 provider 名的三条限制已删除，只看形态。作者交接来的一处用例时区依赖已修。

#### 🔴 必须修复的问题

- `OCS-T7-R4-F1`（P2）Windows 盘符相对路径（如 `D:models/x`）进入公开负载。它属于用户决定里的路径类别。

#### 🟡 建议改进

- `OCS-T7-R4-F2`（P3）OpenCode 与 Codex 共用同一缺价标签时，隐藏 OpenCode 组会把 All 里 Codex 自己的缺价提示一并移除。

## Round 5 — 2026-12-31

### 🔄 修复复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

范围指纹 `58bce6cc5ab89c815dc0d7106c7b4fa97e4a358e`，`opencode_usage_test.go` 的 blob 为 `8580bd6c684c9a14419dc671d869848ff1315cc3`，三份新增夹具的 blob 依次为 `c7c5f32c89630f702d5fc3612e5f3ed6d5f9979e`、`44e7ef9e1074e8b89273793d03cc77040809c488`、`cbad8b2698215bf913913a42a7a0ca26c8c7101f`。跟踪中的既有 v1 夹具相对 HEAD 无差异。

`OCS-T7-R4-F1` 关闭。单个字母加冒号后带目录分隔的写法按盘符路径隐藏，`D:.`、`D:..`、单独的 `D:`、UNC 与反斜线路径同样隐藏，小写、百分号编码与多层前缀走同一检测链。评审者自造的盘符相对、父目录、括号包裹、多层编码、UNC、URL 与带前缀 ARN 样本分别放进模型名与 provider 名，在三条入口下模型组均隐藏、目录标记不公开、All 计量保留。`qwen3:8b`、`model:latest`、`hf:zai-org/GLM-4.6`、`B:q4_K_M`、`D:model.gguf` 与普通限定名保留。

`OCS-T7-R4-F2` 关闭。All 的缺价名按相同期间、分组或时间键下健康端的价格事实判定归属，只移除隐藏的 OpenCode 组独有的名字。含 Codex、Claude、OpenCode 的独立实扫在三条入口下都保留共享的 Codex 缺价名一次与 Claude 的缺价名，带客户端前缀的缺价与映射注记保留。

无新增发现。

#### 接受的边界

- 单独一段、以点开头的名字（如 `.foo`）作为名称显示；单独的点、双点、进入目录后的隐藏段与点段仍被过滤。
- 前缀后跟本地目录的写法（如 `local:models/team/x`）按后缀的目录形态隐藏。
- 节律时间格没有单端数据，以健康端近 30 天的聚合名单判断。只有 OpenCode 使用某共享名的格子可能多留一个健康端本来就公开的名字；OpenCode 独有的标签与目录不进入负载，金额、计数与其他字段不变，现有 App 不显示这些名字。
- 按用户决定照原样显示的形式：两段目录名、首段非惯用目录名的多段路径、无协议的域名、主机加端口，以及 `accounts/<账号>/…`、`projects/<项目>/…` 这类非 ARN 的云资源名。

#### 评审者的验证

`./internal/desktop` 整包一次：仓库原有的 174 个顶层用例、472 个节点通过，2 个既有 profiling 用例跳过。该次命令退出 1，原因是评审者自写的 overlay 实扫用例把周日起始的日期编号直接用在周一起始的节律格上；修正这条临时用例后定向对照通过，候选代码与仓库用例未变。三个变异（去掉盘符相对路径过滤、去掉健康端同名缺价证据、恢复隐藏所有点开头的名字）分别触发 3、8、2 个断言失败，均无编译失败。`git diff --check HEAD` 与既有夹具的差异检查退出 0。

作者在同一候选上的结果：L2 选择器 `^TestOpenCodeDesktopUsage` 169 个节点通过，整包 472 个节点通过、2 个跳过，66 个变异全部由断言击杀，公开目录的 11414 个模型 ID 无一被误挡。

#### 未验证

原生 App、Widget、App Group 写入与 Swift 解码归任务 9。全仓、race 与真实 OpenCode 数据库不在本轮范围。
