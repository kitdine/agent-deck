---
status: active
topic: claude-compact-usage
subject: compact-spec-closure
---

# 任务 7 compact-spec-closure 的评审

本记录覆盖任务 7 `compact-spec-closure`：把 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md` 同步到任务 1 至 6 已交付的行为，并向版本收口提供发布说明要点。候选只改这两份规格，没有改代码、测试与专题文档。

评审方法：两轮都是 Antigravity gemini-4-neon（medium），与作者不同 harness；Round 1 为独立冷会话，Round 2 在同一评审会话复评。作者为 Codex gpt-6.2-sol（medium）。评审全程只读。

## Round 1 — 2026-12-26

### 📋 任务评审

📊 综合评分 9.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象：HEAD `d1975b3b3c5fa003a9bc6cb258269f0fcdd95da2` 加未提交改动，文档指纹 `cec9a7f5923e003b43632b8ed5852637ec608e2d`（`git diff HEAD -- docs` 的对象哈希），代码差异为空。改动为两份规格，95 行新增，33 行删除。

#### 发现

- **CCU-T7-R1-F1（P3）改写引入主谓不一致。** `cli-design.md` 中描述来源根为符号链接的一句，主语改为复数后谓语仍是 `stores`。处置：CLOSED，Round 2。

#### 核实通过的部分

- 来源布局、compact 计量口径、去重、等量接管与有证更正、不明重叠转待核、删除来源与伴随文件改写后的保留、升级首扫与重建顺序、JSON 计数字段的含义，逐条与已交付代码及测试一致。
- 产品规则写对：已计入的用量不因来源删除而撤回；同一笔执行只计一次；无法证明唯一归属时不新增、不分摊、不推定收费。
- 迁移与版本历史行按具名步骤「Claude request index migration」书写，没有写死迁移编号。
- 全文横查没有遗漏的矛盾旧文字；体例符合文档工作流，没有本机绝对路径。
- 发布说明要点覆盖任务节点名的三项，用语面向用户，出处可在本专题评审记录中找到。
- 四项检查全部退出 0：`python3 scripts/check-docs.py`、`make check-whitespace`、`git diff --check`、`bash scripts/check-topic-docs.sh claude-compact-usage`。

## Round 2 — 2026-12-26

### 🔄 修复复评

📊 综合评分 10/10

Verdict: PASS
Completion gate: VERIFIED

评审对象：同一 HEAD 加未提交改动，文档指纹 `89b8e826deb9ab4b2d9050c90865c1d1cc1af9c0`，代码差异为空。

#### 发现状态

- **CCU-T7-R1-F1 CLOSED。** 评审把本轮差异与 Round 1 候选逐行比对，唯一变化是该句谓语改为 `store`，没有夹带其他改动；句子语法正确，意思不变。这一处由主控按评审建议直接改动。

没有新增发现。四项检查在本轮指纹上重跑，全部退出 0。Round 1 的其余结论仍然成立。

#### 发布说明要点

供版本收口采用：

- **Claude 用量口径。** 现在也统计 Claude 压缩上下文时留下、可以逐笔核实的模型调用。普通日志与压缩记录里的同一次调用只算一次。已计入的用量在删除日志后仍保留。重叠无法核实时暂缓补计，保留已计用量。
- **历史补扫范围。** 升级后的第一次用量扫描会检查磁盘上仍可发现的压缩调用记录，并按需补读相关普通日志。补计限于日志里仍有逐笔证据、能确认独立且此前未计的调用。没有逐笔记录的早期压缩不会从汇总数估算费用。
- **回退限制。** 换回旧版程序不会把数据库降回原来的格式。升级后的状态须用支持该数据库版本的版本打开。确需回到旧版时，用匹配的旧版把经过验证的升级前备份恢复到单独的空状态目录，核对后再切换。

#### 留给版本装配的复核

- 核心库迁移编号在装配时统一排定。本专题分支上 Claude 请求索引这一步当前为 44；规格使用迁移名，装配后复核版本历史行。
- `cli-design.md` 的 Desktop Snapshot 段落与 `cli-manual.md` 中引用 core schema 41 的几处基线文字描述的是旧的全局兼容头，装配后按最终版本号一并更新。
- 专题 `architecture.md` 把迁移写成两个索引，结构图省略了已交付请求表的更正证据列；实际交付为两张表，更正证据与请求登记一起持久化。稳定规格只描述索引用途，不受影响。
