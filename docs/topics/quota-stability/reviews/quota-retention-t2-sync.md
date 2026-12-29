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
