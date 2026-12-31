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

## Round 3 — 2026-12-28

### 📋 托管守卫修复复评

📊 综合评分 68/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

Round 2 通过后的提交 `f5e16693` 首次随 PR 165 跑托管 CI（运行 52467763982），`desktop` 作业在原生构建之前被守卫拒绝，报 `resident XCTest guard: unexpected macOS project routing`：基线同步带入了 Sparkle 的包引用，守卫不认识。Round 2 的 PASS 只覆盖模拟输入，托管条件下的失败由此暴露。本轮对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加 `scripts/resident-xcode-harness.py` 与 `scripts/test-resident-hosted.py` 的未提交修复，范围差异指纹 `240a0bde8db27d5ed5fe3043086eafe7f6489f18`，起止一致。修复由 Codex Astra 完成，评审者为 OpenCode Sol max 的独立冷会话，只读。

#### 🔴 必须修复的问题

- `T4-T4-R7-F1`（P1）官方 Sparkle 2.11.0 框架顶层的 `Updater.app` 符号链接被托管清单与独立产物检查当成额外可执行包拒绝。-> repaired in candidate，见 Round 4。
- `T4-T4-R7-F2`（P1）独立入口没有可用的 Sparkle 冷启动构建路径：没有准备锁定的二进制输入，构建沙箱也拦截对它的读取与暂存。-> repaired in candidate，见 Round 4。
- `T4-T4-R7-F3`（P2）额外的共享 scheme 在托管入口通过、在独立入口被拒，两入口规则不一致。-> repaired in candidate，见 Round 4。

#### 🟡 建议改进

- `T4-T4-R7-F4`（P3）workspace 预检与锁文件缺失的错误会把私有路径写进托管公开日志。-> repaired in candidate，见 Round 4。

#### 🟢 优点

- 首次托管失败的根因成立，候选能识别合并后锁定的 Sparkle 工程。
- 托管准入、自编 Mach-O 的签名与架构检查、公开诊断的既有脱敏没有被放宽。

#### 📝 总结

模拟输入测试 51 项通过。原生构建与 XCTest 执行仍无证据。四项发现全部进入修复。

## Round 4 — 2026-12-29

### 📋 托管守卫修复复评

📊 综合评分 76/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为同一 HEAD 加三个脚本文件的未提交修复，范围差异指纹 `8e8705b88a337883eeb493b85fc65edb2f120e7a`，起止一致。修复由 Codex Astra 的新冷会话完成，夹具改为按官方 Sparkle 发行件的实物清单生成。评审者为 OpenCode Sol max 的独立冷会话，只读。Round 3 的四项发现全部关闭。

#### 🔴 必须修复的问题

- `T4-T4-R8-F1`（P1）托管封存把官方 Sparkle 随 XCFramework 暂存到产品目录的五份通用架构调试符号文件当成自编可执行代码，架构检查只接受 arm64，因而失败。-> repaired in candidate，见 Round 5。
- `T4-T4-R8-F2`（P2）独立入口下载只限制重定向协议，没有限制重定向主机。-> repaired in candidate，见 Round 5。

#### 🟡 建议改进

- `T4-T4-R8-F3`（P3）独立准备阶段下载或解压失败时，异常把含私有根与本机 HOME 的完整命令打印到终端。-> repaired in candidate，见 Round 5。

#### 🟢 优点

- 两条入口对官方实物的链接形状、冷准备与 scheme 预检均按实物通过，错位、重定向到框架外、普通目录替代等反例被拒。
- 候选自带测试正常运行时不启动任何 Apple 开发工具垫片。

#### 📝 总结

评审期间一个探针在未带 `DEVELOPER_DIR` 的环境里调用了系统的 `lipo` 垫片，触发了系统的开发者工具安装提示；未安装任何东西，此后派发说明禁止这种调用。三项发现全部进入修复。

## Round 5 — 2026-12-29

### 📋 托管守卫修复复评

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为同一 HEAD 加五个脚本文件的未提交修复，合计 +1344/−50，范围差异指纹 `0d21755687ba8a2a588e9173ef9fa48e038cf410`，起止一致。修复由 Codex Astra 的新冷会话完成。评审者为 Claude Opus 5.6 xhigh 的独立冷会话，只读；方法包括用项目已有的真实产物、官方 Sparkle 与 Xcode 原件搭出产品树，在其上运行未改动的候选。Round 4 的三项发现全部关闭。

#### 🔴 必须修复的问题

- `T4-T4-R9-F1`（P1）守卫要求 `codesign --verify --strict` 对每个自编主程序返回 0。arm64 链接器自动写入的签名没有资源封印，这类主程序位于 bundle 内时该命令固定返回 1，封存在第一个自编 bundle 就失败，独立入口在 arm64 主机同样失败。自带测试里的签名校验是替身，从不模拟这种失败。评审验证的修法是加 `--ignore-resources`，改字节、普通 ad-hoc 签名、带 entitlements、双架构仍被拒。

#### 🟡 建议改进

- `T4-T4-R9-F2`（P3）签名被拒时的公开诊断看不出 bundle 类别与原因。
- `T4-T4-R9-F3`（P3）自编件架构、支持框架内的链接目标、检查子进程的 `DEVELOPER_DIR` 三处判断没有测试保护。

#### 🟢 优点

- 33 个对抗样例全部被拒，新增的调试符号与测试支持组件放行条件足够窄，自编件原有检查没有减弱。
- 修掉 F1 后，清单与签名两步在评审搭的产品树上没有再出现误拒。

#### 📝 总结

候选自测 69 项通过，作者的 12 个变异全部被击杀；评审另做 11 个，6 个被击杀，4 个存活，其中 3 个即 F3。评审建议封存先查完全部文件再一次报告全部不符项，主控采纳并纳入修复。原生构建与测试执行仍只能由托管 CI 证明。三项发现全部进入修复。

## Round 6 — 2026-12-29

### 📋 托管守卫修复复评

📊 综合评分 94/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为同一 HEAD 加五个脚本文件的未提交修复，合计 +1923/−153，范围差异指纹 `732aa9ec56e143fb9b5126dec5f76e7d979e43f1`，起止一致。修复由 Codex Astra 在原作者会话完成，包含把封存检查改为查完全部文件再一次报告。评审者为 Round 5 的 Claude Opus 5.6 xhigh 评审会话，只读。Round 5 的三项发现全部关闭，本轮没有发现误拒或漏放。判 FAIL 是因为项目规则要求范围内的发现全部关闭。

#### 🔴 必须修复的问题

无 P1 或 P2。

#### 🟡 建议改进

- `T4-T4-R10-F1`（P3）汇总改造新增的收口点缺少测试。删掉 `app_facts` 的 `checks.finish()` 后，独立入口放行被改动的 Sparkle 文件；封存比对忽略新增条目后，往 App 里加一个文件托管流程仍成功退出。另有硬链接拒绝、不可读目录、Helper 配对失败三处同类。81 项自测在这五个变异下全部通过。
- `T4-T4-R10-F2`（P3）问题摘要按所属名字母排序只留前 12 组，`test` 与 `widget` 的签名失败会被次要项挤掉，私有文件里同样被截断。厂商副本里的坏硬链接或坏链接被重复计数。

#### 🟢 优点

- 未改动的候选在真实产物树上清单、11 个签名与封存全部通过，托管与独立两条入口走完全流程，其中 `xcodebuild`、runner 准入与锁用替身。
- Round 5 的 33 个对抗样例加本轮 16 个封存样例全部被拒，公开摘要不含路径。汇总改造没有减弱失败语义。

#### 📝 总结

候选自测 81 项通过，作者的 12 个变异全部被击杀，评审期间没有启动开发工具垫片。真实 Xcode 产物与四组测试的实际运行仍只能由托管 CI 证明。两项发现进入修复，修完复评增量。

## Round 7 — 2026-12-29

### 📋 托管守卫第六轮修复增量复评

📊 综合评分 70/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为 HEAD `ec7896448ce3dee89ce9b6e2af3d477874a4ad67` 加 `scripts` 与 `.github` 下五个文件的未提交改动，范围指纹 `41ce5c987efb1c04a3410903a00843317bc8fb54`，起止一致。评审者为 Claude Opus 5.6 的独立冷会话，只读。方法是用真实 `sandbox-exec` 与真实命名的构建根重放夹具和产品代码的文件操作，运行守卫测试与各工具自测，并做 27 个变异。本机不构建 App，路由类 32 项 XCTest 没有实际运行。

`T4-T4-R10-F1` 与 `T4-T4-R10-F2` 关闭：上轮五个存活变异均由具体断言击杀，摘要不再丢行，重复计数已去掉，公开摘要不含路径。`T4-T5-R1-F5` 仍开放：独立入口的选择清单、互不串跑与数量核对正确，路由用例数量从源码推导并与实际执行集合逐项比对，但入口跑不通，见下。守卫测试 107/107，Python 工具测试 74、17、25、6 全过，Ruby 工作流测试 82 拒绝、10 接受，预检自测 41 条通过。30 个非法选择器全拒，35 个合法写法全收，21 种越界写入与 49 个对抗样例全部被拒。

#### 🔴 必须修复的问题

- `T4-T4-R11-F1`（P1）新增的路由沙箱 profile 会让 32 项路由测试中的 31 项必然失败，托管入口与独立入口都过不去。三处阻断要一起处理：其一，生成路径正则时根路径里的 `-` 和 `.` 被双重转义，规则匹配不上真实构建根，作者自测的临时根恰好不含这两个字符；其二，任务 5 夹具用 `FileManager.createFile` 的原子写，被只准写构建根的规则拦下，应改夹具而不是放宽规则；其三，profile 禁止执行构建根内的程序，`access(X_OK)` 随之失败，产品代码会判定 Helper 不存在。三处都处理后这组文件操作全部通过。

#### 🟡 建议改进

- `T4-T4-R11-F2`（P3）8 处改坏后 107 项守卫测试仍全过，其中最要紧的是独立入口 `finish()` 的最终判定，以及独立入口为路由类选用路由 profile 的那一行。

#### 未验证

真实 XCTest 在路由 profile 下的表现、Xcode 26.6 真实产物、五组测试的托管结果。任务 4 必须与任务 5 的路由测试文件和工程登记一起交付，单独交付时守卫测试有 3 项不通过。

## Round 8 — 2026-12-29

### 📋 托管守卫第七轮修复增量复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: VERIFIED

对象为 HEAD `a6c2a0255113fe2e75f51fc63764977dd90c9f3d` 加 `scripts` 与 `.github` 下五个文件的未提交改动，范围指纹 `e172732fd4c5d1aae597fabe03a456bb12ae113c`，起止一致。评审者为 Claude Opus 5.6，与上一轮是同一评审会话，作者为 Codex Astra。方法是用真实 `sandbox-exec` 在两种真实命名的构建根上重放，并把真实的路由测试编成测试包放进候选原样的沙箱规则里运行；本机不构建 App。

`T4-T4-R11-F1` 关闭。路径正则已修，自测改用含 `-`、`.` 与空格的构建根。可执行放行只针对占位 Helper 这一个文件，构建根外的执行与写入没有放开，22 条越界操作在两种根上全部被拒；上一轮记的 21 条为笔误。夹具写入一处没有放宽规则，改由任务 5 的夹具配合：夹具未改时前 14 项全部失败；只改两处写法后，标准根与含空格的根都是 32/32 通过；用任务 5 当前的夹具为 37/37 通过。`T4-T4-R11-F2` 关闭：8 个存活变异全部被具体断言击杀。`T4-T5-R1-F5` 在任务 4 一侧关闭。无新发现。

守卫测试 115/115，篡改样例 49/49 被拒，30 个非法选择器全拒、35 个合法写法全收，Python、Ruby 与预检自测全部通过，既有检查没有被削弱。

#### 未验证

Xcode 真实构建产物下的托管流程与托管 CI、arm64。任务 4 的脚本必须与任务 5 的路由测试和工程登记一起交付，单独交付时守卫测试有 3 项不通过。

### 证据收口

「未验证」里的托管流程由托管 macOS CI 给出。分支在提交 `704dc3beb59a929bbf1cc419cdf11885f963b202` 上的运行 52964248264 全部作业通过。`desktop` 作业 164006661271 的各阶段退出码都是 0，包括 `app-build`、`resident`、`routing`、`ordinary`、`restart1` 和 `restart2`。`ResidentHelperSessionTests` 在 `resident` 阶段执行。这是本专题第一次所有原生阶段都通过的托管运行。

该提交在本轮复评之后还包含任务 5、任务 6 的改动、托管流程的后续修复以及对 main 的合并，这些改动各自经过独立评审，记录在 [read-routing](read-routing.md) 与 [refresh-intent](refresh-intent.md)。arm64 之外的架构没有另行验证。

证据门禁查询结果为 `VERIFIED`，评审与 L3 两项各有一条通过记录，内容状态摘要 `e8122a89d47cfc6bfa56c0552c6ef4c9468340f340d263b5eab0016b8a7928b0`。
