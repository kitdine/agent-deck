<!-- 更新验收记录模板。scripts/sparkle_update_acceptance.py 填入 {{…}} 后写入运行页面；
     主控把它誊录到 docs/topics/auto-update/reviews/update-acceptance.md。没有取得的值显示为「待填写」。 -->
## 更新验收结果

### 运行身份

| 项目 | 值 |
| --- | --- |
| 事件类型 | {{event}} |
| 运行编号、次数与日期 | {{run_id}}，第 {{run_attempt}} 次，{{run_date}} |
| 运行引用与提交 | `{{run_ref}}` `{{run_sha}}` |
| 工作流路径与引用 | `{{workflow_ref}}` |
| 工作流提交 | `{{workflow_sha}}` |

### 候选身份

| 项目 | 值 |
| --- | --- |
| 输入的 `target_sha` | `{{target_sha}}` |
| 检出后 `git rev-parse HEAD` | `{{checked_out}}` |
| 所在分支 | {{branches}} |
| 关联的 PR | {{pulls}} |

### 批准

以下由主控按仓库所有者的批准记录填写，脚本不读取。

| 项目 | 值 |
| --- | --- |
| 批准人与批准时间 | {{approval}} |
| 批准前核对的结论 | {{approval_check}} |

### 环境与候选

| 项目 | 值 |
| --- | --- |
| macOS、镜像与 Xcode | {{macos}}；{{image}}；{{xcode}} |
| Sparkle | {{sparkle}} |
| 旧版 | 0.11.0，构建号 {{old_build}}，ZIP SHA-256 `{{old_sha256}}` |
| 新版 | 0.11.2，构建号 {{new_build}}，ZIP SHA-256 `{{new_sha256}}` |
| 签名身份的 Team ID | {{team}} |

### 场景结果

{{results}}

### 取证范围

每个启动 App 的场景都有自己的抓包，并以 App 自己的回环请求和一个已知的外部连接作对照。`schema` 只运行 CLI，不启动 App，也没有自己的抓包：它只依赖本次运行开头的全局抓包对照，不对该场景的出站作结论。统一日志的取证边界及等待耗时记录在 `log-boundaries.jsonl`。日志归属按同一 `bootUUID` 中晚于标记的 `machTimestamp` 判定。

### 观察值

下表只记录，不参与判定。

| 项目 | 观察值 | 说明 |
| --- | --- | --- |
| 退出安装后、首次重启前登记的扩展版本 | {{registered_before}} | 该时点只要求扩展仍已注册、磁盘上的扩展代码摘要为新版。首跑后按实际值决定是否要求此时登记为新版 |

### Widget 刷新日志（诊断，不参与判定）

按 2026-12-24 用户决定，更新后的小组件刷新未在自动验收中验证。演练 `51570961272` 在零实例 runner 上没有取得 ad-hoc 候选的处理证据，正式签名构建在该条件下的行为仍未知。上方场景步骤及 `widget-reload.log` 记录诊断分类或采集错误，`widget-reload-<PID>.ndjson` 保存统一日志原文。v0.11.0 发版说明须写明此项未验证。

### 系统代理报文

`mDNSResponder` 等系统代理替别的进程发送时，由 pktap 的 `eproc` 说明发起者。App 首次启动之后，没有发起者的非回环报文一律记为「归属未决」，该场景未通过；查询名只供人工判断，不用来放行。两类例外只列出、不判定，也不在零出站结论之内：App 首次启动之前的报文，以及 `mDNSResponder` 发往 mDNS 组播地址的报文——它们不出本地链路，且所有客户端共用一个套接字，不会带发起者。

{{proxied}}

### 未实测的部分

下表照录任务 8「以替代方式覆盖的验收项」，不得写成已验证。

| 编号 | 未实测的部分 | 替代依据 |
| --- | --- | --- |
| N1 | 无；候选未公证，公证由发布工作流核对 | 两个候选以 Developer ID 签名并实际完成替换 |
| N2 | 更新后 Widget 刷新未在自动验收中验证。实际画面与及时重绘未实测 | 自动测试 `AgentDeckWidgetTests/WidgetTimelineTests` 覆盖新版读取旧快照。 `flow` 核对扩展注册与新版扩展，刷新日志仅作诊断 |
| N3 | 系统授权弹框的显示、输入密码与点取消 | `authorization` 场景的两条路径；用户取消以 Sparkle 源码为依据：返回「已取消」，不提交安装任务 |
| N4 | 整机断网 | `flow` 场景以回环更新服务不可达代替；Sparkle 2.11.0 没有针对整机断网的单独处理 |
| N5 | 真实更新中命中路径缺失窗口 | T4 的交接模拟（`scripts/test-resident.sh handoff`）；`a7` 场景在真实替换期间反复调用 CLI |

### 截图核对

菜单、设置组与 Sparkle 窗口的截图在本次运行的 artifact 中，保留 30 天。这里只写核对结论：{{screenshots}}
