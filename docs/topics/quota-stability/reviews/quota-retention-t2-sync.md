---
status: active
topic: quota-stability
subject: quota-retention-t2-sync
---

# 额度留存的增量摄取基线同步评审

## Round 1 — 2026-12-26

### 📋 三方合并与迁移兼容性

📊 综合评分 9/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

Codex GPT-6.3 Astra medium 独立冷会话核对两个父版本、自动合并结果和冲突处理。目标 `t3/quota-stability-design` 为 `ef89e3fb33cf64d86cc20affc158f94c6c8bc536`（树 `0e111367a0aa7cb780b81cbc76f7d7f4e6135742`），来源 `t3/incremental-ingest-usage-coverage` 为 `f84ec74c46df41235e6f6852e89c850b75e7b5c4`（树 `d25061783ae229ae45f0801365d5d0cad0d49bd1`）。自动合并树 `c066d1c4ddb0248cefe46400c478a71c69318997`，评审对象为解冲突后的暂存树 `2bc4a7b0fde12e7fa2d7dd76e2411595b8095cb8`。

#### 🔴 必须修复的问题

无。解决 26 处文件冲突，另调整 9 个路径。保留 43 至 45 的迁移顺序，追加额度留存 46。核心与会话覆盖存储均为 2，46 只接受 45 作为前驱。请求号按读取重投影，独立只读发现待升级时停止，常规刷新保留迁移。旧额度署名仍取决于当前归属证据。原型保留单独的 Health 页脚。

#### 🟡 建议改进

独立评审按两父差异排除了未变的业务规则，没有重开既往展示设计。动作 ID、协调器发布顺序、双端原生验收及后续遥测迁移各按所属任务验证。

#### 🟢 点名验证

`scripts/run-go-test.sh` 定向分组累计 101 个不同顶层用例通过。初次跨迁移用例比较了未序列化的内存字段而失败。仅调整测试，比较两次消费者读回结果，保留文件摘要、头、两域和请求号检查。单例通过，未把原失败分组记为整组通过。共享层 12 份源码与 6 份测试及支持文件通过离线类型检查，沙箱预检退出 134，未执行 XCTest。

#### 📝 总结

`npm run --offline build:single` 成功，17 张登记图的文件名、尺寸和 SHA-256 与清单一致。无界面浏览器启动超时，实际渲染验证 0/17。CEv1 `quota-stability:quota-retention-t2-sync` 已核对独立评审，跨层接口回归仍待完成。本轮不代表整个额度专题或版本验收通过。

## Round 2 — 2026-12-29

### 🔄 合并收尾验证与差量复评

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

合并现场 HEAD `ef89e3fb33cf64d86cc20affc158f94c6c8bc536`，MERGE_HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，评审对象为暂存树 `00ade5cfc64616c256dfa4340ef6947f97f0c2d5`。Claude Opus 5.6 high 在第一轮评审的树之后做收尾验证，为让校验通过改了两个测试与校验器文件。Antigravity Gemini 4 Neon 独立冷会话复评这部分差量，共三轮。

#### 🔴 发现状态

- T7-MERGE-R2-F1 closed: `WidgetTimelineTests` 对旧格式槽的订阅段改为逐项断言。先确认写入前确有额度，再断言 `reading` 与 `selected_clients` 原样读回、`clients` 为空、`available` 为假，并核对磁盘原文的键集合。
- T7-MERGE-R2-F2 closed: `AgentDeckVerification` 的校验器对磁盘原文和读回结果各查一遍，口径相同。
- T7-MERGE-R3-F1 closed: `architecture.md` 补写旧格式槽订阅段的字段口径，按读取开启与关闭两种情况分别说明，与 `v1Slot` 和 `testTheV1SlotNeverHoldsWithdrawableQuota` 一致。主控对照实现核实了这段文字。

#### 🟢 点名验证

- Go 五个包的定向用例通过。共享层 347 项中 346 项通过，余下一项需要原生夹具。
- Widget 测试目标 168 项通过，五份夹具的校验器退出 0。原型 17 张登记图逐一比对一致。
- 四个变异均由断言击杀：把额度写进共享文件、丢掉 `selected_clients`、清空其他域、把 `available` 写成真。
- 复评方核对了上述运行日志与变异日志，没有重跑。

#### 📝 总结

相对第一轮评审的树，产品代码没有变化。`AgentDeckAppTests` 只做过类型检查，需要原生夹具的一项、全量与 race 均未在本机运行，由托管 CI 证明。第一轮提到的跨层接口回归同样留给托管 CI。本轮不代表整个额度专题或版本验收通过。

## Round 3 — 2026-12-29

### 📋 第二次基线合并与托管 CI 修复复评

📊 综合评分 91/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 `t3/quota-stability-design` 上以 `d9f396636862c8d1bf303a97f6f315c2a1b0b115` 为 HEAD、`74b54d9553213d08ebf2ba942110d4ac7997e60e` 为合并来源的暂存索引，索引树 `fa55b68bbf4bde6a938420a4c51900c5cb648917`，纯合并树 `5229a53c475d374bf27c37e462dd61576feef06a`，评审起止索引指纹一致。修复由 Claude Opus 5.6 的合并作者完成，评审者为 Antigravity Gemini 4 Neon，只读。起因是上一次合并推送后托管 CI 失败：`desktop` 四项 `AgentDeckAppTests`，Linux race 的 `TestIsolatedEndToEndFlow` 与 `TestDiscoveryStopsWithItsContext`，以及 `scanruntime`、`store`、`usage` 多个分片 30 分钟超时。

相对纯合并树恰为四个非产品文件，增 93 行、减 17 行，无第五处差异，无产品代码变化，未合并路径为 0，迁移顺序 43 至 45 后接 46 成立。四项 App 测试同根因：测试替身写死旧读取命令 `quota`，产品已按架构改用 `desktop quota-snapshot --request-id`；替身只对齐命令并新增请求 ID 合法且不重复的检查，刷新次数、顺序与权限标志的断言未放松。`desktop.snapshot` 契约夹具新增 `presentation` 段，只增不改，与 Go 结构体和 Linux 托管输出一致；`cli-design.md` 与 `cli-manual.md` 尚未描述该段，按本专题任务表由任务 10 在收口时同步。数据竞争的修复随 T2 合入。分片规划算法未动，权重按两个 PR 的托管实测补充，Linux 8 片重放最大单批 1050 秒。规划器测试 25 例通过。

#### 🟡 建议改进

- `T7-MERGE-R4-F1`（P3）macOS 发版预检的 `scanruntime` 长用例权重表没有收入实测 425 秒的 `TestServingWithdrawsAReplacedContainer`，所在批估计约 1509 秒，余量约 291 秒。换出 165 秒的 `TestDatabaseCallsAreCancelable` 可把最差余量提到约 550 秒。

#### 未验证

`AgentDeckAppTests` 按限制没有在本机运行，由托管 CI 证明。评审方因重型槽位占满，没有独立复跑 `TestIsolatedEndToEndFlow` 与 `TestDiscoveryStopsWithItsContext`，这两项采用作者的本机结果，仍以托管 CI 为准。

## Round 4 — 2026-12-29

### 📋 分片权重修复增量复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 HEAD `c072b5c904ae2514d71d018c905181ae2d155a6b` 加 `scripts/ci/go_race_packages.py` 与 `scripts/ci/go_race_packages_test.py` 的未暂存改动，差异指纹 `b2e2e8d21b856fcd529f435d3a6580b7384daab3`，起止一致。修复由 Claude Opus 5.6 的合并作者完成，评审者为 Antigravity Gemini 4 Neon，只读。

`T7-MERGE-R4-F1` 关闭，无新发现。处置与上一轮建议的单条置换不同：上一轮漏算了另一条未登记的慢用例 `TestDatabaseFailureIsVisibleToTheRequest`，实测约 162 秒。按两次托管运行里 `scanruntime` 80 秒以上的 12 条用例重算，修复前最差余量为 133 秒，单条置换只能到 376 秒。作者改为去掉慢用例数不得超过分片数的限制，登记全部 12 条，慢用例从长到短放入当前最轻的批，最差余量为 633 秒。评审独立解析托管日志核对了 12 条耗时与这组数字。

旧权重表下两个平台的计划与旧算法逐行相同，单批 1200 秒预算仍强制，排序与分配确定，每个测试恰好出现一次。macOS 5 片的 `scanruntime` 五批估计 1155 至 1167 秒，全计划最差余量约 610 秒，落在 `cmd/agentdeck`；Linux 8 片与修复前相同，最大单批 1050 秒。规划器测试 25 例通过，预检自测 44 条通过。作者 3 个变异与评审另加的 4 个变异全部被具体断言击杀。预检检查脚本与文档只约束片数，无需改动。

#### 未验证

macOS 的权重取自 Linux 托管实测，合入 T2 之后还没有 macOS 预检数据，首轮发版预检后按实际耗时刷新。
