---
status: active
topic: auto-update
subject: update-acceptance-ci-revision
---

# 更新验收改到 CI 的文档修订评审

产品负责人 2026-12-23 决定删除独立 macOS 测试账号的要求，真实替换验收只在 GitHub 托管的 macOS runner 上执行，并就签名、Widget、授权弹框与替换瞬间的 CLI 四项选定了做法。本记录评审据此对 `requirements.md`、`architecture.md`、`tasks.md` 的修订。

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7.5/10。七项决定均已落实，四处未实测的范围写明；问题集中在正式证书的审批边界、授权成功路径的技术依据，以及验收记录对不同提交的区分。
- 评审者：独立冷评审，只读；Codex `gpt-6.3-astra` medium。作者为 Claude `claude-opus-5-6` high。
- 候选：基线 `6ae4720df113f4dae6a37c978e5b43d62013e792`，未提交。开始与结束的 Git blob 一致：`requirements.md` `351d12b111df0660b70d19645bfa0d9717d330d0`；`architecture.md` `984ac6f32c3777d9203d52da4ee956dc495e6f64`；`tasks.md` `a347169d457bf041bbc1bf06e7bf1d1865044560`；未改的 `ux/desktop-update.md` `c21290bea9f767751777cd5058981e4455fc6fec`。
- 方法：对照产品负责人的决定逐项核对；打开文档引用的 Sparkle 2.11.0 源码、Apple 与 GitHub 文档核对结论；对照现有打包脚本与工作流；运行文档结构与空白检查。
- 未覆盖：没有执行构建、签名或真实替换。Apple 平台安全原页面返回 HTTP 429，改查官方公证说明。

### 核对结果

| 项目 | 结果 |
| --- | --- |
| 产品决定的落实 | 通过。排除历史评审记录后，没有要求独立测试账号或维护者本机真实替换的残留条文 |
| 技术依据 | 部分通过。不公证、XCUITest、回环 feed 与 ATS、进程级网络归因、取消授权均有出处支持；预先放行授权项见 F2 |
| 证书安全 | 未通过，见 F1。分支规则 `refs/pull/*/merge` 是 GitHub 支持的写法；选用 `pull_request` 的 `labeled` 事件合理 |
| 一致性与可执行性 | 部分通过，见 F3 |
| 运行位置 | 通过。独立工作流、单个 macOS 作业、避开预检的方案合理 |

### 发现

#### AU-CI-R1-F1 · P1 · environment 批准未绑定可信工作流

- 位置：`architecture.md` 验收证书的 environment 一节；`tasks.md` 任务 8 的触发与批准。
- 依据：GitHub 的部署分支规则限制的是运行引用，不能限定哪一个工作流有权声明 environment。现行批准要求只核对运行名称中的被测提交，而运行名称、检出目标和证书使用方式都由工作流自己决定。打包脚本在签名前还会执行候选 helper 的 `version` 与 `completion`，所以「签完删钥匙串再运行场景」隔离不了签名阶段已执行的候选代码。
- 真实触发可能性：正常评审一份带 CI 改动的同仓库 PR 时即可发生，不需要突破 GitHub 的保护。后果是未经核对的工作流获得正式证书。
- 建议：写明批准人必须核对工作流路径、实际工作流提交、被测提交及签名期间执行的代码，拒绝其他工作流的请求；如要技术强制，另行设计可信签名边界。

#### AU-CI-R1-F2 · P2 · 预先放行 Sparkle 自定义授权项不足以证明系统域安装可执行

- 位置：`architecture.md` 可行性表的「需要授权」；`tasks.md` 任务 8 的对应场景。
- 依据：Sparkle 创建自定义授权项后还会向系统域调用 `SMJobSubmit`，Apple 文档规定系统域提交需要 `kSMRightModifySystemDaemons`。
- 真实触发可能性：按文档在干净 runner 上运行即会遇到。自定义权限检查可能通过，安装任务仍因系统域授权不足无法提交，阻塞「已授权后能替换」这条路径。文档已标注有条件，没有冒称实测通过。
- 建议：补上系统域提交的权限前提、首跑判据和失败分类；只有实际完成系统域安装及新版替换才算通过。

#### AU-CI-R1-F3 · P2 · PR 审批对象与验收证据缺少双提交绑定

- 位置：`architecture.md` 批准一节；`tasks.md` 任务 8 的触发与证据。
- 依据：GitHub 区分 PR 合并提交与源分支提交，另提供工作流自身的提交与引用。现行要求只记录被测提交。
- 真实触发可能性：普通同仓库 PR 即出现差异。运行页面与 artifact 过期后，正式记录无法证明当时批准的是哪份工作流、对应哪份候选代码。
- 建议：记录事件类型、PR 编号、运行引用与提交、工作流路径与提交、实际检出的完整候选提交；批准前核对，检出后再次断言，并誊录到持久记录。

### 范围外观察

- 发布工作流仍使用仓库级凭据，验收 environment 的保护不延伸到它；修订已说明这一边界。
- T4 的交接模拟脚本在当前候选中尚不存在，联合验收时核对其实际交付。
- macOS 并发上限为 5，独立串行验收能减少竞争，不能保证取得名额。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 9.5/10。第 1 轮三项发现均已关闭；七项决定、四处未实测范围、不公证依据及门禁顺序保持一致；无新发现。
- 评审者：独立冷复评，只读；Antigravity `gemini-4-neon` high。作者为 Claude `claude-opus-5-6` high；第 1 轮评审者为 Codex。
- 候选：基线 `6ae4720df113f4dae6a37c978e5b43d62013e792`，未提交。开始与结束的 Git blob 一致：`requirements.md` `351d12b111df0660b70d19645bfa0d9717d330d0`；`architecture.md` `a95868febca6fc7f8d32df119067ea3410a77990`；`tasks.md` `02d2b3abb1600a0aefe74db0769e13a3684233e2`；未改的 `ux/desktop-update.md` `c21290bea9f767751777cd5058981e4455fc6fec`。
- 方法：逐条复核第 1 轮三项；核对 GitHub Actions（部署分支规则、`workflow_dispatch`、environment 保护、fork 共享对象库）、Apple ServiceManagement 与 Sparkle 2.11.0 的公开文档和源码；只读核对仓库 `main` 分支保护、打包脚本与发布工作流的 secret 命名；运行文档结构与空白检查。
- 未覆盖：不执行构建、签名或真实替换；各项「有条件」步骤仍待 runner 首跑证实。

### 第 1 轮发现的关闭判断

- `AU-CI-R1-F1` 已关闭。验收证书只经 `update-acceptance` environment 提供，部署分支规则只允许 `main` 并关闭管理员绕过；取消 PR 标签触发，只保留 `workflow_dispatch`。演练模式不声明 environment、不引用 secret，且验收 secret 与发布工作流的仓库级 secret 不同名，演练路径拿不到证书。身份作业在不持证、不执行候选代码的前提下核对事件、运行引用、工作流引用与完整候选提交，并要求候选能从本仓库分支到达；持证作业检出后在读取证书和执行候选代码前再次断言。新增门禁 M3（只含工作流文件的 PR 先合入 `main`）符合 `workflow_dispatch` 的机制。三项剩余风险如实披露：签名阶段会执行候选打包脚本与候选 helper；只有一名维护者；发布工作流沿用仓库级 secret。
- `AU-CI-R1-F2` 已关闭。补齐自定义授权项与系统域权限两级前提、用 runner 免密 `sudo` 改写并在场景后恢复的做法、以实际完成系统域安装并替换为新版为准的通过判据、四阶段失败分类。没有把未证实的行为写成已证实；首跑做不到时记为未通过并回到设计，不降级。
- `AU-CI-R1-F3` 已关闭。批准前核对表与持久记录覆盖事件类型、PR 编号、运行引用与提交、工作流路径与提交、输入及检出后断言的候选提交、所在分支、批准人与批准时间，不依赖运行页面或会过期的 artifact。

### 新发现

无。

### 范围外观察（任务 8 实现时留意）

- 判定候选可达时只基于本仓库的 `refs/heads/*`，不抓取 `refs/pull/*`，不以按裸提交号抓取成功作为通过。
- 身份作业查询候选关联的 PR 时如遇权限或限流，可只给这个无 secret、不执行候选代码的作业补只读的 PR 权限。
- 干净 runner 上自定义授权项可能尚不存在，恢复逻辑要区分回写原定义与删除。
- M3 合入后首次从其它分支演练，如命令行触发受限，可经网页触发。

Verdict: PASS
Completion gate: VERIFIED
