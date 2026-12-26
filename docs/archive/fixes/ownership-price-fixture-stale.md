---
status: historical
created: 2026-12-26
retired: 2026-12-26
---

# 缺陷：所有权屏障的两个报价更新子用例因注入响应过时而失败

v0.11.0，Lane A。基线为 `ff403e65a01001fba6697989cc68d50a9dea8431`。来源是版本装配前的预检。只改测试。

## 现象

带 `agentdeck_acceptance` 标签运行 `TestOwnershipAllCommandSurfacesBehindBarrier` 时，`price.update/default` 与 `price.update/explicit-isolated` 两个子用例失败。命令按报价覆盖不足返回 1，用例期望 0。同一顶层用例的其余 274 个子用例通过。这组用例不在 PR CI 内，版本装配时手动运行，所以失败一直留在主线。

## 根因

用例向子进程注入的 HTTP 响应仍是旧的扁平报价对象。现行的 `price update` 只从 models.dev 目录下载，读取各第一方 provider 下的 `models`，并要求总数至少 100、OpenAI 与 Anthropic 各至少 10。旧响应里没有这些键，解析结果为 0 条，命令正确地报告覆盖不足。产品行为没有问题，过时的是测试夹具。

## 修复边界

- `cmd/agentdeck/contract_test.go`：从已有的测试辅助代码里提取 `buildModelsDevFixture`，原调用方式不变。
- `cmd/agentdeck/ownership_guard_acceptance_test.go`：注入符合现行目录形态的合成报价，共 90 个 OpenAI 模型和 12 个 Anthropic 模型；只应答现行的目录地址，删除旧地址的响应。通过分支仍要求命令以 0 退出。
- 不改产品代码，不放宽覆盖门槛，不改期望退出码。
- 同标签下没有发现其他使用旧报价响应的夹具。

## 验证

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 -parallel 1 -timeout 10m -tags agentdeck_acceptance -run '^TestOwnershipAllCommandSurfacesBehindBarrier$' ./cmd/agentdeck` | 276 个子用例全部通过；修复前同一命令 274 通过、2 失败，其余 274 项前后逐项一致 |
| 把注入响应临时换回旧形态后重跑上一条 | 两个报价子用例重新报出覆盖不足，恢复后指纹不变 |
| 不带标签的构建与受影响的合同用例 | 通过 |
| `go vet ./cmd/agentdeck` | 无输出 |

## 范围外

`TestOwnershipDoctorAndRefusalGoldenBehindBarrier/doctor_refused/text` 在主线上同样失败，原因是拒绝提示的金标没有跟上已合入的文案。该项的金标与原型同步在提交 `96335827`，随 Claude compact 用量与遥测结算的合入进入主线，不属于本记录。没有运行 `cmd/agentdeck` 整包、全量与 race。

## Review — Round 1

2026-12-26。独立冷评审，只读；Claude `claude-opus-5-6`，medium 档。作者为 Codex `gpt-6.2-sol`，high 档。分支 `t3/fix-ownership-price-fixture`，HEAD `ff403e65a01001fba6697989cc68d50a9dea8431`，开始与结束代码指纹均为 `7d4464e7abec459f204d14a5e517537160a341f5`。

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

### 逐项判断

1. **只改测试：通过。** 改动只有上述两个测试文件。产品代码、覆盖门槛和期望退出码都没有动。
2. **夹具与地址：通过。** 夹具形态与仓库内的 models.dev 快照一致。`price update` 只有一个下载点，地址就是现行目录地址，不再请求旧地址。
3. **辅助函数提取：通过。** 提取前后行为等价。所在文件没有构建标签，带标签与不带标签都能编译。
4. **约束力：通过。** `default` 和 `explicit-isolated` 必须在屏障内成功退出。`explicit-real` 仍要求退出 1、报 `state_ownership_refused`、标准输出为空。
5. **Doctor 金标用例：未改动。**

### 发现

无。

### 评审者的验证

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 -parallel 1 -timeout 10m -tags agentdeck_acceptance -run '^TestOwnershipAllCommandSurfacesBehindBarrier$' ./cmd/agentdeck` | 276 个子用例全部通过，无跳过 |
| 不带标签定向运行 11 个受影响的顶层合同用例 | 全部通过 |
| `go vet ./cmd/agentdeck`，带标签与不带标签各一次 | 无输出 |
| 三个反证，经 `-overlay` 注入而不写候选文件：响应改为 404；Anthropic 模型数降到 9；产品多请求一次旧地址 | 每个都让 `default` 和 `explicit-isolated` 以断言失败，没有编译失败 |

### 范围限制

评审者没有运行 `cmd/agentdeck` 整包。间接用到该辅助函数的其余用例没有逐个运行，依据是提取前后等价且直接调用方已通过。
