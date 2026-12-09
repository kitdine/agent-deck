---
status: historical
topic: antigravity-support
subject: agy-quota-measurement
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-quota-measurement

## Round 1 — 2026-12-03

### 独立评审结果

📊 综合评分 9/10

✅ 结论: FAIL

- 证据门禁：FAILED

- **T6-R1-F1** `[P2]` -> open `ad-antigravity-support-t6`。已知会话从未登记任何测量时，实际 CLI 在普通额度换号后误报 `The sampled account changed`，而换号前为 `Start a measurement first`。隔离 SQLite 中两次样本数均为 0，普通额度代次从 0 升至 1。text 和 JSON 均退出 1，stdout 为空，JSON 错误码均为 `measurement_missing`。原因是失效事务清除样本后，`finish` 使用全局额度失效原因推断测量归属。修复需保留仅供本机使用的受影响会话证据，与清空样本在同一事务生效，并覆盖受影响和从未采样两类结果。[架构 §5.1](../architecture.md#51-登记与重放) · [CLI 契约](../ux/cli.md#3-采样与估值状态) · [测量入口](../../../../../internal/quota/antigravity_sample.go) · [失效事务](../../../../../internal/quota/antigravity_capture.go)

复评候选绑定已核验 SSH 签名的 `HEAD=90cca0d4570e03e0765095e9faa5c5442db9841d`、29 个 Go 路径和 SHA-256 `d011e91e0cc1badbcf1439657f5eb150c9fb03f46a6a0b1176baf7d444d259f0`。Reviewer 使用 Codex `gpt-6.2-sol`、原生 `max`，冷启动且只读。派发指定 Standard，执行端未单独回传实际档位。

项目包装器在 quota、usage、desktop、CLI 的聚焦用例中通过 12 个顶层与 20 个子用例，无失败或跳过。覆盖 StatusLine、手动端点、结算边界、旧 token、代次、重置、估值及旧端。CLI 编译退出 0；实际隔离 CLI 复现在上述文案断言退出 1。确认阻断后停止扩大验证。本轮清单 45/54，独立 race、Schema 与备份／App Group、PTY 和完整断言映射待后续核对。G1/G4 属操作者验收。

**Completion gate 为 `FAILED`。** 精确候选的 CEv1 WorkUnit `antigravity-support:agy-quota-measurement` 已绑定独立评审失败；待限定修复、复评和交付测试。

#### 修复候选

`T6-R1-F1` 的修复将清槽时最多两个受影响会话的摘要和目标代次保存为本机归属，随样本失效事务一并提交。旧端点内容清除，重新登记移除该会话的失效归属。实际 CLI 对照确认从未采样的已知会话在普通换号前后均报告 `Start a measurement first`，受影响会话报告 `The sampled account changed`。两类结果均为 `measurement_missing`、退出 1、stdout 为空。

定向 6 项和 race 3 项通过，覆盖样本隔离、清槽回滚、完成后的读取、CLI 和备份导出／恢复清理。CLI 构建、vet、gofmt、差异检查和隐私检查通过。相较 Round 1 改 7 个 Go 文件，包含一项备份隐私回归。HEAD 仍为 `90cca0d4570e03e0765095e9faa5c5442db9841d`，30 路径候选 SHA-256 为 `35a657b8251a01cf3ab57c03186b0bcbe7d33401de4f1418b7c66a903adb32c7`。该候选进入独立复评，G1/G4 属操作者验收。[归属存储](../../../../../internal/quota/antigravity_sample_store.go) · [CLI 回归](../../../../../cmd/agentdeck/quota_sample_antigravity_test.go)

## Round 2 — 2026-12-03

### 独立复评结果

📊 综合评分 9/10

✅ 结论: FAIL

- 证据门禁：FAILED

- **T6-R1-F1** 已关闭。隔离 CLI 验证受影响的活跃槽和最近完成槽所属会话返回换号提示，从未采样会话返回普通缺测量提示。text 与 JSON 均退出 1、stdout 为空，JSON 错误码为 `measurement_missing`。39 条 CLI 命令符合预期，22 条拒绝逐字匹配。
- **T6-R2-F1** `[P2]` -> open `ad-antigravity-support-t6`。同一会话的第二次完成测量 M2 已替换 M1。M2 因换号清除前，延迟读取 M1 正确返回 `measurement_missing`。清除 M2 后，M1 的旧完成票据被误报 `account_changed`。当前读回只匹配会话摘要。归因需匹配被清除的采样 ID 和代次，普通缺少测量入口仍按会话判断。普通和 race 独立对照均复现，race 检测器无报告。[完成读回](../../../../../internal/quota/sample_read.go) · [架构 §5.1](../architecture.md#51-登记与重放)

绑定 `feature/antigravity-support`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、30 路径 SHA-256 `35a657b8251a01cf3ab57c03186b0bcbe7d33401de4f1418b7c66a903adb32c7`，起止一致，暂存区为空。Codex Sol `max` 冷启动只读复评，派发等级为 Standard。CLI 构建及进程验收通过，定向回归 6 项、备份／结算 2 项通过。手动换号及票据组和 race 组各 1 通过、1 失败。独立估值、旧版与超前 Schema、原生 App Group 和 PTY 矩阵留待下一轮收口。G1/G4 属操作者验收。

**Completion gate 为 `FAILED`。** 失败绑定上述候选。

#### 修复候选

本机失效记录保存对应槽的会话摘要和采样 ID 摘要，绑定失效后的代次。普通 `finish` 核对会话归属。完成票据读回还核对原代次和对应样本。新回归同时断言换号清除的 M2 为账号变更、已被替换的 M1 为缺测量。重新登记清理同会话的全部标记，现有备份规则清理标记与两类摘要。Go quota 与 backup 构建、gofmt 和差异检查通过。[归因](../../../../../internal/quota/antigravity_sample_store.go) · [回归](../../../../../internal/quota/antigravity_sample_test.go)

修复候选为 `fab1abc8195f816e8150302dc18cc2c88f6cd91e4e713b0fa0fd365cb47967de`，30 个产品路径，相较 Round 2 改 5 个文件。行为回归和独立门禁留待 Round 3。

## Round 3 — 2026-12-03

### 独立复评结果

📊 综合评分 10/10

✅ 结论: PASS

- 证据门禁：FAILED

- **T6-R1-F1** 已关闭。从未采样会话在换号前后保持普通缺测量提示，实际受影响会话给换号提示。text 和 JSON 均退出 1、stdout 为空，JSON 错误码都为 `measurement_missing`。
- **T6-R2-F1** 已关闭。独立复跑确认 M1 被替换后及换号后都为缺测量，实际被换号清除的 M2 返回内部 `account_changed`。同会话双槽、跨会话错配、连续换号、重新登记和失效回滚通过。无新增发现。[样本存储](../../../../../internal/quota/antigravity_sample_store.go) · [完成读回](../../../../../internal/quota/sample_read.go)

绑定 `feature/antigravity-support`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、30 路径 SHA-256 `fab1abc8195f816e8150302dc18cc2c88f6cd91e4e713b0fa0fd365cb47967de`，起止一致，暂存区为空。Codex Sol `max` 冷启动只读复评，派发 Standard。定向测试 3 项、独立复现与备份清理 5 项、race 7 项、估值／Schema／Serving／PTY 13 个顶层和 32 个子用例均退出 0。无竞态报告。隔离 CLI 在三档 PTY 尺寸能渲染，缩放保留 Tokens，Esc 退出 0，屏幕和光标恢复。终端属性仅归一了系统 raw/restore 对照同样设置的 Darwin PENDIN。Desktop wire 排除 5 个注入私有值，App Group 边界覆盖 wire 与序列化源码。G1/G4 属操作者验收。

当前候选进入 L3 交付验证。

#### 交付验证

上述候选全量 Go 退出 1。27 包通过、3 包失败、2 包无测试；2,440 个顶层通过、3 个失败、15 个夹具入口跳过，2,668 个子用例通过、1 个失败。关联根目录的运行用例收到 `probe source changed`，性能模板的子扫描退出 1，其输出被夹具合并。额度执行器超时夹具因本次沙箱拒绝 `/bin/ps` 失败。在同一候选仅放行该系统工具后，精确单例诊断退出 0。保留原始全量退出码。

任务指定 race 实际选中 64 个顶层用例。quota 30、usage 12、CLI 手动和采样分片各 1 均通过。CLI 其余分片 16 通过、4 失败，失败集中于四个 StatusLine 捕获或只读路线的行为断言。四项在普通全量通过。race 全范围保留 68 个子用例，均通过，选择器分片并集完整且无重叠，`DATA RACE` 为 0。五包 vet、CLI 构建、格式、差异、空白及隐私检查通过。起止清单一致。运行使用 Go 1.27.4、Apple Clang、合成 HOME 与离线 vendor。

Round 3 独立 PASS 保留。初次核验的 CEv1 为 `NOT_VERIFIED 2/3`。其余失败需定位原因并限范围验证，复用已核对的通过证据。

#### 定向交付复核

同一候选的普通覆盖由原全量通过记录和三个定向对照组成，共 2,443 个顶层通过、2,669 个子用例通过、15 个夹具入口跳过。链接目录用例在签名基线的受控 WAL 提交重叠下报 `probe source changed`，等检查点后通过。性能模板夹具在 `/tmp/ad-s` 的本地 Unix socket 获得沙箱所需权限后通过。额度超时子用例复用此前的 `/bin/ps` 放行对照。原全量退出码保留为 1。

原 race 选择的 64 个顶层中仍有四项失败，各自单跑复现。200 ms 内的阶段记录分别在现有库打开 225.8 ms、合格路由检查 201.4 ms、投影写入 230.9 ms、恢复前初始写入 206.5 ms 时耗尽预算。后两项在签名 HEAD 的对照中也失败。已到达的 68 个子用例通过，无竞态报告。修复范围限定四项 CLI 夹具，保留真实转发、锁争用、代次变更、只读预览及窗口断言。独立复评结果维持 PASS，L3 交付仍待修复及复验。

#### 交付夹具修复

交付修复候选 SHA-256 为 `98cff832b9eb10dd71581c86f55d7c3326e1afc698db85d76afd548dc209c483`，HEAD 同前。30 个产品路径仅 [CLI 采集测试夹具](../../../../../cmd/agentdeck/quota_antigravity_test.go) 一处字节变化，暂存区为空。成功采集和路由转换通过真实 CLI 入口及 SQLite 写入器，200 ms 截止使用校准到夹具墙钟的虚拟时钟。真实子进程保留逐字节转发、写锁持有时零写入及缺库不重建的控制。

普通定向通过 4 个顶层和 2 个子用例。相同选择器三轮 race 通过 12 个顶层和 6 个子用例，无跳过、无数据竞态报告。独立 Round 4 针对新夹具与复用边界，完整 L3 与 G1/G4 仍待验收。

## Round 4 — 2026-12-03

### 独立复评结果

✅ 结论: PASS

- 证据门禁：VERIFIED

起止均绑定 `feature/antigravity-support`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、30 路径 SHA-256 `98cff832b9eb10dd71581c86f55d7c3326e1afc698db85d76afd548dc209c483`，暂存区为空。相比 Round 3 仅改变 CLI 捕获夹具，样本失效归属、完成票据绑定及其回归输入一致。T6-R1-F1 和 T6-R2-F1 维持关闭，无新增发现。

复评验证了以当前墙钟校准的虚拟捕获、真实 Darwin BootStamp、生产 CLI 路由和真实 SQLite。成功路径仍执行生产 200 ms 截止；真实子进程在持锁和移走 core 时验证逐字节转发、零写入和不重建。检查了首次读 stdin 的未知路由、后续 B 换号、缺 key 时的只读投影，以及暂停和恢复的代次与窗口水位。临时移除入口路由拒绝导致 A 被错误切至代次 1、窗口降至 0，原断言拒绝。

项目 wrapper 下四项 CLI race 通过，包含 2 个命名子用例。守卫与截止清理 race 另通过 3 个顶层、5 个子用例。两组退出 0，无跳过或数据竞争报告。入口突变对照退出 1，符合预期。Go 1.27.4、Apple Clang 21、GOMAXPROCS=2、合成 HOME、短 TMPDIR 与离线 vendor。独立 Codex Sol `max`，派发 Standard。复评报告披露了运行时自动附带的历史时间线，结论以当前源码、独立执行和受控突变为据。

交付验证按任务 6 覆盖受影响的 Antigravity 选择器，核对其余包的可复用证据。完整集成套件依任务 9，真实墙钟正向捕获耗时与 G1/G4 仍单独验收。

CEv1 已登记 Round 4 独立复评及经范围核实的契约证据。当前精确候选为 2/3，待实现测试完成。

#### L3 交付验证

当前候选的普通 CLI 和原 race 选择器各通过 22 个顶层及 20 个子用例。race 三分片与原清单无遗漏或重叠，包含两项命名路由子用例和辅助入口，两种模式均无跳过或数据竞争报告。Go 1.27.4、Apple Clang 21、合成 HOME、短 TMPDIR、本地 IPC、离线 vendor。CLI vet、gofmt、Git 差异、隐私和空白检查均退出 0。

按编译输入审计，唯一改版文件只进入 CLI 测试构建。复用 quota、usage、Desktop 的普通证据，quota 和 usage 的 race 证据，以及 CLI 生产构建、PTY、备份和契约证据。任务 6 范围普通合计通过 66 个顶层、70 个子用例，race 合计通过 64 个顶层、70 个子用例。记录历史夹具跳过的原因及原退出 1，任务 9 继续承担完整集成套件。G1/G4 仍属操作者验收。

精确候选的 CEv1 三个必需准则均已验证。独立复评、契约合规及实现测试分别登记，并核对实际候选指纹。
