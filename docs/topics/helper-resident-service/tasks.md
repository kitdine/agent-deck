---
status: active
created: 2026-12-19
updated: 2026-12-20
---

# 常驻进程与运行架构任务

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/ | n/a | n/a |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `load-control` | [ ] | [ ] |
| 2. `read-contract` | [x] | [x] |
| 3. `pipe-server` | [x] | [x] |
| 4. `pipe-client` | [x] | [x] |
| 5. `read-routing` | [x] | [x] |
| 6. `refresh-intent` | [x] | [x] |
| 7. `scan-drain` | [x] | [x] |
| 8. `app-handoff` | [x] | [x] |
| 9. `update-boundary` | [x] | [x] |
| 10. `load-comparison` | [ ] | [ ] |
| 11. `resident-default` | [ ] | [ ] |

[需求](requirements.md)与[架构](architecture.md)依据用户已决范围修订，无新增交互表面。按需求、架构、分解顺序复评通过后派工。D4 数值在实施期间确定。共享文件按以下顺序排他写入，其他独立工作可并行。T5、T7 共用入口在装配前约定唯一写入者。

- EmbeddedHelperRunner.swift 按 5 → 6 → 7 → 8 → 11。
- scripts/test-resident.sh 按 1 → 8 → 9 → 10。
- 工程文件 AgentDeck.xcodeproj/project.pbxproj 按 4 → 5 → 6 → 7 → 8 → 9 → 11。下文「工程注册」均指此文件，新增 Swift 源码和测试逐项登记 PBXFileReference、PBXBuildFile、所属组及目标 Sources，已有文件勿重复登记。

## 验证约定

Swift 路径相对 apps/macos，Shared 指 AgentDeckShared。AgentDeck scheme 的 AgentDeckSharedTests（目录 AgentDeckTests）、AgentDeckAppTests、AgentDeckWidgetTests 各收对应测试。下列 Resident 测试类、脚本为对应任务新增，零用例失败。所有运行的工具进程使用临时 HOME，App 使用隔离的数据根、Debug 身份与隔离 App Group；测试宿主的 HOME 另有约定，三者的区别见下。禁止真实客户端、真实安装、生产状态和按名清理。只从封存语料克隆。原始数据放在操作者的 agentdeck-controller/v0.11.0/helper-resident-service 状态目录，正式记录保留候选、样本摘要和必要数据。

隔离涉及三个不同的目录，不能互相代替：

- **工具进程的 HOME**：`xcodebuild`、`xcresulttool` 等工具自己的 `HOME` 与 `CFFIXED_USER_HOME`，始终指向本次运行的临时目录。
- **测试宿主的 HOME**：实际执行测试的进程所见的主目录，只有经 `TEST_RUNNER_` 前缀转交才会改变。resident 与 routing 转交隔离目录。普通测试（App、Shared、Widget 三个目标）与两次重启不转交，本机和托管都是如此，因此宿主看到的是账户主目录。
- **App 数据根**：只取自 `AGENTDECK_TEST_HOME`，经 `TEST_RUNNER_AGENTDECK_TEST_HOME` 交给宿主。App 的来源目录、内嵌 helper 的 `HOME` 和 App Group 替身目录都由它得出，与宿主的 HOME 无关。

本文所说的隔离状态指 App 数据根，不含系统偏好：普通测试宿主使用固定的测试偏好套件 `com.kitdine.agentdeck.acceptance`，个别用例还会读取 `UserDefaults.standard`，两者都不在 App 数据根内。

任务 4 在 scripts/test-resident-xcode.sh 提供下列定向入口，沿用 scripts/test-macos-app.sh 的宿主隔离、构建产物清理与退出码传播。先核实 Debug 身份和隔离配置，关闭真实状态入口，缺 Xcode 或不符合隔离条件即停止。Xcode 的 Embed AgentDeck Helper 固定读取 apps/macos/build/agentdeck（project.pbxproj:610）。外层脚本持有工作树和产物锁直到测试及核验结束，直接调用 build-macos-app.sh 继承 FD 8/9，不能用 macos_child 包裹该嵌套构建。每次从含任务 3 的当前源码重新构建 Debug helper，隔离验收 helper 仅作夹具。按 test-macos-app.sh:60–72 在 sandbox 下准备需要的 native-driver、quota peers 与注册，Go 测试编译及注册经 scripts/run-go-test.sh，所需夹具路径按该脚本传入测试宿主。

记录构建前后源码指纹（含未提交和新增 Go 输入、依赖、标签、工具链），验证本次构建成功、固定路径可执行且与全新 DerivedData 中嵌入件逐字节相同。测试前后均比较并记录 SHA-256，任务 4 加隔离握手用例核实实际启动的内嵌件支持任务 3 协议。源码漂移、产物不符、旧入口、缺件或构建失败均停止，禁止以时间戳或旧文件存在代替。核心调用如下，实际脚本须检查每个指定类均执行。

```bash
set -euo pipefail
root=$(pwd -P)
source scripts/macos-build-lock.sh
sandbox=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
home="$sandbox/home"
mkdir -p "$home" "$sandbox/build"
lock_macos_build "$root" "$sandbox/build"
export HOME="$home" CFFIXED_USER_HOME="$home" GOCACHE=/private/tmp/agent-deck-go-build
export AGENTDECK_MACOS_BUILD_DIR="$macos_locked_products"
export AGENTDECK_NATIVE_FIXTURE_ROOT="$sandbox" TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT="$sandbox"
mkdir -p "$sandbox/account" "$sandbox/AgentDeck.app/Contents/Helpers"
macos_child go build -mod=vendor -tags agentdeck_acceptance \
  -o "$sandbox/AgentDeck.app/Contents/Helpers/agentdeck" ./cmd/agentdeck
# 在此按上文准备本轮所需夹具。
AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
  AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
  AGENTDECK_APP_CONFIGURATION=Debug AGENTDECK_GO_TAGS= bash scripts/build-macos-app.sh
helper="$macos_locked_helper/agentdeck"
embedded="$macos_locked_products/DerivedData/Build/Products/Debug/AgentDeck.app/Contents/Helpers/agentdeck"
test -x "$helper" && test -x "$embedded" || exit 1
cmp "$helper" "$embedded"
shasum -a 256 "$helper" "$embedded" > "$sandbox/helper.sha256"
selectors=()
for test_class in "$@"; do selectors+=("-only-testing:$test_class"); done
(( ${#selectors[@]} > 0 ))
macos_child env HOME="$home" CFFIXED_USER_HOME="$home" AGENTDECK_TEST_HOME="$home"   TEST_RUNNER_AGENTDECK_TEST_HOME="$home"   xcodebuild -project apps/macos/AgentDeck.xcodeproj -scheme AgentDeck -configuration Debug   -derivedDataPath "$sandbox/build/DerivedData" CODE_SIGNING_ALLOWED=NO   CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= "${selectors[@]}" test
shasum -a 256 -c "$sandbox/helper.sha256"
```

resident 与 routing 两组测试在 `scripts/resident-xcode-harness.py` 生成的沙箱规则内运行，默认禁止写私有构建根以外的任何位置。规则分两种：

- **本机**：没有例外。各阶段规则由 `test_local_rules_are_pinned` 按摘要钉住，改动须另行决定。
- **仅托管放行**：只加在这两组测试的规则上，并且只对所选 Xcode 的 `usr/bin/xcodebuild` 这一个可执行文件生效，测试进程和其他工具仍被拒绝。放行三项写入，依据是托管运行的内核拒绝记录：
  - `/dev/null`：启动测试运行器时用作标准输入输出。
  - `/dev/ptmx` 与已获内核授权的伪终端从端：同样用于启动测试运行器。授权随打开该终端的进程产生，只针对那一个终端；同一可执行文件的 fork 子进程会继承，可以重新打开其从端。换成其他可执行文件，或访问同一用户的无关伪终端，仍被拒绝。
  - 系统临时目录下 `TemporaryItems/NSIRD_xcodebuild_` 加六位字母数字的暂存目录：`xcodebuild` 原子保存自己的文件时必经，写入目标仍须在构建根内。

结果解析不需要放行。结果包第一次被读取时，`xcresulttool` 会在系统临时目录新建一个随机名目录，在里面生成结果数据库，再存回结果包；它不理会 `TMPDIR`。本机入口 `scripts/test-resident-xcode.sh` 与托管入口解析这两组结果时，都只给 `xcresulttool` 设 `XPC_NULL_BOOTSTRAP=1`，系统临时目录便改用 `TMPDIR`，即构建根内的 `tmp`。这个变量没有公开文档，若系统改变其行为，解析会像从前一样被拒绝，不会扩大可写范围；`test_a_process_without_a_bootstrap_takes_its_temporary_folder_from_tmpdir` 核对该行为，`test_shell_gives_only_the_result_reader_no_bootstrap` 核对本机脚本。`xcodebuild` 需要与系统测试服务通信，不设此变量。

托管的 `ordinary` 与两次重启不套外层沙箱，测试运行和结果解析都直接调用工具；其中测试运行与 `scripts/test-macos-app.sh` 的本机流程一样不套沙箱。这是用户 2026-12-30 的裁定：「这几个阶段不套沙箱」。这三个阶段含以 App 为宿主的测试，`xcodebuild` 经 LaunchServices 打开宿主 App；调用者在沙箱内时，App 会启动，但收不到参数、环境变量和输出重定向，因此不会加载测试包。放行 `job-creation` 不能改变这一点。

不套沙箱不放宽隔离要求：

- 工具进程的主目录与临时目录、测试宿主的临时目录，以及 App 数据根 `AGENTDECK_TEST_HOME`，都指向本次运行的夹具目录。App 使用 Debug 身份；缺少 `AGENTDECK_TEST_HOME` 时，宿主 App 拒绝启动。
- 测试宿主的 `HOME` 与 `CFFIXED_USER_HOME` 不改写，与本机流程一致。`DesktopPreferencesTests` 有一项要求账户主目录不被当作隔离主目录接受，改写后这项必然失败。
- 这三个阶段运行期间，没有规则阻止测试进程改写封存产物、源码与证据目录。每个阶段前后核对封存产物、源码和工具链，留下的改动会使运行失败；改后又复原的写入，以及对证据目录的写入，不在核对范围内。

托管身份由 `hosted_context` 判定：须同时满足工作流变量、runner 账户、检出路径与提交，且进程祖先中有 runner 的 `Runner.Worker`。只设置环境变量不能获得放行。

以下操作在托管的 resident 与 routing 中仍被拒绝：创建 launchd 任务、查询 LaunchServices 与钥匙串服务、网络、`/private/var/tmp`、系统临时目录的其他位置和用户主目录。增加放行须先有托管运行给出的被拒记录，并说明为何不能更窄。

托管测试阶段失败时，摘要的 `phase_denials` 给出该阶段的沙箱拒绝诊断，不参与通过判定。`ordinary` 与两次重启（含各自的结果解析）没有外层沙箱，不查询内核日志，固定输出 `{"unavailable": "not-sandboxed"}`，表示不适用。resident 与 routing 列出内核日志中的拒绝，读法：

- `rows`：已归属到本阶段进程的拒绝。
- `unconfirmed_rows`：内核合并上报的重复拒绝，时间与线程不明，只作参考。
- `unbound_events`：阶段时间内未能归属的记录数，可能是其他进程的拒绝，也可能是本阶段的。
- `unavailable`：没有诊断结果，值为固定的原因名，不表示没有拒绝。

拒绝列表不完整，**空列表不能证明阶段内没有发生拒绝**，缺少某一条也不能证明它没有发生：

- 内核日志的时钟会落后于系统时间，落后多少随时间变化，不能当作固定值。同一台开发机上测过两次：2026-12-30 晚约 6 分钟内从 17.7 毫秒增至 28.7 毫秒；2026-12-31 凌晨连续 5 次探针（系统已运行约 4 天）均落后约 85 至 110 毫秒，按被拒进程的创建与结束时刻夹出。托管 runner 未测。阶段最开头约 0.1 秒内的拒绝可能因此被漏掉，或计入 `unbound_events`。
- 内核日志会漏记：本机 6 个进程各被拒绝一次，只查到 2 条记录，原因未定位。阶段结束后的探针回执只证明日志可读且该回执可见，不证明此前的拒绝都已记录。

同一摘要的 `phase_targets` 给出失败阶段内各测试目标的计数。某个目标没有任何通过、只有 1 项失败时，先查它的宿主是否启动并加载了测试包，再查具体用例。`phase_targets` 与是否套沙箱无关，各阶段都适用。

`phase_failures` 逐个列出失败用例，不含用例名、断言文本和路径：

- `target`：测试目标，`case`：`目标/类/方法` 的 SHA-256 前 12 位。
- `failures`：该用例的不同失败及次数。`kind` 为 `crash`、`timeout`、`thrown-timeout`（抛出本项目的 `timedOut`）、`thrown-error`、`unwrap`、`assertion`、`explicit`（直接标记失败）或 `other`；`at` 为 `文件名:行号` 的 SHA-256 前 12 位，没有源码位置时省略。
- `omitted`：超出上限未列出的数量。`unavailable` 表示结果无法读取。

在同一提交的检出中运行 `python3 scripts/resident-xcode-harness.py case-names . <摘要>...`，即可由源码查回用例名与行号；不带摘要时列出全部用例。源码是公开的，摘要只避免日志直接出现名称，不是保密手段。

`phases_not_run` 列出没有留下命令记录的阶段。每个阶段先记录命令，再启动子进程，结束后写入退出码，因此按证据分三种情况：

- **没有命令记录**：列在 `phases_not_run` 中，该阶段的子进程没有启动。常见原因是前一阶段失败，后面的阶段都不再运行。
- **有命令记录，没有退出码**：不在 `phases_not_run` 中，也不在 `stages` 中。可能在启动前或启动时失败，也可能在运行中被中断；仅凭该摘要不能确认子进程是否启动过。
- **有退出码**：列在 `stages` 中，命令已执行并结束。

成功摘要不含上述诊断，字段和格式不因这三个阶段不套沙箱而改变。其中 `digests` 是各 JSON 证据文件的内容摘要，随各阶段的命令、规则文本和每次运行的临时路径变化，因此两次成功运行的摘要字节不会相同，不能逐字节比对。

仅执行定向验证。L2/L3 独立评审通过后由精确候选 CI 或一次对应回归补齐，Go 核心用 `scripts/run-go-test.sh ./...`，按影响执行 `make vet`、`make build-all`、`make check-arm64-size` 和隔离 `bash scripts/test-macos-app.sh`。文档收口 L0 用 `python3 scripts/check-docs.py`、`make check-whitespace` 与 `git diff --check`。

### 1. `load-control`

依赖 T2-L/C/P 稳定、I3 优化候选及同负载输入，不依赖 D4 数值。L3。新增 scripts/test-resident.sh 的隔离、候选标识、进程树采样与 control 模式，复用 T2/I3 负载驱动。运行 `bash scripts/test-resident.sh control`，验证污染保护及同输入恢复，记录按次路径冷暖启动、读延迟、空闲、整轮和锁分布，按架构 D4 清单向主控交付原始分布，报用户确定数值。无法隔离即拒跑。

### 2. `read-contract`

依赖 T2-P。L2。internal/desktop/{serving_cache,session_scope}.go、cmd/agentdeck/desktop.go 提取纯读命中与显式 miss。运行 `scripts/run-go-test.sh ./internal/desktop ./cmd/agentdeck -run TestResidentRead`，与原命中逐字段比较，覆盖空库、过期、身份改变、部分覆盖、价格、损坏及跨代 batch，断言无写入或迁移。

### 3. `pipe-server`

依赖 2。L3。cmd/agentdeck/{main,resident}.go、internal/desktop/resident.go 实现私有入口、配对、有限帧、撤销和 EOF 退出。运行 `scripts/run-go-test.sh -race ./cmd/agentdeck ./internal/desktop -run TestResidentPipe`，注入错版、换根、截断、慢读、超限、继承泄漏和断亲，验证拒绝任意命令。逐请求检查 CloseReadPools 后两库及 WAL/SHM FD 清零，覆盖取消、替换 inode、重验失败与 EOF，确认先清池后 ReleaseStateOwnership。

### 4. `pipe-client`

依赖 3 的帧契约与已实现的常驻入口。L3。Shared/ResidentHelperSession.swift、scripts/test-resident-xcode.sh 和工程注册。实现单实例 actor、握手、排队、终态、超时及回收。运行 `bash scripts/test-resident-xcode.sh AgentDeckSharedTests/ResidentHelperSessionTests`，模拟并发首启、错 id、迟到、取消、卡死和重启，并发启动兄弟进程验证 FD_CLOEXEC、父端关闭子端副本、兄弟仍活时断亲立即 EOF，断言一次结算及旧进程回收后才重建。

### 5. `read-routing`

依赖 2–4 和 T2-P。L3。含工程注册。Shared/EmbeddedHelperRunner.swift、Shared/ResidentHelperSession.swift 在仅隔离验收可开的模式接线三类读，保留原配对与解码。运行 `bash scripts/test-resident-xcode.sh AgentDeckSharedTests/ResidentReadRoutingTests`，核对重复读取复用、旧版、拒绝归属、单次内存回退、读失败、视图过期与 v1/v2 扫描终态不变。

### 6. `refresh-intent`

依赖 5、T7 公共规则与 T5 触发接口确认，以及 T7 任务 12 `quota-desktop-transport`。该任务先写 `cmd/agentdeck/quota.go` 与 `internal/quota/{refresh_schedule,sample}.go`，本任务在其结果上改权限与锁粒度，须保持其回归用例通过。L3。含工程注册。Shared/{DesktopRefreshScheduler,EmbeddedHelperRunner}.swift 与 cmd/agentdeck/quota.go、internal/quota/{scheduler,sample}.go 及同包实际探测入口的额度准入。以按端查询标记判定真正冲突，保留共享写锁与同次有界等待。T5 负责 MenuBarSurfaceView.swift 和 MenuBarViewModel.swift 接线，本任务只测分流。原生用例由现有托管 CI 验证，不在本机运行。`.github/workflows/ci.yml` 的 `desktop` job 执行 `make test-macos-app`，其 ordinary 阶段运行 AgentDeckSharedTests、AgentDeckAppTests 与 AgentDeckWidgetTests 中未单列阶段的全部用例，本任务的 `ResidentRefreshIntentTests`、`ResidentRefreshActionTests` 与 `ResidentQuotaProjectionTests` 依次在其中。`ResidentReadRoutingTests` 由 routing 阶段逐方法核对。以精确候选提交上该步骤通过为准。该阶段的摘要只列通过和跳过数量，不列类名，因此另行核对三个类已登记到所属目标、不含跳过分支，且跳过数量没有因本任务增加。Go 运行 `scripts/run-go-test.sh -race ./cmd/agentdeck ./internal/quota -run TestResidentQuota`。分别触发架构权限表各入口，再做周期、旧手动、按钮六种排列及重复按钮。同端真实查询分别在 App 内和独立进程阻塞，断言该端释放前已判忙或跳过、释放后不补探，其他端仍可准入。分别让 .claude.json 本地重验、独立 --local-only、Antigravity quota sample、statusline 控制持锁再按按钮，断言未释放时无探测、不判查询忙，释放后原动作对每个合格端恰好一次。加入采样实际探测、等待中转为探测、同时试取、身份变更、取消和超时反例。用 App 目标单测直接调用指针与显式 press 回调、普通 action、键盘和 performClick 分支，以假客户端计数覆盖禁用、未到期、到期、在途、切号和失败。逐端核对授权来源、真实参数、次数、额度来源、菜单栏和 Widget 同周期版本，禁止用最终画面推断调用次数。

### 7. `scan-drain`

依赖 T2-L/C/P、5、6。L3。含工程注册。Shared/EmbeddedHelperRunner.swift 的 App owner 取消与进度处理、internal/scanruntime/resident_test.go。运行 `scripts/run-go-test.sh -race ./internal/scanruntime -run TestResidentDrain` 和 `bash scripts/test-resident-xcode.sh AgentDeckSharedTests/ResidentScanDrainTests`。覆盖独占与 CLI 加入、失联、回执恢复、持续后继下维护取锁、检查点和旧发布拒绝。核心协议不符交回 T2。

### 8. `app-handoff`

依赖 1、6、7。L3。运行 `bash scripts/test-resident-xcode.sh AgentDeckAppTests/ResidentAppDrainTests`。含工程注册。AgentDeckApp/AgentDeckApp.swift、Shared/{DesktopRefreshScheduler,EmbeddedHelperRunner,WidgetSnapshotPublisher}.swift 及 scripts/test-resident.sh lifecycle。运行 `bash scripts/test-resident.sh lifecycle`。验证用户普通退出、模拟 NSRunningApplication.terminate() 和 SIGTERM 均进入 H1 幂等异步排空。核对只读子进程清池先于解锁，App 回收子进程、完成原子发布后才关闭所有权会话并退出。用可控连续时钟验证 stop 后 2 秒请求终止、5 秒仅强杀并回收本次仍存活的只读子进程，H1 起算 25 秒排空预算包含睡眠，超时不提前解锁或退出。隔离实机逐一在未启动、运行、退出中及退出后、崩溃、睡眠唤醒和模拟升级时执行 CLI 读取、扫描、维护。记录 PID 树、锁持有区间、终态、退出时长和实际双端显示，验证关面板、自动开关、保留 CLI、无重放与单写者。模拟电源事件与真实睡眠分列。

实机段待做：代码、脚本和替身自测已通过评审与托管验证，见[评审记录](reviews/app-handoff.md)。隔离实机的 `bash scripts/test-resident.sh lifecycle`（含真实睡眠）按用户决定不在本任务内运行，在装配候选上与 A8 同一次本机隔离身份会话里运行一次，调用方式、运行前提与结果判读见[架构](architecture.md)；结果按其中的通过标准判定，缺失清单多出固定缺失项之外的任何一项都按不通过处理。

### 9. `update-boundary`

依赖 8。L3。含工程注册。AgentDeckAppTests/ResidentHandoffTests.swift 与 scripts/test-resident.sh handoff 验证[进程交接协议](architecture.md#进程交接协议)。运行 `bash scripts/test-resident-xcode.sh AgentDeckAppTests/ResidentHandoffTests` 和 `bash scripts/test-resident.sh handoff`。在隔离安装中从外部请求普通退出，观察宿主实际退出，核对进程树无孤儿、App 与子进程无残留锁。用隔离副本分别模拟原子交换和非原子移包，控制启动、默认选根与重验时点，逐项断言 H4 的结果，确认无双写者。模拟不替代 T6 在装配候选上的 Sparkle 联验。

实机段待做：代码、脚本和替身自测已通过评审，见[评审记录](reviews/update-boundary.md)。隔离实机的 `bash scripts/test-resident.sh handoff` 按用户决定不在本任务内运行，并入装配候选上与 A8、`lifecycle` 同一次本机隔离身份会话，调用方式、运行前提与结果判读见[架构](architecture.md)；结果按其中的通过标准判定。

### 10. `load-comparison`

依赖 1、8、9（脚本串行）。L3。scripts/test-resident.sh compare。运行 `bash scripts/test-resident.sh compare`，按 D4 对照。判定门数值待用户基于任务 1 报告填写，记录决定来源、基线和口径。未填写只报告分布，禁止判达标。A5 升级首扫及就绪/未就绪各零变更、单源变化，逐项记录读量、批次、有效发布、事务、CPU、今日首显与含收尾结算发布的终点，校验历史。A6 固定来源与活跃线程，比较首次和重复贡献、写等待、迁移、空间及增删改，核对重复键、空值、仅遥测、跨端同 ID、未完成、有证据的接管或更正，以及删除、移走不撤回、恢复不重复。基线漂移先重建对照，不沿用旧结论。

实测待做：`compare` 模式与替身自测已通过评审和验证，见[评审记录](reviews/load-comparison.md)。真实对照要等任务 1 的正式测量和用户填写判定门数值，在装配候选上、机器安静的时段运行；在此之前本任务保持未完成。

### 11. `resident-default`

依赖 9、10，D4 数值已由用户确定且对照达标、T2/I3 条件与 A7 达标，H1 普通退出交接稳定。L3。含工程注册。仅 Shared/EmbeddedHelperRunner.swift 切换默认，保留配对失败关闭和隔离对照入口。运行 `bash scripts/test-resident-xcode.sh AgentDeckSharedTests/ResidentReadRoutingTests` 与 `bash scripts/test-resident.sh lifecycle` 核实默认构建。未达标保持原路径并交版本决策。专题收口由主控按批准提案同步稳定契约，装配候选复核 A5–A7、A10 及 A7–A9 权限对照。
