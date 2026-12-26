---
status: active
topic: helper-resident-service
subject: read-contract
---

# 任务 2 只读接口评审

## 同步 T2 发布基线

目标 `t3/helper-resident-service-design` 的 `3a0bc4bf812c1bf16e3d41dcd2b7a40be045056b`（树 `57249aafc366696aa5bd1f4be62c4965c728ae1c`）与来源 `t3/incremental-ingest-usage-coverage` 的 `bc5b82c3dc923c1586c0b888385b99384f892e9b`（树 `bf8258f13a6e3fd202c2e68445d653568ea4edde`）无冲突三方合并。结果 `641381386efb33bd6f59933737577ec5b748f2be`，树 `7994bd1138b8db1f6d139b664a10f3bd9ba173ee`。

Antigravity Gemini Neon xhigh 独立核实相对来源仅多目标已有的六份专题文档。文档结构及暂存差异检查通过，复用来源任务 9 的验证。基线评审 9.5/10，CEv1 `helper-resident-service:read-contract-t2-sync` 两项均通过。T2 已提供发布读取接口，真实维护及进程生命周期仍归后续验证。

## Round 1 — 2026-12-26

### 📋 任务评审

📊 综合评分 9.4/10

✅ Verdict: PASS
Completion gate: VERIFIED

基于上述合并提交，六个非文档文件的差异指纹为 `48ccc9200f160937fda15a58d655d7992a572405`。实现由 Codex Sol 完成。OpenCode 额度耗尽、Claude 已停用且 Antigravity 周额度不足，改用全新 Codex Astra medium 只读会话独立核对 Go 调用链、测试断言、隔离包装和同候选结果。起止指纹一致。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无未决发现。旧夹具未注入注册探针时可以调用系统注册工具，初跑未证明隔离。验收仅采用阻止执行 osascript 和 pluginkit 后的复跑。两项阻断预检均返回 71。不能据初跑推断真实系统命令执行成功。

#### 🟢 优点

- 已有文件和只读命中共用校验、代际复查与投影。保留价格失效、订阅、Health、空 Checks 及最近条目裁剪。需要当日自举或补齐会话行时只读入口返回 miss，有限命令在内存中回退一次。无效请求、超前 schema 和所有权拒绝仍返回错误。
- 会话批次以首个可用视图固定代际。换代后保留前四项已验证结果，其余报告不可用。冷读证据服从同一身份读取期限。
- 核对数据库、WAL、发布文件与目录项，未见扫描、迁移或持久写入。已有共享内存文件可更新 SQLite 读标记，样本在偏移 104 处有变化。未声称全部共享内存字节不变。

#### 📝 总结

`scripts/run-go-test.sh ./internal/desktop ./cmd/agentdeck -run TestResidentRead` 的隔离运行通过 13 项。桌面包 163 项通过，2 项外部剖析用例跳过。CLI 直接回归 9 项、旧有限命中对照 3 项通过。9 项变异均触发行为断言。对照复用共用底层读取器，逐字段比较前已单独校验并归一化单调采样时间。两包 vet 和 CLI 构建通过。未验证真实安装、管道配对、进程回收、传输回退、常驻默认路由或整仓 CI。
