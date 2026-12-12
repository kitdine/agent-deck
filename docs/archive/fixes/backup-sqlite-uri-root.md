---
status: historical
retired: 2026-12-12
created: 2026-12-12
---

# 缺陷：显式包含会话时，备份可能归档相邻状态根的数据

Beads `ad-bug-backup-sqlite-uri-root`，v0.10.0，Lane A。使用受支持的状态根和隔离合成库复现，未接触实际用户数据。

## 现象

分别在 `run%41` 和 `runA` 建立可辨别的会话库。选择前者并显式包含会话时，备份命令可以成功，但解密归档后只能找到后者的标记。只有字面目录时，备份报 SQLite 错误 14。未选会话时不包含会话库。没有证据表明实际用户已遇到此问题。

## 根因

`internal/backup/backup.go` 中的 `Service.Create` 先检查字面路径，随后 `internal/store/store.go` 的 `BackupSQLiteFile` 将文件名直接拼入 SQLite URI。`%41` 被解码为 `A`。问号和井号也可改变 URI 的解析，给定的只读参数可能无法按预期生效。

## 修复边界

将来源作为 `url.URL` 的路径编码，单独指定 `mode=ro`。使用 `OmitHost` 保留相对文件名语义。沿用在线备份和既有会话选择、归档格式、加密、恢复与版本规则。未变更核心库打开、账户、安装或发布流程。

## 验证

基线 `cd8dd62666a4eb90dc496e74ed92bde235e7e8c7`，三文件代码树 `f8c11edfbedc0eb045d10c978e929b2e74ff8574`。相对基线的 `git diff --binary --full-index --no-ext-diff` SHA-256 为 `1aa6b76d0742c63df018156000864c17ed1a329e86546281a828083ce58078f7`。

```sh
scripts/run-go-test.sh ./internal/backup -run '^TestBackupSessionSnapshotUsesLiteralStateRoot$'
scripts/run-go-test.sh ./internal/store -run '^TestBackupSQLiteFile(LiteralSourceWithWAL|DoesNotCreateMissingSource|CopiesWALCommittedDataAndCanReopen)$'
```

Go 1.27.4、Darwin amd64，离线 vendor 与临时 HOME。修复前双根归档选错会话、单根打不开，直接快照的保留字符和缺失文件对照也失败。修复后三个新增顶层用例通过，覆盖双根、单根、排除会话及缺失会话库，含保留字符的相对路径、已提交 WAL、主库及 WAL 字节不变、来源不存在时不建库。另有三个直接回归通过。两个包的构建、vet、Go 格式及空白检查通过。

## 组合边界

本项独立于 Antigravity 双库证明。该专题第 4 项在会话快照后清除证明，第 6 项也涉及 SQLite 文件路径。组合候选须核对字面路径、只读打开、证明清除及隔离恢复，不能仅由各自的定向测试推断组合验收通过。

## Review — Round 1

### 📋 会话备份来源隔离独立评审

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。

### 🟡 建议改进

无。

### 🟢 已核实的行为

2026-12-12，Claude Code 和 OpenCode 额度受限，按用户指定的 Codex 路线，由新的 Codex 6.3 Astra xhigh 冷会话独立复核上述三文件树。新增三个回归测试在原实现上均能检出错误。修订后新增三项和已有三项均通过。实际只读连接拒绝写入，返回 `SQLITE_READONLY`。公开 CLI 的创建和空目标恢复对照只含所选会话；禁用或缺少会话均不产生会话库。

### 📝 证据与边界

分别与 Antigravity 已提交的第 4 项及包含第 6 项候选的代码合成，在树 `c196d91c`、`12495f4c` 中创建、解密归档并恢复到隔离空目录。SQL 核实所选会话和已提交 WAL 数据保留，核心和会话证明均清空，活动页和空闲页未检出哨兵，来源主库及 WAL 字节未变。仅对上述组合的备份路径有效，不代表第 6 项其他行为或最终版本联合验收。未运行全套、原生或真实数据验收。

### 任务检查点

候选树 `f8c11edf` 的四项准则均通过。建议将本项代码、测试与记录单独签名提交，核实提交态证据后归档记录并推送独立分支。
