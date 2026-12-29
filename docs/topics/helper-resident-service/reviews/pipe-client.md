---
status: active
topic: helper-resident-service
subject: pipe-client
---

# 任务 4 私有只读管道客户端评审

## Round 1 — 2026-12-28

### 📋 任务评审

📊 综合评分 78/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为 `t3/helper-resident-service-design` 的 HEAD `937ce8fd8eaa296bd031fecad27f7e4e262993b7` 加 15 项未提交改动，含新增文件的非文档差异指纹为 `d2e16485470b8bd0efb8c02f678ace20497a71fe`，起止一致。实现由 Codex Astra 完成，其中托管验收脚本的一部分由 OpenCode Sol 起稿后被接手。评审者为 Antigravity Gemini Neon high 的独立冷会话，只读。方法是静态审阅 Swift 会话、测试、夹具、工程注册、六个脚本和两个工作流，并运行模拟输入测试。按用户要求，本机不构建、不登记 App，原生打包验收留给 GitHub 托管 CI。

#### 🔴 必须修复的问题

- `T4-T4-R5-F1`（P1）`scripts/resident-xcode-harness.py` 的 `check_signatures`。独立入口 `scripts/test-resident-xcode.sh` 封存时要求固定 Helper 与 App 内全部 Mach-O 完全未签名。darwin/arm64 上 Go 链接器与 Apple 链接器总会写入 linker-signed 的 ad-hoc 签名，同文件的托管路径已按该形态断言，独立入口因此在主平台必然失败于封存。修法是两条路径共用同一判定并补模拟用例。-> repaired in candidate，见 Round 2。
- `T4-T4-R5-F2`（P2）同文件的 `registration_manifest` 对 `RegisterWithLaunchServices` 写死严格解析。托管 CI 上编译或链接失败、已有构建描述而尚无 `AgentDeck.app` 时，清理路径抛出 `FileNotFoundError`，清理被误记为拒绝且清理退出码为 1。修法是仅完整构建时严格要求产物存在，并补不替换该函数的部分构建清理用例。-> repaired in candidate，见 Round 2。

#### 🟡 建议改进

无。

#### 🟢 优点

- `ResidentHelperSession` 的单实例、握手、排队、错误请求号、迟到答复、取消、一次结算、超时、卡死回收后重建、`FD_CLOEXEC` 与关闭子端副本、兄弟进程存活时的 EOF，与任务 3 的服务端帧约定及任务节要求静态一致。16 项专项测试方法齐全。
- CI 与发布预检两个入口都绑定托管环境变量。缺失、不可用和伪造四种输入均被拒绝。没有给 runner 增加权限、登记或清理动作。
- 原有 284 项共享测试、489 项 App 测试和 119 项 Widget 测试没有被排除。本机普通路径行为不变。

#### 📝 总结

`python3 -I -S -B scripts/test-resident-hosted.py -v` 为 40 项通过，`python3 -B scripts/ci/docs_tools_test.py -v` 为 73 项通过，`bash scripts/test-release-preflight.sh` 通过，工程文件 `plutil -lint`、四个脚本的 `bash -n`、Swift 6 语法解析和 `git diff --check HEAD` 通过。四项关键守卫变异均被击杀。两项发现各有模拟复现。

## Round 2 — 2026-12-28

### 📋 任务复评

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为同一 HEAD `937ce8fd8eaa296bd031fecad27f7e4e262993b7` 加 15 项未提交改动，非文档差异指纹为 `a756369e4517515c6b3e3c826c7e02f4288a7280`，起止一致。修复由 Codex Astra medium 完成。复评者为 Antigravity Gemini Neon medium 的新冷会话，只读，范围是 Round 1 的两项发现与其后的增量，未变部分沿用 Round 1 在指纹 `d2e16485470b8bd0efb8c02f678ace20497a71fe` 上的结论。

#### 🔴 必须修复的问题

无。

- `T4-T4-R5-F1` closed：`check_signatures` 与托管路径共用 `inspect_signature` 和 `hosted_signature`，独立模式同样生成检查沙箱。放行未签名，以及经 `--verify --strict` 校验、无证书身份、无 entitlements、特殊槽为零的 arm64 linker ad-hoc 签名。拒绝带证书身份、带 entitlements、特殊槽非零、非 arm64 或带 `_CodeSignature` 材料的输入。原复现不再出现，接受与拒绝两侧各有模拟用例，四项签名变异均被击杀。
- `T4-T4-R5-F2` closed：`registration_manifest` 增加 `complete` 参数，仅完整构建时对 `RegisterWithLaunchServices` 严格解析。部分构建后的清理不再抛出异常或误记拒绝，完整构建与独立登记路径仍严格。新增不替换该函数的用例和悬空符号链接越界负对照，三项变异均被击杀。

#### 🟡 建议改进

无。

#### 🟢 优点

- 修复没有放宽本应拒绝的签名或缺失产物。同类入口横查无遗漏。

#### 📝 总结

在指纹 `a756369e4517515c6b3e3c826c7e02f4288a7280` 上，`scripts/test-resident-hosted.py` 为 43 项通过，`scripts/ci/docs_tools_test.py` 为 73 项通过，`scripts/test-release-preflight.sh` 通过，四个脚本的 `bash -n` 与 `git diff --check HEAD` 通过。

完成门禁保持 NOT_VERIFIED。任务节要求的同一次成功打包后的验收只能由 GitHub 托管的 macOS runner 证明：Xcode 26 的完整 build-for-testing，真实的签名与架构检查，runner 进程谱系与构建节点集合，16 项专项加常规回归及两次重启定向执行，四个目标的注销清理与脱敏摘要。首次运行通过并登记证据后再更新门禁与任务表状态格。
