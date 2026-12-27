---
status: active
topic: versioned-client-adapters
subject: opencode-conformance
---

# 任务 9a opencode-conformance 评审

Beads `ad-versioned-client-adapters-opencode-conformance`。任务定义见 `docs/topics/versioned-client-adapters/tasks.md` 的「9a. `opencode-conformance`」一节，L2。

## Round 1 — 2026-12-24

### 评审信息

- 结论：FAIL，综合评分 7.0/10。两处生产文件只改注释成立，新用例命名与任务 9 的既有验收无问题；替身绕过了公共接缝，一条隔离用例恒真。
- 评审者：独立冷评审，只读；Antigravity `gemini-4-neon` high，由 Decisions 路由选定。作者为 Codex `gpt-6.3-astra` medium。
- 候选：`t3/versioned-client-adapters`，HEAD `d3ec73f026524e94de6748a02be1d42d0feddb8f`，4 个未提交文件，+339/−4。指纹开始与结束均为 `6df43118ab76e92d12a2c00000467385b1056e54`。
- 方法：对照任务节与架构「OpenCode 的单槽登记与两条轴」逐句核对；用 `go/scanner` 与 `go/parser` 独立比对两处生产文件去掉注释后的内容；任务节两条命令；overlay 变异。
- 未覆盖：全仓、`internal/ingest` 整包、原生测试与语料对账。

### 发现

- **VCA-T9a-R1-F1（P2）** 替身没有实现或调用 `ingest.DatabaseAdapter`、`ingest.LogicalSnapshot` 和 `RevalidateContainer`。登记版本从未被校验，零成员的容器复验退化为字符串比对，历史页与确认不感知槽位对象变化。把登记版本改成 0 的变异存活。
- **VCA-T9a-R1-F2（P2）** `TestOpenCodeContractResultIsolation` 把四种结构体放进 `map[string]any` 再做类型断言，结果由语言保证，不依赖被测逻辑。让 `confirm` 直接返回 true 的变异存活。
- **VCA-T9a-R1-F3（P3）** 记录键缺少架构「记录身份」规定的客户端前缀。
- **VCA-T9a-R1-F4（P3）** 缺旧代复用新代收据的反例，对应变异存活；缺旧轮完成行不得沿用给新轮、当前定稿的非空替换切换、空历史清单不判缺席；两处注释措辞可收紧。

Verdict: FAIL

Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-24

### 评审信息

- 结论：PASS，综合评分 9.5/10。Round 1 四项全部关闭，无新发现。
- 评审者：Round 1 的同一评审者复评，Antigravity `gemini-4-neon` high。修复者为原作者 Codex `gpt-6.3-astra` medium。
- 候选：HEAD `d3ec73f026524e94de6748a02be1d42d0feddb8f`，4 个未提交文件，+620/−5。指纹开始与结束均为 `477734850dd6ddae409271b5cd5a7c9ec51a8cbd`。

### 上轮发现处置

- **VCA-T9a-R1-F1：CLOSED**。假适配器在编译期显式实现 `ingest.DatabaseAdapter` 与 `ingest.LogicalSnapshot`。`RevalidateContainer` 核对对象证明、登记版本、捕获代、谱系、清单和活槽状态。零成员时断言容器复验 1 次、成员复验 0 次。历史页、历史成员确认、当前定稿和通用整成员完成四处提交前都经过复验，活槽对象、版本或轮次漂移均被拒绝。
- **VCA-T9a-R1-F2：CLOSED**。隔离用例直接调用事务替身的四个入口。12 个误投反例全部被拒，并用完整状态比较确认零变更；4 个正例各只推进自己的状态轴。
- **VCA-T9a-R1-F3：CLOSED**。来源键、会话号和记录键与架构规定的格式逐字一致，原生 ID 用无填充的 base64url 编码。
- **VCA-T9a-R1-F4：CLOSED**。四个缺失的反例均已补上，两处注释限定为 OpenCode 并注明令牌不含内容摘要。

### 仅注释的证明

`internal/ingest/logical_snapshot.go` 与 `internal/sourceid/key.go` 去掉全部注释后，词法单元（468/468、609/609）和规范语法树与 HEAD 完全相同。`internal/ingest/adaptertest/contract_test.go` 只增加两行注释（5106/5106），任务 9 的既有测试代码没有改动。

主控此前裁定：9a 的生产文件改动只有注释时，任务 10 的语料对账证据继续有效。该条件成立。

### 验证

| 命令 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `scripts/run-go-test.sh ./internal/sourceid ./internal/ingest/adaptertest -run 'LogicalKey\|DBSessionInterfaceConformance\|OpenCodeContract'` | 9 | 0 | 0 |
| `scripts/run-go-test.sh -race ./internal/ingest/adaptertest -run 'DBSessionInterfaceConformance\|OpenCodeContract'` | 8 | 0 | 0 |

- 三个受影响包的 `go vet`、`gofmt -l`、`git diff --check` 通过。
- 作者另跑了 `internal/ingest/adaptertest`、`internal/sourceid`、`internal/ingest` 三个整包，分别为 11/0/0、8/0/0、154/0/0。
- 变异：评审者 11/11 击杀，含 Round 1 存活的三项、作者新增项的抽查三项和自拟五项；作者 26/26 击杀。每项都有 `--- FAIL` 行，无编译失败。

### 范围限制

验证限于合成夹具、事务替身和公共接口。真实持久写入口属于 `incremental-ingest` 的任务 6a、6b，真实 OpenCode 适配器属于 `opencode-support` 的任务 3、3a。未跑全仓与原生测试。

Verdict: PASS

Completion gate: VERIFIED
