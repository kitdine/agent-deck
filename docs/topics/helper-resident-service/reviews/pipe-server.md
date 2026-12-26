---
status: active
topic: helper-resident-service
subject: pipe-server
---

# 任务 3 私有只读管道服务端评审

## Round 1 — 2026-12-26

### 📋 任务评审

📊 综合评分 9/10

✅ Verdict: PASS
Completion gate: VERIFIED

对象为 `t3/helper-resident-service-design` 的 HEAD `690c41f278635da3c7b4b924ed83d68fdb3997f7`，含新增文件的非文档差异指纹为 `c12b8ff8ded9a30f3f7df5be1560aa6363893fa0`。Codex Sol 实现，OpenCode 额度耗尽、Claude 停用且 Antigravity 周额度不足以完成生命周期复核，由独立冷会话 Codex Astra medium 只读核对六个 Go 文件、直接调用方、实际断言及同指纹测试记录。起止身份一致。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无开放项。

#### 🟢 优点

- `cmd/agentdeck/main.go` 只按第一个参数分流私有入口。服务端复核根、账户及安装配对，隔离路径指向临时 HOME。读取前后均核验身份。
- 私有 v1 帧使用四字节大端长度和 UTF-8 JSON。输入和握手答复上限为 16 KiB，快照结果 8 MiB，会话单读与批读 512 KiB。读取长度后先检查上限，按会话和请求号关联唯一终态。
- 三种读操作复用任务 2 的判据。只读未命中不构建内存快照。参数、库版本与归属错误不作为普通未命中。会话批次保留同代限制及部分结果。
- 查询与读写泵分开。取消、停止及 EOF 路径收束查询。请求结束时清理只读池并核查两库及 WAL、SHM 描述符，终止时清池先于释放归属锁。

#### 📝 总结

`scripts/run-go-test.sh ./cmd/agentdeck ./internal/desktop -run TestResidentPipe` 普通和定向 race 各 16 项通过。另有一个顶层子进程入口按设计跳过，由 CLI 夹具实际启动。普通模式确认已发布文件命中。早期 race 运行要求冷读命中而失败，修订后的 race 运行在约 254 ms 收到无数据的显式 miss，仅证明此分支和随后读取、清理通过，不证明内部超时根因或 race 命中。

十项变异均触发预期行为断言，两包 vet 和 CLI 构建通过。独立评审复用上述隔离证据。Swift 端配对、传输故障回退与重启、真实安装和维护联验仍由后续任务验证，常驻默认路由尚未开启。
