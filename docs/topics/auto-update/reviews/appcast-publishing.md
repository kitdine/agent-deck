---
status: active
topic: auto-update
subject: appcast-publishing
---

# appcast-publishing 任务评审

## Round 1 — 2026-12-20

## 📋 auto-update / appcast-publishing 节点 A 独立评审

📊 综合评分 10/10

✅ 评审结论

Verdict: PASS
Completion gate: NOT_VERIFIED

### 🔴 严重问题（必须修复）

无。

### 🟡 改进建议

无。P0–P3 均无未关闭发现。

### 🟢 做得好的地方

- **构建号推导准确且规避 Bash 陷阱**（`scripts/macos-build-number.sh:10–41`）：严格匹配 `vX.Y.Z` 与 `vX.Y.Z-rc.N`，禁止前导零（无八进制解释风险）与非标准后缀；`major == 0` 使用算术公式 `minor * 10000 + patch * 100 + suffix`，`major > 0` 使用 `printf -v build '%s%02d%02d%02d'` 拼接，在 `0 <= minor, patch <= 99` 且 `1 <= suffix <= 99` 的约束下与 `X·1000000 + Y·10000 + Z·100 + suffix` 数学等价，并在 `LC_ALL=C` 下拦截超出 Sparkle 有符号 64 位整数上限的构建号。实测 `v0.0.0-rc.1` 至 `v10.0.5-rc.8` 共 13 组标签（含 `8`/`9` 数字位与主版本大于 0 的单位数次版本/补丁位）全部与公式一致且严格递增。
- **私钥与供应链边界严密**（`scripts/render-appcast.sh:15–23,116–127`，`packaging/sparkle/sparkle-tools.sha256:1`）：无论通过 `curl -qfsSL --proto '=https' --proto-redir '=https'` 下载还是通过 `AGENTDECK_SPARKLE_TOOLS_ARCHIVE` 复用本地包，均先复制到私有临时目录并按 `packaging/sparkle/sparkle-tools.sha256` 执行 `shasum -a 256 -c` 校验，通过后才用 `tar -xf` 仅提取 `./bin/generate_appcast`。独立核对 GitHub Releases API 与全新下载的 `Sparkle-2.11.0.tar.xz`（16,349,972 字节），SHA-256 均为 `34940e60a4f8a0b1c3bcbb8a6ecc15a0708b55d0b667e9a3bfc732df354bb89e`。私钥全程仅经 stdin 交给 `--ed-key-file -`（并在仅有暂存输入的空工作目录 `$archive_dir` 中执行，避免当前目录存在名为 `-` 的文件劫持 stdin），未进入命令行参数、环境变量、临时文件或标准输出/错误日志（`generate_appcast` 输出重定向至 `/dev/null 2>&1`）；同时隔离 `HOME`、`CFFIXED_USER_HOME` 与 `TMPDIR`，不触碰用户缓存或钥匙串。
- **XML 校验稳健且输出原子化**（`scripts/render-appcast.sh:25–72,92–114,129–139`）：显式传入 `--embed-release-notes` 与 `--maximum-deltas 0`，拒绝 RC 标签、非回环 URL 覆盖与 `SURequireSignedFeed = true` 的归档。`validate_appcast` 使用系统 Ruby 的 REXML 与命名空间感知 XPath 解析，拒绝 DOCTYPE，不受属性顺序、空白或命名空间前缀变化影响；使用 `description.texts.map(&:value).join` 合并文本与分段 CDATA（实测发布说明含 CRLF 与 `]]>` 时 Sparkle 拆分为相邻 CDATA 段仍准确匹配）。校验逐项确认单 `<item>`、零 `<sparkle:releaseNotesLink>`、`sparkle:version` 同时等于标签推导构建号与 ZIP 内 `CFBundleVersion`、`sparkle:shortVersionString`、`sparkle:minimumSystemVersion`、`description[@sparkle:format="markdown"]` 非空且包含发布说明正文、单 `<enclosure>` 的精确 `url`、`length` 等于 ZIP 实际字节数及非空 `sparkle:edSignature`。仅在校验全部通过后才在 `$out_dir` 内以 `mktemp` + `chmod 644` + `mv -f` 原子写入 `appcast.xml`，校验或生成失败时绝不创建或覆盖目标文件，EXIT trap 负责清理临时目录与未落盘暂存文件。
- **macOS 原生可移植性与测试强度高**（`scripts/test-render-appcast.sh:1–236`）：全部三份脚本在 macOS 原生 `/bin/bash`（GNU bash 3.2.57）与系统自带工具链（`ruby 2.6.10`、`plutil`、`unzip`、`stat`、`shasum`、`curl`、`tar`、`xmllint`、`xcrun swiftc`、`codesign`、`ditto`）下完整通过，未引入仓库发布脚本此前未用的外部运行时依赖。测试在 `set +x` 与 `umask 077` 隔离临时目录中以 CryptoKit 当场生成临时 Ed25519 密钥（零钥匙串访问），完整覆盖任务 6 节点 A 要求的三组用例：构建号推导与越界/畸形标签拒绝、合成 ZIP 与生产/回环前缀成功生成并以 `xmllint` 与 `sign_update --verify` 交叉验证字段与真实签名、以及各类拒绝路径（含不传 `--embed-release-notes` 实测上游确实产出外链再由校验拒绝、修改后仍可解包的 XZ 归档验出摘要失败、公钥不匹配、缺密钥、版本/构建号/最低系统/字节数/外链/多 item/多 enclosure 不符）。

### 📝 总结

**对象与方法**　评审者为 T3 Code 的 Antigravity harness，模型 Gemini Neon（High），独立冷上下文只读评审（未修改仓库中任何产品代码、脚本、测试、文档或 `apps/`）。依据 `docs/topics/auto-update/tasks.md` 第 6 节节点 A 与「顺序与文件交接」、`docs/topics/auto-update/architecture.md`「打包与签名」「发布侧」、`docs/topics/auto-update/requirements.md` 以及 `scripts/` 既有脚本约定，审查候选全部四个新增文件，核对官方 Sparkle 2.11.0 摘要，并在 macOS 原生系统工具环境与隔离临时副本上执行定向验证、边缘探针与独立变异测试。

**被评审状态与范围**　分支 `t3/auto-update-design`，HEAD `636eac8f`。开工与结束时 `git diff HEAD -- scripts packaging | git hash-object --stdin` 均为 `43dd2cca149a80fe01b429b0ff5dfddea077edbd`。候选仅包含节点 A 规定的四个新增文件（`scripts/macos-build-number.sh` 41 行、`scripts/render-appcast.sh` 145 行、`scripts/test-render-appcast.sh` 236 行、`packaging/sparkle/sparkle-tools.sha256` 1 行），未提前改动节点 B（`.github/workflows/` 或校验脚本）或任务 5 的内容。

**实际运行的命令与结果**

- `/bin/bash -n scripts/macos-build-number.sh`、`/bin/bash -n scripts/render-appcast.sh`、`/bin/bash -n scripts/test-render-appcast.sh`：均退出 0（macOS 自带 Bash 3.2.57）。
- `git diff --check -- scripts packaging` 与 `bash scripts/check-whitespace.sh scripts/macos-build-number.sh scripts/render-appcast.sh scripts/test-render-appcast.sh packaging/sparkle/sparkle-tools.sha256`：均退出 0。
- `curl -qfsSL https://api.github.com/repos/sparkle-project/Sparkle/releases/tags/2.11.0` 解析 `Sparkle-2.11.0.tar.xz` 元数据：大小 `16349972`，摘要 `sha256:34940e60a4f8a0b1c3bcbb8a6ecc15a0708b55d0b667e9a3bfc732df354bb89e`，与 `packaging/sparkle/sparkle-tools.sha256` 一致。
- `PATH=/usr/bin:/bin:/usr/sbin:/sbin /bin/bash scripts/test-render-appcast.sh`：退出 0（53s）；在纯 macOS 原生工具链与 Bash 3.2.57 下完成官方发布包下载校验、全部构建号测试、单 item 生产与回环 appcast 生成、`sign_update --verify` 验签及全部拒绝路径断言。
- 独立边缘探针（在自建 `/tmp` 隔离目录中运行，退出即删）：
  - `/usr/bin/ruby` REXML 解析探针与 `/bin/bash`（3.2.57）正则/空键探针：验证命名空间别名、CDATA、`http://[::1]:8080/updates/`、`http://localhost/`、尾随换行标签拒绝，以及 `Info.plist` 不含 `SURequireSignedFeed` 键时在 `set -e` 下正常通过。
  - `render-appcast.sh` 真实输入探针（使用已校验的本地 Sparkle 发布包副本）：管道输入私钥（带/不带尾随换行）均成功；无 `SURequireSignedFeed` 键且发布说明含 CRLF 与 `]]>` 时成功生成并校验通过；ZIP 缺失或置空 `SUPublicEDKey` 均因缺少 `sparkle:edSignature` 被拒绝（退出 1）；仅含空白的发布说明被拒绝（退出 1）；输出目录已有 `appcast.xml` 时失败不覆盖原文件且不残留临时文件。
  - `macos-build-number.sh` 13 组公式核对（含 `v0.0.0-rc.1`、`v0.0.0`、`v0.8.9`、`v0.11.0-rc.1`、`v0.11.0`、`v0.11.2`、`v0.12.0-rc.1`、`v0.99.99`、`v1.0.0-rc.1`、`v1.0.0`、`v1.0.2`、`v1.8.9`、`v10.0.5-rc.8`）：全部精确命中公式值。
- 独立隔离副本变异（仅改动 `/tmp` 临时副本中的单点，不触碰工作树）：
  - 将 `render-appcast.sh` 提前到 `validate_appcast` 之前写 `out_dir/appcast.xml`：被 `test-render-appcast.sh` 检出（退出 1，`FAIL: an invalid feed reached the output directory`）。
  - 其余三项（`macos-build-number.sh:33` 去掉 `major > 0` 的次版本/补丁补零、`validate_appcast` 去掉 `!body.empty?` 与 `signature.strip` 空白判定）在现行单测下退出 0；对应产品代码本身已通过上述直接实测确认行为正确，且均超出节点 A 规定的测试必选集合，不构成阻碍通过的缺陷（其中 `v1.0.0` 类单数位 `major > 0` 用例可在后续维护测试时顺带补充）。

**未覆盖范围**　节点 B 工作流接入（`.github/workflows/release.yml`、`release-preflight.yml` 及对应工作流检查与分发测试）、任务 5 生产公钥与签名打包、真实 Developer ID 签名公证以及任务 8 实机替换验收不在本轮评审范围。

**Task checkpoint**　节点 A 对应 HEAD `636eac8f` 与指纹 `43dd2cca149a80fe01b429b0ff5dfddea077edbd` 独立评审通过；完成门禁为 `NOT_VERIFIED`，待主控按节点/任务证据规则统一核验。

## Round 2 — 2026-12-20

## 📋 auto-update / appcast-publishing 节点 B 独立评审

📊 综合评分 8/10

✅ 评审结论

Verdict: FAIL
Completion gate: NOT_VERIFIED

工作流本身的逻辑与设计一致，没有发现会在真实发布中造成错误发布状态或泄露私钥的产品缺陷。不通过的原因有两类：一是 `render-appcast.sh` 的测试套件没有接入任何 CI 入口；二是守护工作流的检查脚本与测试在几处只断言片段是否存在，不检查片段的位置与取值。下列变异在临时副本上能同时通过两个 Ruby 检查与 shell 行为测试。

### 🔴 严重问题（必须修复）

**AU-T6B-R1-F1（P2）`scripts/test-render-appcast.sh` 没有任何 CI 入口执行**

- 位置：`scripts/test-render-appcast.sh` 全文；`Makefile:189–191`（`check-release-distribution` 只跑 `test-release-distribution.sh` 与 `test-release-preflight.sh`）；`.github/workflows/ci.yml`、`.github/workflows/release-preflight.yml:53` 均不引用它。
- 核实方法：在 `Makefile`、`.github/`、`scripts/` 中检索 `test-render-appcast`，除脚本本身外零命中。
- 触发场景：今后有人修改 `render-appcast.sh` 的校验，例如放宽 `edSignature` 判空、去掉外链检查、改动 `--verify` 的退出条件。
- 为什么是问题：拒绝路径只有这份测试覆盖，包括公钥与私钥不匹配时不产出签名、外链 `releaseNotesLink`、版本或长度不符、空白签名，以及本轮新增的 `--verify` 错钥拒绝。预检里的演练只跑成功路径，回归一旦放过无签名或错误的 appcast，任何 CI 都抓不到。本轮还给这份测试新增了用例，它们同样不会在 CI 中运行。
- 建议修法：在预检已有的发布工具链入口里运行它。可以由 `scripts/test-release-distribution.sh` 调用，从而不改 `Makefile`；也可以经维护者同意加入 `check-release-distribution`。这份测试需要下载 Sparkle 发布包和 `xcrun swiftc`，预检的 macOS 作业两者都具备。

### 🟡 改进建议

**AU-T6B-R1-F2（P3）发布构建号「来自标签」只做了存在性检查，没有取值断言**

- 位置：`scripts/check-release-preflight-workflows.rb:194–197`；`scripts/test-release-distribution.sh:488–503`（`require-m1a.sh` 只跑 fork 与缺公钥两条失败路径）。
- 触发场景（变异 R5）：在 `release.yml` 的 `Resolve the desktop build number…` 步骤中，推导之后、写输出之前插入 `macos_build_number=$GITHUB_RUN_NUMBER`。检查脚本只要求推导行与输出行存在，行为测试从不跑成功路径，所以这个变异两者都放过。
- 为什么是问题：tasks.md 节点 B 的 L3 明确要求 `test-release-distribution.sh` 覆盖「构建号来自标签而非预检序号」，而构建号一旦错误会直接改变 Sparkle 的版本比较结果。
- 建议修法：在已有的 `require-m1a.sh` 夹具里增加成功用例：设 `GITHUB_REPOSITORY=kitdine/agent-deck`，放夹具公钥，再设 `GITHUB_RUN_NUMBER=7`，断言 `v1.2.3`、`v0.11.2`、`v0.11.0-rc.1` 写出的 `macos_build_number` 等于推导值。也可以改为整段钉住该步骤的 run 文本。

**AU-T6B-R1-F3（P3）stable appcast 步骤与上传顺序可被等价写法绕过**

- 位置：`scripts/check-release-workflow.rb:145–154`（只检查 `Upload desktop assets` 步骤内的上传）与 `190–215`（appcast 步骤只按行匹配 `SPARKLE_ED_PRIVATE_KEY|sparkle_key`）；对应工作流 `.github/workflows/release.yml:419–467`。
- 触发场景：
  - 变异 R1：在 `Generate or verify the stable appcast` 的 `set +x` 后加一行 `set -a`。此后 `sparkle_key=$SPARKLE_ED_PRIVATE_KEY` 会被自动导出，`release-notes-from-tag.sh`、`render-appcast.sh` 以及其中的 `curl`、`git` 等子进程都会在环境里拿到私钥。
  - 变异 R3：在同一步骤生成之后加 `gh release upload "$RELEASE_TAG" dist/appcast.xml`。appcast 会先于 DMG 和 ZIP 发布，随后的上传步骤因资产已存在而失败，留下「appcast 已在、ZIP 缺失」的已发布状态。

  这两个变异都能同时通过 `check-release-workflow.rb`、`check-release-preflight-workflows.rb` 和 `test-release-distribution.sh` 的行为段。
- 为什么是问题：设计要求 secret 只经 stdin，且 appcast 最后上传；架构也把这两条交给检查脚本守护。现在的检查只拦得住作者预设的写法。
- 建议修法：
  - 全文件统计 `gh release upload`，应恰好两处且都在 `Upload desktop assets` 步骤里，并拒绝 `gh release delete-asset`。
  - 对 appcast 步骤，参照预检检查脚本的 `require_run` 整段比对 run 文本；或者至少拒绝 `set -a`、`allexport`、`export`、`declare -x` 和 `env `。

**AU-T6B-R1-F4（P3）预检临时钥匙串的恢复只检查片段存在，不检查 trap 的位置与子 shell 边界**

- 位置：`scripts/check-release-preflight-workflows.rb:106–116`；对应工作流 `.github/workflows/release-preflight.yml:225–256`。
- 触发场景：
  - 变异 P1：把 `trap restore_preflight_keychains EXIT` 挪到三次 `generate_keys` 之后。此时只有成功才恢复，生成失败会留下被改过的默认钥匙串和搜索列表。
  - 变异 P2：把 `( … )` 改成 `{ … }`。钥匙串切换会持续到整个打包过程；EXIT trap 也会覆盖外层的 `rm -rf "$scratch"`，测试私钥文件不再被清理。

  两个变异都能通过检查脚本，`test-release-preflight.sh` 也没有覆盖这段的行为测试。作者只做过「把恢复命令换成 `true`」这一种变异。
- 为什么是问题：评审要求专门探测「去掉钥匙串恢复」，而恢复是否在失败路径执行，取决于 trap 的位置和子 shell 边界。
- 建议修法：整段钉住这个子 shell 块的文本。或者断言以下顺序：`create-keychain` → `trap restore_preflight_keychains EXIT` → `unlock`/`list-keychains -s "$keychain"`/`default-keychain -s "$keychain"` → `generate_keys`，并且整块位于以 `(` 开头、`)` 结尾的行之间。

### 🟢 做得好的地方

- **latest 判定**（`.github/workflows/release.yml:96–129`）用 `gh api --paginate --slurp` 取全部分页，`flatten(1)` 拼接方式正确。判定排除 draft、prerelease 和未发布的 release，按整数三元组比较，并显式传入 `--latest=true|false`；RC 仍走 `--prerelease`，固定传 `--latest=false`。行为测试用两页夹具覆盖了以下情形：`v1.11.0`→true，`v1.9.9`、`v1.10.0`→false，`v70.1.0-rc.2`→false，以及已推送标签无 release 时为 true。字符串比较变异 R2（保留 `Integer(part, 10)` 但追加 `.to_s`）会被行为测试抓住。
- **M1a 与 fork 的失败点**（`release.yml:68–80`）位于 `gh release create`（`:121`）之前，也在 `release-artifact-verify` 之前。检查脚本断言了步骤顺序，变异 R7（把该步骤挪到发布之后）会被拦下。
- **桌面资产清点**（`release.yml:229–275`）：分页列出资产，按精确名匹配，RC 出现 appcast 即停止；部分存在时列出已有与缺失的资产后停止。全文件没有 `--clobber`，上传按 DMG/ZIP/校验和、最后 appcast 的顺序进行。appcast 在任何上传之前生成并通过校验，所以缺 secret 或签名失败时不会传出任何桌面资产。变异 R4（清点时删除旧资产后强制上传）会被行为测试抓住。
- **生产值核对**（`release.yml:380–418`）没有 `if`，稳定版与 RC 都执行。它读取的成品 App 路径与 `Makefile` 的 `MACOS_APP` 一致，并且 `package-macos-app.sh:240–241` 正是在该 bundle 上原地写入更新键。ZIP 内 plist 也会核对；测试变量只要存在就拒绝。变异 R6（`&&` 改 `||`）会被行为测试抓住。
- **私钥处理**（`release.yml:419–448`）：secret 只出现在一个步骤的 `env` 中。脚本先判空并报出明确的 M1b 错误，再转存为 shell 变量、`unset` 环境变量，然后经内建 `printf` 管道送入 stdin，不进命令行，也不写文件。`render-appcast.sh` 在仅含暂存输入的空目录中调用 `--ed-key-file -`，工具输出全部丢弃。secret 为空串或未配置时都会在上传前失败；fork 在 release 作业就会失败。
- **`render-appcast.sh` 增量**：`--verify` 复用同一个 `validate_appcast`，逐字段核对单 item、构建号、短版本、最低系统、内嵌描述非空、精确 URL、长度和非空签名，再以 `sign_update --verify --ed-key-file -` 校验签名。它只读不写，不会覆盖 appcast.xml。生成路径的原子写入保持不变。回环前缀经 `appcast_download_prefix` 统一校验，RC 只允许在回环前缀下生成。
- **`test-render-appcast.sh` 增量**：新增主版本大于 0 的补零用例、空或空白发布说明（且不创建、不改动已有 appcast）、空白签名，并把 PATH 限定为系统路径。节点 A 评审记录的三项存活变异在本轮全部变红，见下文。
- **预检测试模式**（`release-preflight.yml:198–270`）：测试公钥与回环 feed 只在打包命令前缀中成对注入，产物在 `dist/sparkle-test/`，随后对候选 ZIP 依次演练生成与 `--verify`。desktop 作业的步骤列表被检查脚本整表钉住，evidence 上传路径也精确比对，测试产物没有任何上传途径。evidence 与 desktop 两处构建号都改由 `macos-build-number.sh "v$app_version"` 推导，清单字段与格式不变，`release-preflight-manifest.rb` 与 `verify-release-artifacts.sh` 未改。
- **临时钥匙串判断**：对照 Sparkle 2.11.0 `generate_keys/main.swift`，它只接受 `--account`、`-p`、`-x`、`-f`；查询使用 `kSecClassGenericPassword`/`kSecAttrService "https://sparkle-project.org"`，没有 `kSecUseKeychain`；默认模式必然 `SecItemAdd` 到默认钥匙串，`-x` 只导出已存储的条目。所以按设计原文「在临时钥匙串用 `generate_keys` 生成」去做，切换默认钥匙串与搜索列表是唯一途径。恢复逻辑在子 shell 的 EXIT trap 中，`set -e` 中途退出时会执行；本机探针确认子 shell 收到 TERM、INT、HUP 时 trap 都会执行，只有 SIGKILL 例外。托管 runner 用完即弃，该作业之后没有其他步骤，生产 Developer ID 签名在 `release.yml` 的另一台 runner 上，预检只做 ad-hoc 签名，因此不受影响。不碰钥匙串的替代方案是用 CryptoKit 生成 Ed25519 种子与公钥，`test-render-appcast.sh` 已经这样做；但那需要先改设计文本，不作为本轮发现。

### 🧪 只能等 CI 或真实发布验证的风险点

1. 托管 macOS runner 上存在用户默认钥匙串（`release-preflight.yml:236` 的 `-f` 前提）；`security create-keychain`、`unlock`、`default-keychain -s` 在无交互会话下可行；`generate_keys` 写入、`-p`、`-x` 三次访问不弹授权框。
2. `generate_keys -p` 的输出恰好是一行 base64 公钥，能通过 `package-macos-app.sh` 的 `^[A-Za-z0-9+/]{43}=$` 校验。
3. runner 上的 `gh` 支持 `api --paginate --slurp` 与 `release create --latest=<bool>`；GitHub 对 `make_latest=false`、prerelease 的实际 Latest 标记行为。
4. `/releases` 与 `/releases/{id}/assets` 的真实分页，以及上传中断后残留的未完成资产是否出现在资产列表中。
5. 真实 Developer ID 签名、公证与 staple 之后，DerivedData 中的 App 与 ZIP 内 plist 仍保留写入的生产值；`plutil -extract` 对真实公钥的读回结果与 `$(cat public-ed-key.txt)` 逐字相等。
6. 真实 `release-notes-from-tag.sh` 正文经 `generate_appcast --embed-release-notes` 内嵌后，能通过包含性校验。
7. 同标签重跑：`gh release download` 下载已有资产后，`sign_update --verify` 用生产私钥派生的公钥验证生产签名。
8. 首次稳定版如果在 M1b 之前发布，CLI release 已经创建并成为 latest，desktop 作业才在上传前失败，期间 latest 没有 appcast。这属于设计已知窗口，但要靠维护者在 M1b 就绪后再推标签。
9. 并行发布两个正式版时的 latest 竞态，按设计由维护者人工纠正。
10. 预检从 GitHub 下载 Sparkle 发布包并校验摘要的网络路径。

### 📝 总结

**对象与方法**　评审者为 Claude Code（T3 子代理），模型 Claude Opus 5.5（`claude-opus-5-5`），推理档位由 harness 设定、未单独指定。独立冷上下文、只读评审，未修改工作树，也未读取 `apps/` 下的另一任务候选。依据 tasks.md 第 6 节节点 B 与 M1a/M1b，architecture.md「打包与签名」「发布侧」，project-rules 的 Allowed connectivity，以及 review-records 与 cask-auto-updates Round 1 的写法。逐行审查 8 个文件的差异及其调用方：`package-macos-app.sh` 的写键位置与公钥读法、`release-preflight-manifest.rb verify` 的输出、`Makefile` 与三个工作流的入口。经 web-fetch 子代理读取 Sparkle 2.11.0 的 `generate_keys/main.swift` 与 `sign_update/main.swift` 原文；所有变异与探针都在会话临时目录的副本上进行。

**被评审状态**　分支 `t3/auto-update-design`，HEAD `8ed26d625c3306b1c3156da6c6eb46a9eff3a377`。开始与结束时 `git diff HEAD -- .github scripts Makefile | git hash-object --stdin` 均为 `cc7a0fe2e49e57ba407e291a3c872b5ca0168a97`，候选恰为 8 个文件（+867/−75）。`Makefile`、`ci.yml`、`verify-release-artifacts.sh`、`release-preflight-manifest.rb` 都没有改动。

**无生产公钥时的三条路径**

- 预检：测试模式只在生产公钥文件存在时才做相等比较（`package-macos-app.sh` 的 `-f` 判断），desktop 作业的 run 文本不引用 `public-ed-key.txt`，检查脚本对此有 `reject_text`。
- CI：`ci.yml` 只跑 `check-macos-distribution`，其中 `test-macos-distribution.sh:316` 与 `test-package-macos-app.sh:81–89` 都在临时副本里放夹具公钥；候选新增的测试同样用夹具。
- release：缺公钥会在 `release.yml:76` 失败，位置在 `gh release create`（`:121`）之前，也在 CLI 归档校验之前，不会创建 release。

三条均核实成立。

**实际运行的命令与结果**

- `bash -n` 与 `/bin/bash -n`（检查 `render-appcast.sh`、`test-render-appcast.sh`、`test-release-preflight.sh`、`test-release-distribution.sh`）、`ruby -c` 与 `/usr/bin/ruby -c`（检查两个 Ruby 检查脚本）、Ruby `YAML.safe_load` 载入 `release.yml`、`release-preflight.yml`、`ci.yml`，以及 `git diff --check -- .github scripts Makefile`：全部通过。
- `ruby scripts/check-release-workflow.rb .github/workflows/release.yml`：退出 0。
- `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`：退出 0。
- `bash scripts/test-release-preflight.sh`：退出 0，用时 23 秒，15 项契约变异全部被拒。
- `bash scripts/test-release-distribution.sh`：先读过全文，确认只使用本地裸仓库、gh 替身和临时目录，不动 Homebrew、不联网、不签名、不登记 App、不碰钥匙串。退出 0，用时 3 分 30 秒，行为段四组与 19 项工作流变异全部通过。
- `bash scripts/test-render-appcast.sh`：退出 0，用时 80 秒（下载并校验 Sparkle 2.11.0 发布包）。
- `bash scripts/test-package-macos-app.sh`：退出 0，用时 36 秒。
- 节点 A 三项存活变异在临时副本上复跑 `test-render-appcast.sh`：
  - `macos-build-number.sh:33` 去掉补零：变红，`v1.0.0-rc.1 build number (expected 1000001, got 10001)`。
  - 去掉 `!body.empty?`：变红，`blank.md release notes for a fresh appcast was accepted`。
  - 签名判空去掉 `strip`：变红，`whitespace-only enclosure signature was accepted`。
- 自行设计的工作流变异：每个都先跑两个检查脚本，存活者再在独立副本上跑 `test-release-distribution.sh` 的行为段，基线副本通过。
  - R1 `set -a` 导出私钥：全部存活（F3）。
  - R2 latest 改为字符串比较：被行为测试拦下。
  - R3 生成步骤内提前上传 appcast：全部存活（F3）。
  - R4 清点时删除旧资产后强制上传：被行为测试拦下（partial 用例）。
  - R5 构建号被 `GITHUB_RUN_NUMBER` 覆盖：全部存活（F2）。
  - R6 生产值核对改为 `||`：被行为测试拦下。
  - R7 M1a 步骤挪到发布之后：被检查脚本拦下。
  - R8 reuse 模式跳过 ZIP 生产值核对：全部存活。设计只要求上传前核对，reuse 模式的这项核对是额外保护，因此不列为发现。
  - P1 trap 挪到生成之后：存活（F4）。
  - P2 去掉子 shell：存活（F4）。
  - P4 把测试产物复制进 `dist/`：存活但无害，desktop 作业没有上传步骤，步骤表也被钉住。
  - P3（预检 desktop 新增上传步骤）：锚点不匹配，未运行；该写法会被既有的步骤表整表比对拒绝。
- bash 信号探针：子 shell 内设 EXIT trap 后分别发送 TERM、INT、HUP，trap 均执行。

**未覆盖范围**　没有在本机执行任何 `security` 或 `generate_keys` 命令，没有触发工作流或用 `gh` 改动远端，没有运行 `make check-macos-distribution`、`test-macos-distribution.sh` 或 `test-cask-real-brew.sh`。真实签名、公证、上传、分页与 Latest 标记均待 CI 与真实发布验证，见上方风险清单。

**Task checkpoint**　节点 B 在上述 HEAD 与指纹下评审不通过，需要修复 F1–F4 后复评；完成门禁 `NOT_VERIFIED`。

## Round 3 — 2026-12-20

## 📋 auto-update / appcast-publishing 节点 B 独立复评

**综合评分：7/10**

Verdict: FAIL
Completion gate: NOT_VERIFIED

上一轮五个存活变异全部被拒绝，原候选的两道 Ruby 检查和三套脚本测试均通过。构建号和上传约束仍有可复现的检查缺口：可跳过发布前置步骤或重建出错误的 RC 构建号；继承的 shell 可以在 ZIP 上传失败后继续上传 appcast。另有预检演练可被条件跳过、无害工作流改动误报两项问题。以下发现针对检查与回归防护，不代表未变异的工作流已发生错误发布。

### 对象与方法

- **评审者：** chatgpt，OpenCode / T3 Code，`openai/gpt-6.2-sol`；独立冷上下文、只读复评，未再委派。
- **候选：** 分支 `t3/auto-update-design`，HEAD `8ed26d625c3306b1c3156da6c6eb46a9eff3a377`。开始和结束各执行一次 `git diff HEAD -- .github scripts Makefile | git hash-object --stdin`，均为 `af773dd6b2caa56b1b7487fdd6e6c66cfba5cc15`。评审范围为 `.github/workflows/release.yml`、`.github/workflows/release-preflight.yml`、`Makefile`、`scripts/check-release-workflow.rb`、`scripts/check-release-preflight-workflows.rb`、`scripts/render-appcast.sh`、`scripts/test-release-distribution.sh`、`scripts/test-release-preflight.sh`、`scripts/test-render-appcast.sh`。并行任务的改动不计入候选。
- **依据：** `docs/topics/auto-update/tasks.md:73–99`、`docs/topics/auto-update/architecture.md:99–125`、`docs/topics/auto-update/requirements.md:52,96`、`.agent-instructions/project-rules.md:451–474`，以及 `docs/topics/auto-update/reviews/appcast-publishing.md` Round 2。核对正式版、旧线补丁、RC、预检、首次发布和资产复用路径；同 SHA 预检、构建号、上传顺序、失败前停止、测试凭据隔离分别核对。
- **方法：** 审查候选差异和调用链；在 `mktemp` 创建的副本中逐项修改已解析的 YAML 对象并重新序列化，另对 Makefile 依赖和纯注释使用定点修改。独立检查器探针使用 `/usr/bin/ruby -ryaml -ropen3` 并运行两个 Ruby 检查器；行为探针使用 `/bin/bash`、本地命令替身及合成数据。临时目录随探针退出清理。
- **实现取舍：** 继续使用 Ruby 标准 YAML 库、仓库现有发布夹具和针对项目契约的断言。通用 [actionlint 检查](https://github.com/rhysd/actionlint/blob/main/docs/checks.md)可补充 YAML、表达式、常量条件和 shell 语法诊断，不能代替本项目对 DMG/ZIP/appcast 顺序、RC 构建号或本地测试入口的断言。GitHub Actions 语义及补充参考均于本轮核对。

### 逐项复核上一轮发现

| 上一轮发现 | 状态 | 证据 |
|---|---|---|
| AU-T6B-R1-F1 · appcast 测试未接入 CI | **已关闭** | `.github/workflows/ci.yml:263–265` 在 macOS 的 `desktop` 作业执行 `make check-macos-distribution`；`Makefile:193–209` 将 `check-macos-appcast` 作为前置目标，执行 `bash scripts/test-render-appcast.sh`。`Makefile:212` 与 `.github/workflows/release-preflight.yml:52–53` 也构成技术预检入口。读取 YAML 和 Makefile 的独立探针得 `reachable=true`；直接运行脚本退出 `0`。删除依赖时 `reachable=false`，两个 Ruby 检查器仍退出 `0`；它们不检查 Makefile 接线。按原发现的当前候选接线要求关闭。 |
| AU-T6B-R1-F2 · 构建号可被覆盖 | **未完全关闭** | 原 R5 在解析步骤中重赋值，独立 Ruby 检查退出 `0/1`，被 `scripts/check-release-preflight-workflows.rb:254–277` 拒绝。`test-release-distribution.sh:504–518` 用 `GITHUB_RUN_NUMBER=7` 实际验证三个标签得到 `1020399`、`110299`、`110001`。`:294–302` 也拒绝直接改写消费步骤。不过追加同作业的第二次构建仍使两个检查器均退出 `0`；替身记录最终 `APP_BUILD_NUMBER=7`。见 AU-T6B-R2-F2。 |
| AU-T6B-R1-F3 · 私钥作用域和 appcast 上传顺序 | **未完全关闭** | 原 R1 和 R3 均在独立探针退出 `1/0`。`scripts/check-release-workflow.rb:40–56,176–203,239–274` 拒绝额外 `env`、`export`、`set -a`、提前上传。`.github/workflows/release.yml:419–448,452–467` 默认路径先签名和核对、再传归档、最后传 appcast。但检查未约束继承的 shell；归档上传失败仍可触发后续上传。见 AU-T6B-R2-F1。 |
| AU-T6B-R1-F4 · 预检钥匙串清理 | **已关闭** | `.github/workflows/release-preflight.yml:215–217,225–258` 保留外层临时目录清理；子 shell 在首次钥匙串变更前注册内层清理并传播失败。`scripts/check-release-preflight-workflows.rb:118–172` 校验完整前缀和子 shell 边界。原 P1、P2 及嵌套子 shell、未调用的 trap 注册函数均遭拒。抽取候选子 shell 并将钥匙串、密码生成及 Sparkle 工具调用全部替换为本地替身后，正常/创建失败/生成失败/恢复失败分别退出 `0/41/42/1`；四次均尝试恢复默认项和搜索列表、删除夹具钥匙串并清理临时目录，仅正常情形继续下一步。 |

### 新发现

**AU-T6B-R2-F1（P2）继承的 shell 可以让归档上传失败后继续上传 appcast**

- **证据：** `scripts/check-release-workflow.rb:276–287` 对受保护步骤拒绝 `shell` 和 `continue-on-error`，但没有校验工作流或 `desktop` 作业继承的 `defaults.run.shell`。把 `desktop` 作业的默认 shell 改为 `bash {0}`，两个检查器退出 `0/0`。对 `.github/workflows/release.yml:452–467` 的原样 `run` 使用本地 `gh` 替身，令归档上传返回 `41`：平台默认的 `/bin/bash -e` 退出 `41`，仅记录 `archives-failed`；对应自定义模板的 `/bin/bash` 则退出 `0`，记录 `archives-failed,appcast-recorded`。资产 API、ZIP 和 appcast 无需伪造为异常数据；普通的归档上传失败即可触发这一回归。参见 `architecture.md:114–122` 的资产顺序和恢复约束。
- **建议：** 在上传入口明确传播归档上传失败，并要求受保护发布步骤的有效 shell 保留预期的失败传播。沿用现有 `gh` 替身，在第一个上传失败时断言无 appcast 请求、步骤非零退出。[GitHub Actions 作业 shell 继承和模板](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_iddefaultsrun-shell)。

**AU-T6B-R2-F2（P2）正式发布的构建号与 M1a 只核对步骤文本，未约束步骤执行和最终消费**

- **证据：** `scripts/check-release-preflight-workflows.rb:254–277,294–302` 校验输出引用、名义顺序和两个 `run` 块，未检查构建号/M1a 步骤的 `if` 或 `continue-on-error`，也未约束桌面作业中后续构建。分别给解析步骤加 `if: false` 或 `continue-on-error: true`，给桌面构建加 `if: false`，或者在正常桌面构建后、签名前追加一次按运行序号构建，两个检查器均退出 `0/0`。这与直接改写 job 输出引用不同，后者实际被拒绝。前两项会让 `.github/workflows/release.yml:68–80` 的 M1a 失败失去阻止 `:96–129` 创建 Release 的效果；空构建号至桌面作业时已经太晚。
- **影响：** `.github/workflows/release.yml:292–354` 的第二次构建即使产物仍是正确标签，也可覆盖成错误的 `CFBundleVersion`。替身执行证明只给步骤环境赋 `APP_BUILD_NUMBER=7` 不会改写显式参数（仍是 `110001`）；第二次构建则使最后一次实参变成 `7`。`Makefile:86–94` 将其传给构建脚本；`scripts/package-macos-app.sh:218–227` 只要求正整数及 App/Widget 相等，RC 又跳过 `.github/workflows/release.yml:419–420` 的 appcast 校验，因此 RC 分发路径没有后续标签一致性检查。稳定版有 `scripts/render-appcast.sh:40–47,135–138,180–181` 拦截，可能在 Release 已创建后才失败。
- **建议：** 钉住 M1a/构建号生产步骤必跑且失败即停、桌面构建只在上传模式执行一次的约束，并在稳定版与 RC 共同的成品校验或打包入口验证实际 `CFBundleVersion` 与标签推导值。用现有壳层夹具加入跳过、忽略失败和额外构建的反例。[GitHub Actions 步骤条件](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstepsif)。

**AU-T6B-R2-F3（P3）预检可成功生成证据而未执行 appcast 演练**

- **证据：** `scripts/check-release-preflight-workflows.rb:174–201` 在隔离打包和 appcast 校验尾段按片段、匹配行与相对顺序断言。把 `.github/workflows/release-preflight.yml:269–272` 的两次调用置于一个默认不满足的可选条件中，仍保留全部断言目标；检查器与临时副本的 `bash scripts/test-release-preflight.sh` 均退出 `0`。使用当前配置的营销版本 `0.6.0` 模拟工作流尾段，同一组替身得到原版 `0 / package,render,verify`，变异版 `0 / package`。现有行为测试在 `scripts/test-release-preflight.sh:187–203` 截取到临时钥匙串之前，未覆盖该尾段。预检成功证据会少掉 `tasks.md:91` 要求的候选 ZIP 演练。
- **建议：** 将尾段的演练绑定到必跑步骤或明确的独立调用，并用无钥匙串的 `make`/渲染替身断言打包成功必达 `render` 和 `--verify`、任一步失败则这次演练失败。[GitHub Actions `run` 的执行语义](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstepsrun)。

**AU-T6B-R2-F4（P3）检查器把无害 YAML 注释与等价表达式判成契约错误**

- **证据：** `scripts/check-release-preflight-workflows.rb:203` 在解析后的 YAML 之外读取文件全文。只在预检文件顶部添加说明该生产凭据不在预检范围的 YAML 注释，预检检查器退出 `1`，诊断 `preflight credential boundary must not contain "SPARKLE_ED_PRIVATE_KEY"`；YAML 对象和执行路径完全相同。`scripts/check-release-workflow.rb:239–240` 也把语义等价、显式加 `${{ }}` 的 `if` 当成变化，实测退出 `1`。仅重排 appcast `env` 键或重新序列化 YAML，两检查器均退出 `0`。加在钉住的 `run` 块里的安全说明注释也被拒绝，这属于命令块白名单的维护成本。
- **建议：** 对预检 YAML 中的实际凭据引用检查已解析的字段；对 `if` 先去掉可选表达式外壳再比较。关键命令块仍可保留严格校验，不需要为接受注释扩展成 Bash 解释器。[YAML 注释语义](https://yaml.org/spec/1.2.2/#3233-comments)、[GitHub Actions 步骤条件](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstepsif)。

### 变异结果

表中 `R/P` 为发布 Ruby 检查器／预检 Ruby 检查器的退出码，`1` 表示相应校验拒绝。变异均在副本，检查器未运行其中的发布或钥匙串命令。

| 变异 | 预期 | 实际 |
|---|---|---|
| 原 R1：签名步骤加入 `set -a` | 拒绝 | `1/0`，stdin 签名命令块 |
| 原 R3：生成步骤提前上传 appcast | 拒绝 | `1/0`，仅桌面上传步骤可上传资产 |
| 原 R5：解析步骤内用 `GITHUB_RUN_NUMBER` 重赋值 | 拒绝 | `0/1`，发布构建号/M1a 命令块 |
| 原 P1：trap 移到三次生成之后 | 拒绝 | `0/1`，恢复 trap 的安装顺序 |
| 原 P2：用花括号替换钥匙串子 shell | 拒绝 | `0/1`，子 shell 边界 |
| 签名变量 `export`；其他步骤用别名 `env`；作业级 `env` 引用 | 拒绝 | 各 `1/0` |
| appcast 在上传步骤中移到 ZIP 之前 | 拒绝 | `1/0` |
| trap 放进更内层子 shell；只定义注册函数未调用 | 拒绝 | 各 `0/1` |
| 签名或生产值核对步骤 `if: false`；上传步骤 `continue-on-error: true` | 拒绝 | 各 `1/0` |
| 预检桌面候选 `continue-on-error: true`；预检桌面作业自定义不含 `-e` 的 shell | 拒绝 | 各 `0/1` |
| 正式发布桌面作业自定义不含 `-e` 的 shell | 拒绝 | `0/0`；归档失败后仍记录 appcast 上传 |
| 发布构建号/M1a 步骤 `if: false` 或 `continue-on-error: true`；桌面构建 `if: false` | 拒绝 | 各 `0/0` |
| 直接把 release 作业输出改接 `github.run_number` | 拒绝 | `0/1` |
| 同作业第二次构建以运行序号覆盖产物 | 拒绝 | `0/0`；替身最后记录 `APP_BUILD_NUMBER=7` |
| 预检误将 RC 的公开发布排除规则用到演练 | 拒绝 | `0/0` |
| 预检把渲染和核对置于未启用的可选条件 | 拒绝 | `0/0`；预检脚本测试也退出 `0`，替身只记录 `package` |
| 跳过同 SHA 核对；跳过预检证据的结果汇总或清单步骤 | 拒绝 | 各 `0/0`；既有旁路未另立项。跳过清单仍会在实际上传的必需清单检查或发布核对中失败 |
| 移除 `check-macos-appcast` 前置边 | 可达性验证应失败 | `0/0`；独立静态探针得到 `reachable=false`。未运行 Makefile 目标 |
| YAML 重排、`env` 重排 | 接受 | 各 `0/0` |
| 注释、等价表达式 | 接受 | 预检纯 YAML 注释 `0/1`；发布显式表达式外壳或命令块注释 `1/0`；钥匙串命令块注释 `0/1` |
| 节点 A：去掉补零、去掉正文非空条件、去掉签名空白剔除 | 脚本测试拒绝 | 三份临时副本的 `test-render-appcast.sh` 均退出 `1`；分别报 `expected 1000001, got 10001`、`blank.md release notes for a fresh appcast was accepted`、`whitespace-only enclosure signature was accepted` |

### 实际命令与候选路径核对

- `ruby scripts/check-release-workflow.rb .github/workflows/release.yml` 和 `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml`：均退出 `0`。
- `GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 bash scripts/test-release-distribution.sh`：退出 `0`，27 个带预期诊断的独立变异夹具均被拒；行为段证实分页/整数版本比较、已推标签不参与、RC 排除、初次上传顺序、完整/部分/不一致资产处理、构建号、M1a/M1b 判空及成品 plist 校验。
- `bash scripts/test-release-preflight.sh`：退出 `0`，22 个带预期诊断的独立变异夹具均被拒，另有原有的 shell 条件及清单断言；用三个标签证实清单与传给 Make 的构建号一致。27 与 22 是诊断指向式用例数，未将其他 shell 断言计入。
- `bash scripts/test-render-appcast.sh`：退出 `0`，固定 Sparkle 工具摘要正确，合成 ZIP 实际生成并独立验签，覆盖正式 URL、RC 回环、空白说明、原 XML 不变、外链、多 item/多 enclosure、错误签名及字段拒绝。
- `git diff --check HEAD -- .github scripts Makefile`、`/usr/bin/ruby -c` 两个检查器、`/bin/bash -n` 四个候选 shell 脚本：均退出 `0`。
- 两个 Ruby 检查器均用 `YAML.safe_load` 选 jobs、steps、顺序、`env`、`if`、输出与条件字段，属于结构化 YAML 检查；`require_run`、顺序匹配、尾段片段与少量文件全文判断仍是字符串约束。`run` 本身没有 Bash 结构解析，不能把文本命中视同执行。基线同时核对了上传与复用分支、同 SHA 的预检证据、生产与测试输入分离。生产公钥和生产私钥 secret 未配置、RC 不发布公开 appcast、latest 短暂无 feed 及并行竞态均按已定前提处理。

### 只能等 CI 或真实发布验证

1. 托管 macOS runner 默认钥匙串、搜索列表、临时钥匙串创建与恢复，Sparkle `generate_keys` 三次调用在非交互会话中的行为。
2. 实际 GH CLI/API 的 release 与资产分页、Latest 标记、上传失败后的资产状态和同标签仅重跑 `desktop` 的下载/复用表现。
3. Developer ID 签名、公证、staple、真实网络上的资产上传及成品 plist 核对。
4. 两条 CI 接线在 GitHub 托管 runner 上的完整运行、真实签名后的 appcast/ZIP 核验、客户端隔离替换验收。

上述受限操作和完整 Makefile 分发入口均未在本机运行；所有本地行为实验限于临时副本、Sparkle 测试夹具或本地替身。工作树和项目记录未写入。

## Round 4 — 2026-12-20

## 📋 auto-update / appcast-publishing 节点 B 独立复评（第 3 轮）

**综合评分：9/10**

Round 3 的四项发现全部关闭。原候选的两个 Ruby 检查器与三套脚本测试均退出 `0`。本轮在临时副本里独立重放了 54 个检查器变异和 4 组行为替身实验：上一轮存活的 F1–F4 变异全部按预期处理；稳定版、RC、复用已有 ZIP 三条正常路径用 `/bin/bash`（3.2，不带继承的 `-e`）执行工作流原文，都没有误拒，也没有因 `set -u` 或 `pipefail` 在正常路径失败。本轮无新发现。

### 评审者与对象

- **评审者：** Claude（Claude Code / T3 Code），模型 `claude-opus-5-5`；独立冷上下文，只读复评，未再委派；未修改工作树，未写 Beads 或 CEv1。
- **对象：** 分支 `t3/auto-update-design`，HEAD `4a957d35`，未提交改动限于 `.github/workflows/release.yml`、`.github/workflows/release-preflight.yml`、`Makefile`、`scripts/check-release-workflow.rb`、`scripts/check-release-preflight-workflows.rb`、`scripts/render-appcast.sh`、`scripts/test-release-distribution.sh`、`scripts/test-release-preflight.sh`、`scripts/test-render-appcast.sh`。评审期间主控在 `apps/` 下的并行改动不计入候选。
- **候选指纹：** `git diff HEAD -- .github scripts Makefile | git hash-object --stdin` 开始和结束各执行一次，均为 `e2627591295c03b3307dcf52d2550a54c621aae8`，与派发值一致。
- **依据：** `docs/topics/auto-update/tasks.md:73–99`、`docs/topics/auto-update/architecture.md:56–70,99–125`，以及 `docs/topics/auto-update/reviews/appcast-publishing.md` Round 2、Round 3。按主控已定范围：只判四项旧发现是否关闭、未变异工作流与脚本的实际行为是否正确。假设性改写变体、生产公钥与 `SPARKLE_ED_PRIVATE_KEY` 未就绪、RC 不发公开 appcast 都不计为发现。

### 方法

1. 通读候选差异、两个检查器全文，以及 `scripts/package-macos-app.sh`（ZIP 由 `ditto -c -k --keepParent` 生成，Sparkle 键原地写入 DerivedData 中的 App）、`scripts/build-macos-app.sh`（App 与 Widget 同取 `AGENTDECK_PROJECT_VERSION`）、`scripts/macos-build-number.sh`、`scripts/release-preflight-manifest.rb`。
2. 原样运行两个检查器和三套脚本测试，并对候选做 `git diff --check`、`/usr/bin/ruby -c`、`/bin/bash -n` 检查。
3. 把工作流和检查器复制到 `mktemp` 建的临时目录，用 `/usr/bin/ruby` 改写已解析的 YAML（少数情形在文件顶部插入注释）后重新序列化，再跑两个检查器（变异表见下）。
4. 行为实验：用 YAML 解析出上传、生产值核对、签名打包、预检尾段这几个 `run` 原文，换上本地 `gh`、`make`、`render-appcast.sh` 替身，以 `/bin/bash` 执行（不带 `-e`）。ZIP 用本机 `ditto -c -k --keepParent` 按发布布局生成。未调用钥匙串、签名、公证、xcodebuild 或 Sparkle `generate_keys`。临时目录结束时已删除。

### 上一轮发现逐项复核

| 发现 | 状态 | 证据 |
|---|---|---|
| AU-T6B-R2-F1（P2）继承 shell 下归档上传失败仍上传 appcast | **已关闭** | `.github/workflows/release.yml:489–500` 上传步骤首行显式 `set -euo pipefail`，签名（`:358`）、生产值核对（`:399`）、appcast（`:458–459`）、资产清点、复用校验、桌面构建同样如此。`scripts/check-release-workflow.rb:44–49,311–318` 对整条链要求 `run` 以 `set -euo pipefail` 开头，拒绝步骤级 `shell`、`continue-on-error`，以及 workflow、`release`、`desktop` 三处的 `defaults.run.shell`；`:217–229` 钉住上传命令块。独立变异：三处默认 shell 改为 `bash {0}`，检查结果均为 `1/0`；上传等 7 个步骤删去 `set -euo pipefail`、加 `shell: bash {0}` 或加 `continue-on-error`，共 21 个变异全部被拒。行为：以 `/bin/bash` 执行上传原文，归档上传返回 `41` 时步骤退出 `41`，只有 1 次请求，没有 appcast 请求；缺少 CLI 校验和导致 `mv` 失败时退出 `1`，0 次请求；正常稳定版 2 次请求（ZIP 组在前、appcast 在后），RC 只有 1 次请求。对照组：删去 `set -euo pipefail` 的修复前形态在同样条件下退出 `0` 且请求了 appcast，复现了原缺陷。仓库用例 `scripts/test-release-distribution.sh:494` 以 `/bin/bash` 断言同一点。 |
| AU-T6B-R2-F2（P2）构建号/M1a 步骤可跳过；第二次构建可改写 RC 构建号 | **已关闭** | `scripts/check-release-preflight-workflows.rb:277–278` 拒绝构建号/M1a 步骤带 `if`、`continue-on-error` 或 `shell`；`:273–276` 要求它位于预检门禁之后、发布之前；`:292–293` 钉住命令块；`:310–323` 要求桌面构建只能带 `steps.inventory.outputs.mode == 'upload'` 条件，且不得忽略失败。独立变异：`if: false`、`if: ${{ false }}`、`continue-on-error`、`shell`、删除 `set -euo`、移到发布之后，均为 `0/1`；桌面构建 `if: false`、`if: always()`、`continue-on-error` 均为 `1/1`；生产值核对步骤加 `if`、签名步骤删去构建号循环、删去 ZIP 内 Widget 核对，均为 `1/0`。成品核对：`.github/workflows/release.yml:360–368` 在 `make package-macos-app` 之前核对 App 与 Widget 的 `CFBundleVersion`，`:413–450` 在上传前核对最终 ZIP 里的两份 plist，复用路径也走这一段。行为：对 `v1.2.3`、`v1.2.3-rc.1`、`v0.11.0`、`v0.11.0-rc.2` 把构建号设为 `7`，签名步骤退出 `1`，`make` 调用 0 次；复用的 ZIP 里 Widget 构建号为 `7` 时，生产值核对退出 `1`，诊断列出现有资产并给出删除重跑指引。按主控裁定，「追加第二次构建」由成品核对覆盖；检查器对追加构建步骤返回 `0/0`，属已接受现状。 |
| AU-T6B-R2-F3（P3）预检可不执行 appcast 渲染与验签即报成功 | **已关闭** | `scripts/check-release-preflight-workflows.rb:198–217` 要求预检桌面步骤去掉已核对前缀后的尾段与批准文本完全相等，渲染与 `--verify` 是无条件的直线命令；`:43–53,91` 禁止该作业及其步骤使用 `if`、`continue-on-error`、`shell`、`defaults`。独立变异：渲染/验签放进可选 `if`、删去 `--verify`、渲染后加 `|| true`、步骤级 `if`、`continue-on-error`、作业级默认 shell、删去 `set -euo`，均为 `0/1`。行为：提取尾段并加上步骤原有的前两行开关，用替身执行：成功时调用顺序为 `package,render,verify`，退出 `0`；打包失败退出 `40`，没有渲染；渲染失败退出 `41`，没有验签；验签失败退出 `41`。仓库用例 `scripts/test-release-preflight.sh:240,316–325` 对 `v0.11.2` 与 `v0.11.2-rc.1` 做同样断言并通过。 |
| AU-T6B-R2-F4（P3）无害 YAML 注释与 `${{ }}` 外壳被误判 | **已关闭** | `scripts/check-release-preflight-workflows.rb:32–41,85–90` 改为只扫描 workflow、作业、步骤三层解析后的 `env`、`with`、`run`；两个检查器的 `condition`（`check-release-workflow.rb:40–42`、`check-release-preflight-workflows.rb:28–30`）比较前先去掉可选的 `${{ }}` 外壳。独立变异：预检或发布文件顶部加入写有 `SPARKLE_ED_PRIVATE_KEY` 的注释、桌面各步骤 `if` 加 `${{ }}` 外壳、外壳内带多余空格、去掉桌面作业的外壳、重排 appcast `env` 键、整体重新序列化，均为 `0/0`；把生产私钥放进预检某个步骤的 `with`、桌面作业 `env` 或 workflow `env`，均为 `0/1`，负向约束仍在。仓库用例 `scripts/test-release-preflight.sh:191`、`scripts/test-release-distribution.sh:776–780` 覆盖这两种情形。 |

### 新发现

无。

### 变异重放表

`R/P` 为发布检查器／预检检查器的退出码，`1` 表示拒绝。全部在临时副本中进行。

| 变异 | 预期 | 实际 |
|---|---|---|
| 原样；整体重新序列化 | 接受 | `0/0`；`0/0` |
| workflow／`release`／`desktop` 设 `defaults.run.shell: bash {0}` | 拒绝 | 各 `1/0` |
| 上传、appcast、签名、生产值核对、资产清点、复用校验各删 `set -euo pipefail`、加 `shell`、加 `continue-on-error`（18 例） | 拒绝 | 各 `1/0` |
| 桌面构建删 `set -euo`、加 `shell`、加 `continue-on-error` | 拒绝 | 各 `1/1` |
| 上传在 `set -euo pipefail` 后追加 `set +e` | 拒绝 | `1/0` |
| 构建号/M1a 步骤 `if: false`、`if: ${{ false }}`、`continue-on-error`、`shell`、删 `set -euo`、移到发布之后 | 拒绝 | 各 `0/1` |
| 桌面构建 `if: false`、`if: always()`、`continue-on-error` | 拒绝 | 各 `1/1` |
| 生产值核对加 `if`；签名删构建号循环；删 ZIP 内 Widget 核对 | 拒绝 | 各 `1/0` |
| 签名前追加按运行序号的重建步骤 | 按裁定由成品核对覆盖 | `0/0`；行为上签名步骤以 `1` 拒绝，未调用打包 |
| 预检渲染/验签放进可选 `if`；删 `--verify`；渲染后 `|| true` | 拒绝 | 各 `0/1` |
| 预检桌面步骤 `if`、`continue-on-error`；作业默认 shell；删 `set -euo` | 拒绝 | 各 `0/1` |
| 预检／发布文件顶部注释写有私钥名 | 接受 | 各 `0/0` |
| 桌面 `if` 加 `${{ }}` 外壳；外壳内多余空格；去掉作业外壳；重排 appcast `env` | 接受 | 各 `0/0` |
| 私钥放进预检步骤 `with`、桌面作业 `env`、workflow `env` | 拒绝 | 各 `0/1` |

### 正常路径行为核对

- **检查器与测试：** `ruby scripts/check-release-workflow.rb .github/workflows/release.yml` 与 `ruby scripts/check-release-preflight-workflows.rb .github/workflows/release-preflight.yml .github/workflows/release.yml` 均退出 `0`。`GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 bash scripts/test-release-distribution.sh` 退出 `0`，共 47 行 `ok`，其中 36 行为指向诊断的拒绝用例。`bash scripts/test-release-preflight.sh` 退出 `0`，共 41 行 `ok`，其中 31 行为拒绝用例。`bash scripts/test-render-appcast.sh` 退出 `0`，共 40 行 `ok`：使用固定 Sparkle 2.11.0 摘要，`--verify` 两次输出 `Verified Sparkle ZIP signature.`，覆盖错误验签钥、公开 RC 拒绝、RC 回环渲染与验签、空白发布说明不改动已有 appcast。`git diff --check`、`/usr/bin/ruby -c`、`/bin/bash -n` 均通过。
- **签名前构建号核对：** 对上述四个标签，按标签推导值构建 App 与 Widget 后，签名步骤退出 `0`，`make package-macos-app` 恰好调用 1 次。生产构建中两者同取 `AGENTDECK_PROJECT_VERSION`，即传入的 `APP_BUILD_NUMBER`，`scripts/package-macos-app.sh:218–227` 只原地写 Sparkle 键、不改构建号，正常发布不会被误拒。
- **最终 ZIP 核对：** 用 `ditto -c -k --keepParent` 生成与发布相同的布局（条目以 `AgentDeck.app/` 开头）。上传模式与复用模式（ZIP 在 `$RUNNER_TEMP/published-desktop`，无本地 App）下，生产值核对对四个标签都退出 `0`。
- **`set -euo pipefail` 回归：** 上述实验都用 macOS 自带的 bash 3.2 执行。生产值核对里的 `EXISTING`、`MISSING` 在上传模式下是已定义的空值，`${VAR+set}` 写法在 `-u` 下安全；发布步骤用 `${prerelease_flag[@]+…}` 防空数组；资产清点用 `${existing[*]:-}`。仓库用例与本轮实验都没有发现正常路径因未定义变量或管道失败。
- **预检与正式路径的差别符合设计：** 预检使用测试模式、回环 feed 与下载前缀、一次性钥匙串中生成的临时密钥，产物放在 `dist/sparkle-test`，不上传，ad-hoc 签名，不公证。正式路径使用仓库公钥、生产 feed，私钥只经 stdin 交给 appcast 步骤，RC 不生成 appcast，稳定版复用时用 `--verify` 重新验签。构建号两边都由 `macos-build-number.sh` 推导；预检清单记录的是候选的实际构建号，正式发布不再读取它，与 `architecture.md:69–70` 一致。

### 只能等 CI 或真实发布验证

1. 托管 macOS 26 runner 上的临时钥匙串创建、恢复和 Sparkle `generate_keys` 的非交互行为；runner 镜像中 `/usr/bin/ruby` 与 REXML 的可用性（本机 macOS 26 存在，渲染测试用它通过）。
2. 真实 Developer ID 签名、公证、staple 后，ZIP 内 plist 是否仍满足生产值与构建号核对。
3. GitHub API 的 release 与资产分页、`--latest` 实际效果，上传中途失败后的资产状态，同标签只重跑 `desktop` 作业时的下载与复用。
4. 生产公钥文件与 `SPARKLE_ED_PRIVATE_KEY` 就绪后的首个稳定版：appcast 生成、上传和客户端替换验收。

### 其他观察（不影响结论）

- 检查器对「签名前追加一次重建步骤」返回 `0/0`，按裁定由成品构建号核对覆盖，行为实验确认会在打包前拒绝。
- 预检凭据扫描只看 `env`、`with`、`run`。给 `race` 可复用工作流加 `secrets: inherit` 这类改写不在扫描范围内，属假设性变体，记录备查。
- `scripts/check-release-workflow.rb:90` 对整份文件文本拒绝 `--notes-from-tag`，这是 HEAD 已有的规则，不属于 F4 所指的范围；含该字样的 YAML 注释仍会被拒。
- 稳定版上传时，appcast 上传若在归档上传成功后失败，资产会处于部分状态；重跑时资产清点会以「部分上传」停下并给出删除指引，与架构文档的恢复约定一致。

### 评分

9/10。四项旧发现均有检查器约束、仓库用例和独立行为证据支持关闭；正常路径没有回归。扣 1 分是因为签名、公证和真实资产 API 只能在 CI 与首个真实发布中验证，属于范围外的残余风险。

Verdict: PASS
Completion gate: VERIFIED
