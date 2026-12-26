---
status: active
topic: incremental-ingest
subject: session-plan
---

# session-plan 任务评审

## Round 1 — 2026-12-23

### 📋 任务评审

📊 综合评分 8.0/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审方法：独立冷会话，与作者不同的 harness。作者为 Codex gpt-6.3-astra（medium），评审为 Claude Opus 5.6（high）。候选为分支 `t3/incremental-ingest-session-plan` 在 HEAD `abd4f07a4b3c140dec908ceddccec0ec5a9c3501` 上的未提交改动，指纹 `cd54d47c61728685bf16204f8e64fee98c6c8006`，4 个文件，+264/−48。

分源计划本身正确，没有发现会产生错误数据或丢历史的问题。不通过的原因是下面两条。

#### 🔴 必须修复的问题

1. **II-T4-R1-F1（P2，CLOSED，Round 2）Antigravity 日志末尾有未写完的行时，每次扫描都遍历全文索引。** 未变判定新增了游标等于文件大小的条件，只豁免了压缩来源。Antigravity 的游标只推进到最后一个完整行，有残行时必然小于文件大小，于是扫描每轮都把这个没变的来源算作已变化，前后各读一次文档视图，而原生判定仍认为它未变化，这些读取没有任何产出。触发场景是 Antigravity 写一行的中途退出或被杀，此后每次扫描都触发，直到日志续写。评审用 6 万条合成文档测得来源无变化时的重复扫描从 15–21 ms 变成 411–566 ms，扫描结果不变。分源计划同时把这类来源永久列为待扫描。
2. **II-T4-R1-F2（P3，CLOSED，Round 2）两条常见的计划分支没有用例守护。** 把捕获后又追加的来源改判为可复用，四个计划用例全部通过；去掉压缩来源的豁免，包内其余用例也全部通过。两处当前行为都正确，缺的是用例。

#### 🟢 验收核对

- 单域失效、只需事实修复不重读正文：`TestSessionPlanDomainInvalidationAndFactRepair`。
- 零 ctime、游标不完整：`TestSessionPlanIncompleteProof`。
- 迟到改写：`TestSessionPlanLateRewrite`。
- 全局不可读路径：`TestSessionPlanGlobalUnreadablePaths`。
- 没有找到把已变化来源判为可复用的真实路径。捕获后消失的来源进暂缓，捕获前消失的进未观测，后者不构成删除许可。
- 既有的协调器计划与整批未变判定和 HEAD 等价；仅用量路径不接触会话库；没有迁移或 schema 变化。计划入口还没有生产调用方，由任务 5 接线。

#### 🟡 观察

- 事实修复集合是候选集合，包含已用尽重试次数的来源，非空不等于本轮必有工作。
- 暂缓的键可能是不可读目录，不一定是单个来源。

#### 实际运行的命令与结果

全部经 `scripts/run-go-test.sh -timeout 60m -p 1`，HOME 与临时目录隔离。`./internal/session` 整包顶层 256 通过、0 失败、0 跳过；`./internal/scanruntime -run 'Session|Plan'` 9 通过；`./cmd/agentdeck` 的会话扫描与 watch 相关子集 13 通过。

变异覆盖五类：去掉 ctime 非零、游标或解析版本检查；去掉迟到复验；改事实修复条件；不传或错判不可读路径；清空差集。这些都被击杀。存活的是 F2 的两个，以及恢复 HEAD 行为的那个（即 F1）。

## Round 2 — 2026-12-24

### 📋 任务复评

📊 综合评分 9.3/10

Verdict: PASS
Completion gate: VERIFIED

评审方法：同一评审者（Claude Opus 5.6，high）在原评审线程里复评增量。修复由作者线程完成。候选 HEAD 不变，指纹 `06d5caa28e1b5ec6ccdbe3955b3d9914884d248e`，4 个文件，+366/−49。评审开始与结束时指纹一致。

修复按主控裁定进行：扫描的未变比较里，原生来源不参与游标等于文件大小的判断；分源计划对残行未变的来源与既有原生判定一致，列为可复用；身份、大小、修改与变更时间、解析版本、优先级、游标键和当前文件复验都不放宽。

#### 🔴 必须修复的问题

无。上轮两条发现都已关闭，本轮没有新发现。

- **II-T4-R1-F1 关闭。** 同一探针在 HEAD 与候选上统计扫描对文档表的查询次数：来源完整时连续三次都是 0；刚出现残行的首次扫描两边都是 2；残行未变的第二、三次两边都是 0。扫描结果与覆盖提交数相同。十二种残行场景里，计划判定与随后实际扫描是否跳过逐项一致：残行或完整行被同长度改写、残行变长、补完后追加、残行被删、同名同内容替换、另一根出现已登记副本、摘要标题变化，都进暂缓或待扫描；解析版本或游标键失效进待扫描；无变化可复用。整批覆盖捷径对残行清单仍返回否，与 HEAD 相同。
- **II-T4-R1-F2 关闭。** `TestSessionPlanGrowthAfterCapture` 与 `TestSessionPlanCompressedReuse` 分别击杀上轮存活的两个变异。

#### 🟡 观察

1. 整批捷径的完整游标要求没有用例守护。去掉后包内用例仍通过，探针里捷径变为是，但跳过数与覆盖提交数不变，没有见到错误结果。
2. 原生来源在捕获后被改动的暂缓分支没有计划层用例。该复验函数是 HEAD 既有代码，本轮未改，探针确认当前行为正确。
3. 可以在 `TestSessionPlanNativeTornTail` 上各加一条断言来守护上面两点：残行未变时整批未变判定应为否；追加后用旧捕获做计划应进暂缓。这两条交给任务 5 接线时一并补上。

#### 实际运行的命令与结果

全部经 `scripts/run-go-test.sh -timeout 60m -p 1`，HOME 与临时目录隔离。计数为顶层用例的通过/失败/跳过。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/session` 整包 | 259 | 0 | 0 |
| `./internal/scanruntime -run 'Session\|Plan'` | 9 | 0 | 0 |
| `./cmd/agentdeck` 的会话扫描与 watch 相关子集 | 13 | 0 | 0 |

`make vet` 退出 0，`git diff --check` 通过。任务节点名的 L2 命令是会话整包，已在本候选上跑过。评审自建的探针不在仓库里。

#### 变异

| 变异 | 结果 |
| --- | --- |
| 追加改判可复用 | 击杀：`TestSessionPlanGrowthAfterCapture` |
| 去掉压缩豁免 | 击杀：`TestSessionPlanCompressedReuse` |
| 原生来源恢复严格游标 | 击杀：`TestSessionPlanNativeTornTail` |
| 仅扫描比较用严格游标 | 击杀：`TestSessionPlanNativeTornTail` |
| 仅分源计划用严格游标 | 击杀：`TestSessionPlanNativeTornTail` |
| 短游标放宽到所有客户端 | 击杀：`TestSessionPlanIncompleteProof` |
| 原生来源不比较身份、大小和时间 | 击杀：`TestSessionPlanNativeTornTail` |
| 不比较原生游标键 | 击杀：既有的 `TestAntigravityUnchangedLogRepairsCursorContext` |
| 整批捷径不要求完整游标 | 存活，见观察 1 |
| 原生来源跳过捕获后复验 | 存活，见观察 2 |

#### 未验证

没有使用真实语料，没有跑全仓测试、race 与 acceptance 标签用例，也没有验证任务 5、7、8 接线之后的行为。
