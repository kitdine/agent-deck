---
status: historical
created: 2026-12-03
retired: 2026-12-03
---

# 缺陷：中止扫描遗留的盘点长期处于 pending

Beads `ad-bug-scan-pending-inventory-leak`，v0.9.0。工作区使用 `fix/scan-pending-inventory-leak`。本修复接续共享扫描发布修复。

## 现象

受控复现先完成一轮扫描，再留下两个未收尾的盘点。另一轮正常完成后，核心库和会话库均仍留有两个 pending 盘点。

## 根因

一般回收保留 pending 盘点，保护并行受理过程中尚未切换为头的记录。中止扫描若未写入终态，后续例行回收也会保留其盘点。

## 修复边界

生产扫描持有状态根独占扫描锁时，开始新一轮受理前可终结遗留盘点。随后沿用有限批次的回收，并保留正在使用的覆盖头和最近完整盘点。

## 验证

扫描运行时回归使用独立临时状态根。它检查新轮完成后两个库的覆盖头和盘点终态，并保留已有同轮恢复及普通盘点隔离回归。

## Review — Round 1

### 📋 中止扫描盘点回收评审

📊 总体评分：9/10

✅ 评审结论：FAIL

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

- **INVENTORY-R1-F1（P3）。** `TestAbandonedInventoryReclaimPreservesHeadAndLatestComplete` 核对回收结果，但把清理合成一次无界删除仍可通过。增加能证明前批已独立提交、后批失败只留下未删行的定向回归。

#### 🟢 已满足的部分

- 普通与 Serving 扫描均在拿到状态根独占扫描锁后才清理。两种请求共用前置锁门，另有用例确认实际进入 Serving 批次后完成回收。
- 暂停事务先提交，再逐批删除覆盖行和盘点。现有的按轮 API 仍只暂停该轮，注释与其行为一致。
- 回归确认覆盖头、最近完整盘点和重试身份保留。单连接夹具确认暂停事务在回收前归还连接。

#### 📝 总结

Reviewed state `52d56e33011f243f501274199db12fced4f5c322`，四文件候选 SHA-256 `4004f2942a35348207e8b104fb5a105ac6e727f0ecceaf530aeae7262ab4ac47`。Claude Opus 5.5 high Standard 原生独立评审员 `a82a511328959cb57` 使用源码和定向测试确认实现与锁边界。评审员未按简报调用本工位 CodeGraph。主控同步本工位索引，核对两个入口、共用暂停函数和回收调用，并对照实际源码采纳评审核实的实现结论。

独立定向非 race 检查通过。之前普通定向通过 48 项，批量 race 有既有 Serving 子用例超时，候选与基线的单例复测均通过，原因仍未确定。托管 Actions 将验证最终提交。

完成门禁：NOT_VERIFIED

## Review — Round 2

### 📋 回收批次复评

📊 总体评分：10/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

无。

#### 🟢 已满足的部分

- INVENTORY-R1-F1 已关闭。新用例在 129 条检查点中故意令最后一次删除失败，验证暂停状态和前一批的 128 行删除均已提交。
- 删除 checkpoint 语句去掉 `LIMIT ?` 后，同一用例因剩余 129 行而失败，期望值为 1。变异退出 1，出现预期的测试断言。
- 生产实现和原先四个已核对文件字节一致，沿用第 1 轮关于锁门、两种扫描入口、连接归还及保留权威盘点的核对结果。

#### 📝 总结

Reviewed state `52d56e33011f243f501274199db12fced4f5c322`，五文件候选 SHA-256 `b4042f5b288f5db605695b48e84bff66491ebe470498b547449a5ea8d4a60184`。Claude Opus 5.5 medium Standard 原生评审员 `a8876c96bf40d6cbb` 在独立冷上下文复核新回归。主控核对了候选指纹、断言和定向运行结果。

`scripts/run-go-test.sh ./internal/store -run '^TestAbandonScanInventoriesCommitsReclaimBatches$' -count=1 -v` 退出 0，测试耗时 0.35 秒。该用例覆盖中止盘点的 checkpoint 删除批次。托管 Actions 负责最终提交的更广范围验证。

完成门禁：VERIFIED
