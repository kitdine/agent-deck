---
status: active
topic: auto-update
subject: release-packaging
---

# release-packaging 任务评审

## Round 1 — 2026-12-20

## 📋 auto-update / release-packaging 独立评审

📊 综合评分 6/10

❌ 评审结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 严重问题（必须修复）

- **AU-T5-R1-F1（P1，OPEN）— 缺少整个 `Sparkle.framework` 的发行候选仍能完成打包。** `scripts/package-macos-app.sh:141–152,255–284,295–315` 只在遍历中恰好找到框架时才校验其内部；即使框架目录完全不存在，仍会写更新键、签宿主并打包。独立探针从合成 App 移除整个框架，生产模式返回 0 并生成 ZIP。实际发布链允许这一场景：嵌入复制阶段漏拷框架时，`scripts/build-macos-app.sh:126–150` 明确核对的是 AgentDeckShared 和 Widget，发布作业在打包后直接上传桌面资产（`.github/workflows/release.yml:269–295`）；后置 Cask 安装检查排在上传之后。签名完整性与 plist 读回不能证明应有的框架已嵌入。用户可能先拿到缺失更新器、甚至无法加载动态依赖的桌面包。应在改动 App 或生成产物前显式要求预期的 Sparkle 框架和必需内部组件；更新 CI 合成夹具使其满足同一打包前置条件，并新增整框架缺失必拒绝的用例。依据：[Sparkle 手工嵌套签名](https://sparkle-project.org/documentation/sandboxing/#code-signing)。

### 🟡 改进建议

- **AU-T5-R1-F2（P2，OPEN）— 测试输出目录的符号链接可把测试资产写到发布目录。** `scripts/package-macos-app.sh:115–116,137–139,317–328,382–384` 把 `sparkle-test` 拼到输出参数后，直接按路径创建目录和写文件。维护者复用已配置过输出链接的 `dist` 时，只要该子目录链接解析到发布目录，打包即成功，根目录得到同名 DMG、ZIP 与校验和；独立探针已读取根目录 ZIP 并确认其携带测试值。当前上传按根目录的三个精确文件名取件（`.github/workflows/release.yml:289–295`），干净目录下不会拾取正常的 `sparkle-test/`，但该隔离不成立时取件路径重合。应拒绝作为符号链接的 `sparkle-test`，并验证它的物理位置确为此次输出根目录下的专用子目录，再写任何输出。依据：[POSIX `pwd -P`](https://pubs.opengroup.org/onlinepubs/9799919799/utilities/pwd.html)。
- **AU-T5-R1-F3（P2，OPEN）— 生产公钥的路径固定，文件来源仍可重定向。** `scripts/package-macos-app.sh:34,68–82,133–135` 用 `-f` 检查后直接 `cat`，会跟随文件及上层目录的符号链接。M1a 导入或维护者复用本地密钥文件时，若固定路径误置为指向工作树外共享输入的链接，生产模式会封入该输入，且仍报告生产模式。独立探针在临时仓库确认：未传任何测试变量，生产 feed 保持原样，写入的却是仓库外夹具的值。应以脚本所属的物理仓库根为基准，要求固定路径是仓库内常规文件，拒绝文件链接及把父路径导向仓库外的链接。依据：[POSIX `test` 的符号链接语义](https://pubs.opengroup.org/onlinepubs/9799919799/utilities/test.html)。
- **AU-T5-R1-F4（P2，OPEN）— 同一公钥的两种 Base64 文本没有被识别为同一把公钥。** `scripts/package-macos-app.sh:70–71,82–91,109–113` 仅检查字符和长度，并用文本比较测试键和生产键。维护者复制公钥后，若夹具文本末尾的非规范 Base64 填充位被改动，文本可不同而解码字节完全相同。独立探针使用两个合成字符串，确认 Sparkle 2.11.0 所用的 Foundation 解码器将两者解为相同的 32 字节；候选的文本比较会放行这一输入。应先验证规范编码并用同一读取规则处理两类输入，或比较规范化后的值／解码后的字节，并加入同字节异文本回归。依据：[Sparkle 2.11.0 `SUSignatures.m`](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SUSignatures.m)、[RFC 4648 §3.5](https://www.rfc-editor.org/rfc/rfc4648#section-3.5)。
- **AU-T5-R1-F5（P3，OPEN）— CI 复用的独立测试漏检空键路径变量和部分 Sparkle 签名参数的回归。** `scripts/test-package-macos-app.sh:260–295,350–369` 没有单测为空的 `AGENTDECK_SPARKLE_PUBLIC_KEY_FILE`；保存 entitlement 的断言只区分 Downloader 和 Installer；没有校验签名时间戳。临时副本的独立变异分别把键路径改为仅非空时拒绝、关闭 Developer ID 时间戳、给 Autoupdate 错加 entitlement 保留，整套独立测试均返回 0。现行候选在这些方面的参数正确；旧 CI 夹具能检出全局禁用时间戳，但不含 Sparkle，无法检出仅其嵌套组件的回归。建议补空变量用例，并对每个 Sparkle 签名目标按实参断言保留 entitlement 的范围及两种身份的时间戳。依据：[Sparkle 手工签名参数](https://sparkle-project.org/documentation/sandboxing/#code-signing)。

### 🟢 做得好的地方

- `scripts/package-macos-app.sh:68,182–210,295–315` 的默认 feed 与架构逐字一致。版本核对先执行，两个 plist 字段在任何签名前写入，稳定版和 RC 共用该路径；签名后只读回。两类生产 ZIP 和测试 ZIP 的字段都有独立取件断言。
- 标准路径下，生产模式区分未定义和定义为空；缺文件、空文件、只有空白与常见坏格式在创建输出目录前失败。测试模式须显式启用且成对配置；实际另测的 12 种非白名单写法均拒绝，包括大小写、主机后缀、非常规 IP 表示、百分号编码和首尾空白。M1a 前无生产键时，允许测试模式先行；同一状态下生产模式仍失败，正常目录结构下发布上传也不会收集测试包。
- 有 Sparkle 框架时，helper、XPC、Autoupdate、Updater.app、Sparkle.framework、Widget 和 App 依次签名；只有 Downloader 保留原 entitlement。候选保留 Hardened Runtime、真实身份的 secure timestamp、ad-hoc 的 `--timestamp=none`，以及签名后的深度严格验签。Sparkle 2.11.0 的框架版本是 `B`，候选从 `Versions/Current` 读取相对版本名，拒绝缺失链接和缺失必需组件。上游允许非沙盒宿主不打包可选 XPC 服务；可选 XPC 与整框架缺失是不同情况。
- `scripts/test-macos-distribution.sh:303–317,406–429,510–646` 通过现有失败退出机制直接执行独立测试，并在隔离夹具中继续执行原有的真实 DMG、版本、公证顺序与失败分支检查。根据 `ci.yml:263–265` 及检查脚本静态核对，新增调用在 macOS CI 可解析，原断言没有被替换或放宽。版本核对、公证、staple、DMG、ZIP 与校验和主流程未因本次改动重排。新增 `readlink` 等调用由 macOS 系统提供，无新增外部安装依赖。

### 📝 总结

**对象与方法**　评审者为 T3 Code 的 OpenCode harness，模型 `openai/gpt-6.2-sol`，当前会话默认档位，未单独配置推理强度。独立冷上下文。依据任务 5、M1a、文件交接、架构与需求的发布侧约定，对三个候选脚本、直接调用方和上游文档做静态追踪，执行无网络夹具与定向临时副本探针。上游 Sparkle checkout 的 HEAD 与 `2.11.0` 标签同为 `bef2743ccad93e1c04e70c44cd80252d90d2637f`。作者的变异结果仅作线索。

**被评审状态**　分支 `t3/auto-update-design`，HEAD `afb08939f12d0b28b62128478b1fe11e1fe2c493`。起止 `git diff HEAD -- scripts/package-macos-app.sh scripts/test-package-macos-app.sh scripts/test-macos-distribution.sh | git hash-object --stdin` 均为 `bd0d43a75b7f51731db24273c69b28eb86fefc6b`。候选为上述三个文件；生产公钥未创建，节点 B 未提前改动。并行任务的其他工作树改动不计入候选。未发现除既定缺公钥／节点 B 接线顺序外，新增的现有调用方断点。

**验证结果**

- 对三个脚本逐一运行 `bash -n`（5.3.20）和 `/bin/bash -n`（3.2.57），均通过。`git diff --check HEAD --` 限上述三文件，无输出，退出 0。
- `bash scripts/test-package-macos-app.sh` 与 `/bin/bash scripts/test-package-macos-app.sh` 各运行一次，均退出 0、输出 32 条 `ok` 和 `macOS app packaging: PASS`。使用临时 HOME、系统 PATH、合成 helper、替身 codesign／公证／stapler／spctl／hdiutil；`ditto` 仅处理夹具目录和 ZIP。
- Python 3.14 调度临时副本，以 `/bin/bash` 执行额外护栏探针：12 种 URL 输入和空键路径变量如期拒绝；更换工作目录仍使用固定生产 feed 和夹具仓库公钥。缺整个框架、链接测试输出目录、链接生产公钥文件三项均复现错误的成功结果。
- 临时 HOME 中用 `/usr/bin/osascript -l JavaScript` 调用 Foundation：两个不同 Base64 文本解为相同的 32 字节合成值，退出 0。结果通过重新编码比较确认。
- `/bin/bash` 在临时副本运行四项独立变异：空键路径仅检查非空、真实身份改用无时间戳、Autoupdate 增加 entitlement 保留，均未被独立套件检出；去掉 Hardened Runtime 被检出，退出 1。作者的 M19 在正常写入路径上存活是预期，但不是行为等价：独立探针令替身 `plutil` 报写入成功却未写入字段，当前读回拒绝且无 ZIP；只删读回的临时副本则生成缺键 ZIP。它是可独立断言的失败保护，不是现行主路径缺陷。
- `ruby scripts/check-release-workflow.rb .github/workflows/release.yml` 与 `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml` 均为纯静态 YAML 校验，退出 0。

**未覆盖范围**　未运行真实 Homebrew、Xcode 构建、真实签名、公证、安装、更新和完整 CI 分发。CI 适配结论来自代码与夹具路径追踪；替身只能证明实参、顺序、输出位置和封装内容，不能证明真实签名、公证或 Gatekeeper 通过。评审检查 53/54 项完成；真实端到端分发观察（VERIFY-9）依范围留待 CI／装配验收。

## Round 2 — 2026-12-20

## 📋 auto-update / release-packaging 独立复评

📊 综合评分 9/10

✅ 评审结论

Verdict: PASS
Completion gate: NOT_VERIFIED

### 🔁 上轮发现处置

| 编号 | 级别 | 处置 | 依据 |
| --- | --- | --- | --- |
| `AU-T5-R1-F1` | P1 | CLOSED | `scripts/package-macos-app.sh:144–174` 新增 `resolve_sparkle_version_dir`，在创建输出目录、写 plist、生成补全与任何签名之前，对生产与测试两种模式统一要求 `Sparkle.framework` 目录、`Versions/Current` 符号链接（仅接受 `^[A-Za-z0-9]+$` 版本名）及 `Versions/<ver>/` 下的 `Sparkle` 动态库、`Autoupdate`、`Updater.app/Contents/MacOS/Updater` 齐全。经核对 Sparkle 2.11.0 官方二进制框架布局（`Sparkle.xcframework/macos-arm64_x86_64/Sparkle.framework`，标签 `2.11.0` 提交 `bef2743ccad93e1c04e70c44cd80252d90d2637f`），必需清单与官方 `Versions/Current -> B` 布局一致，且不把非沙盒宿主可选的 `XPCServices/` 当成必需。10 项独立探针（生产与测试缺整框架、单缺三个组件、缺 `Versions/Current`、`Versions/Current` 指向不存在版本 `C`、路径穿越 `../B`、普通目录替代链接）全部以退出码 1 拒绝，且未创建输出目录、未写 `SUFeedURL`/`SUPublicEDKey`、未生成补全、未调用任何签名或打包工具；推迟校验时机或仅限生产模式校验的两项变异均被独立测试以 `FAIL:` 击杀。 |
| `AU-T5-R1-F2` | P2 | 按主控裁定关闭，不修 | 主控裁定 `sparkle-test` 输出目录预置符号链接不属真实缺陷，不修；不计入未关闭项。 |
| `AU-T5-R1-F3` | P2 | 按主控裁定关闭，不修 | 主控裁定生产公钥路径预置符号链接不属真实缺陷，不修；不计入未关闭项。 |
| `AU-T5-R1-F4` | P2 | 按主控裁定关闭，不修 | 主控裁定手工修改非规范 Base64 公钥文本不属真实缺陷，不修；不计入未关闭项。 |
| `AU-T5-R1-F5` | P3 | CLOSED | `scripts/test-package-macos-app.sh:349–351,403–405` 补齐生产模式与测试模式的空 `AGENTDECK_SPARKLE_PUBLIC_KEY_FILE=` 用例；`codesign` 替身（`scripts/test-package-macos-app.sh:108–112`）以制表符按参数边界记录每次调用，`assert_signing`（`scripts/test-package-macos-app.sh:268–307`）逐目标校验无 `--deep`、硬化的 `--options runtime`、精确时间戳（Developer ID 为 `--timestamp`，ad-hoc 为 `--timestamp=none`）以及 `--preserve-metadata=entitlements` 仅出现在 `*/XPCServices/Downloader.xpc`。独立重做上轮 3 项存活变异（键路径改仅非空拒绝、真实身份关时间戳、给 `Autoupdate` 错加 entitlement 保留）及新增的仅对 `Updater.app` 去 hardened runtime 与 ad-hoc 误加 `--timestamp` 变异，全部以精确 `FAIL:` 断言退出 1。 |

### 🔴 新发现

无（本轮未发现值得修复的新缺陷）。

### 🟢 做得好的地方

- **签名后读回保护与可测性**：`scripts/package-macos-app.sh:295–299` 在签名并深度严格验签后只读回核对 `SUFeedURL` 与 `SUPublicEDKey`。独立探针令替身 `plutil` 分别静默丢弃两键写入时，均在签名后被读回拒绝且未产出 ZIP；删除读回检查的变异被 `scripts/test-package-macos-app.sh:467–474` 以 `FAIL: silent SUFeedURL write was accepted` 击杀。
- **既有契约与护栏无回归**：默认生产地址逐字匹配 `https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml`；两键仍在所有签名前写入且签名后 `Info.plist` 哈希不变；生产模式拒绝任意测试变量（含空值）；测试模式成对要求、12 种非白名单 URL 绕过写法（大小写、主机后缀、简写/十六进制/十进制 IP、IPv4 映射 IPv6、百分号编码、首尾空白、超长端口、查询拼接）全部拒绝；签名顺序保持 helper → Sparkle 内部组件（`Downloader.xpc` 保留 entitlements、`Installer.xpc`、`Autoupdate`、`Updater.app`）→ `Sparkle.framework` → Widget → App 且零 `--deep`；版本校验、公证、staple、DMG、ZIP 与校验和主流程未被重排；兼容 macOS 自带 `/bin/bash` 3.2.57。
- **CI 夹具可行且不削弱原有检查**：`scripts/test-macos-distribution.sh:305–378` 先复用 `test-package-macos-app.sh`，并在隔离的 `packaging_root` 中放入随机 32 字节 Base64 测试公钥，使 CI 在 M1a 提交生产公钥前后均可执行生产路径打包断言。`make_bundle` 沿用脚本原有的 `cc`（GitHub `macos-26` runner 在 `.github/workflows/ci.yml:225–235` 与 `.github/workflows/release-preflight.yml:175–183` 中显式切换至 Xcode 26，无需 Xcode/CLT 之外的工具），以 `cc -dynamiclib -install_name @rpath/Sparkle.framework/Versions/B/Sparkle` 产出真实 Mach-O 动态库，并复用刚编译的 Mach-O 可执行文件构造 `Autoupdate` 与 `Updater.app/Contents/MacOS/Updater`，按 Sparkle 2.11.0 布局补齐 `Versions/Current -> B`、顶层符号链接及隔离的 `com.kitdine.agentdeck.disttest.sparkle*` plist。在隔离临时目录中对完全一致的合成布局运行真实 `/usr/bin/codesign`（ad-hoc，`--options runtime --generate-entitlement-der --timestamp=none`），打包与 `codesign --verify --deep --strict --verbose=4` 均退出 0；另对官方 Sparkle 2.11.0 `Sparkle.framework` 副本（含 `Downloader.xpc`、`Installer.xpc`）运行同样真实签名与深度严格验签亦退出 0。`unregister_fixture_bundles` 使用 `find -depth -type d`，可正确先注销嵌套 `Updater.app` 并跳过顶层符号链接。原有 Cask 渲染、Homebrew 加载、构建号不匹配拒绝、替身公证/staple/DMG/ZIP 顺序、失败封闭分支、tap PR 与 `release-verify` 可达性检查均未削弱。
- **调用方与范围干净**：核对 `Makefile`、`.github/workflows/ci.yml`、`.github/workflows/release.yml`、`.github/workflows/release-preflight.yml`、`scripts/build-macos-app.sh` 与 `scripts/cask_real_brew_fixture.py`（不调用 `package-macos-app.sh`），未引入除既定 M1a 缺公钥／任务 6 节点 B 接线顺序之外的调用方断点；候选范围严格限于三个目标脚本。

### 📝 评审方法、实际运行命令与被评审状态

**评审者与方法**　独立冷上下文只读复评，运行模型 `Gemini 4 Neon`（高档位 / High），Antigravity harness（T3 Code）。依据 `docs/topics/auto-update/tasks.md`（任务 5 与 M1a）、`architecture.md`（打包与签名、发布侧）、`requirements.md`（发布侧）、`.agent-instructions/review-records.md`、第 1 轮评审记录 `docs/topics/auto-update/reviews/release-packaging.md`、Sparkle 2.11.0 官方源码检出与二进制 `Sparkle.xcframework` 及官方手工签名文档，对三个候选脚本做逐行静态审查、真实 `/usr/bin/codesign` 无 DMG 隔离验证，以及临时目录副本探针与 9 项定向变异检验。未触碰工作树内并行任务的其他未提交改动（`apps/`、`scripts/test-render-appcast.sh`）。

**被评审状态**
- 分支：`t3/auto-update-design`
- HEAD：`afb08939f12d0b28b62128478b1fe11e1fe2c493`
- 候选文件：`scripts/package-macos-app.sh`（修改）、`scripts/test-package-macos-app.sh`（新增）、`scripts/test-macos-distribution.sh`（修改）
- 开始候选指纹：`49e1bec46eba51c621eacd01e1b7fd0e3bf22998`
- 结束候选指纹：`49e1bec46eba51c621eacd01e1b7fd0e3bf22998`（`git diff HEAD -- scripts/package-macos-app.sh scripts/test-package-macos-app.sh scripts/test-macos-distribution.sh | git hash-object --stdin`，起止一致）

**实际运行的命令与结果**
- `git diff --check -- scripts/package-macos-app.sh scripts/test-package-macos-app.sh scripts/test-macos-distribution.sh`：起止各一次，无输出，退出 0。
- `bash -n`（GNU bash 5.3.20）与 `/bin/bash -n`（GNU bash 3.2.57）检查全部 3 个脚本：6 次均退出 0。
- `bash scripts/test-package-macos-app.sh` 与 `/bin/bash scripts/test-package-macos-app.sh`：各运行一次，均输出 40 条 `ok` 与 `macOS app packaging: PASS`，退出 0。
- `ruby scripts/check-release-workflow.rb .github/workflows/release.yml`、`ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`、`bash scripts/test-release-preflight.sh`：均退出 0。
- 隔离临时目录真实 `/usr/bin/codesign` 探针（替身 `hdiutil`/`spctl`，不建 DMG、不触碰 Homebrew 或 LaunchServices）：
  - 复现 `scripts/test-macos-distribution.sh` `make_bundle` 合成布局运行 `package-macos-app.sh` 与 `codesign --verify --deep --strict --verbose=4`：退出 0。
  - 复制官方 Sparkle 2.11.0 `Sparkle.framework`（含 `Downloader.xpc`、`Installer.xpc`）运行 `package-macos-app.sh` 与 `codesign --verify --deep --strict --verbose=4`：退出 0。
- Python 3.14 独立探针（临时 HOME、系统 PATH、`/bin/bash`）：10 项 `AU-T5-R1-F1` 缺失/坏链接探针全部退出 1 且零副作用；12 种绕过 URL 全部退出 1 且无输出目录；替身 `plutil` 分别丢弃 `SUFeedURL` 与 `SUPublicEDKey` 均在签名后被读回拒绝（退出 1、无 ZIP）。
- Python 3.14 定向变异验证（独立临时副本、`/bin/bash -n` 预检、运行 `test-package-macos-app.sh`）：9/9 变异全部以精确 `FAIL:` 断言击杀（退出 1）——
  1. `R1-M1` 生产键路径改为仅非空拒绝 → `FAIL: production with an empty test key path was accepted`
  2. `R1-M2` 真实身份改 `--timestamp=none` → `FAIL: production stable agentdeck timestamp (expected  --timestamp, got  --timestamp=none)`
  3. `R1-M3` 给 `Autoupdate` 误加 entitlement 保留 → `FAIL: production stable Autoupdate preserve-metadata (expected , got  --preserve-metadata=entitlements)`
  4. `R2-M4` 删除签名后 plist 读回 → `FAIL: silent SUFeedURL write was accepted`
  5. `R2-M5` 推迟 Sparkle 校验至建目录与写 plist 后 → `FAIL: production without Sparkle.framework created ... before refusing`
  6. `R2-M6` Sparkle 校验改为仅生产模式执行 → `FAIL: test mode without Sparkle.framework was accepted`
  7. `R2-M7` 仅对 `Updater.app` 去掉 `--options runtime` → `FAIL: production stable Updater.app hardened runtime (expected runtime, got )`
  8. `R2-M8` 先签 `Sparkle.framework` 再签其内部组件 → `FAIL: production stable signing order is not inside-out`
  9. `R2-M9` ad-hoc 签名改用 `--timestamp` → `FAIL: production RC agentdeck timestamp (expected  --timestamp=none, got  --timestamp)`

**未覆盖范围与已知边界**　按安全与验证预算约束，本机未运行 `scripts/test-macos-distribution.sh`、Homebrew、Xcode 构建、真实 Developer ID 签名/公证或安装启动。`scripts/test-macos-distribution.sh` 的合成夹具省略可选的 `XPCServices/`，因此该脚本在 CI 中的真实 ad-hoc 签名段不覆盖 XPC 的 `--preserve-metadata=entitlements`（该路径由 `test-package-macos-app.sh` 替身测试与本轮官方 Sparkle 2.11.0 副本真实签名探针覆盖，完整端到端分发留待 PR CI 与发布预检）。
