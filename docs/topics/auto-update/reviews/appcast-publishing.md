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
