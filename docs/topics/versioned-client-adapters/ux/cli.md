---
status: active
created: 2026-12-19
---

# 版本化客户端适配：CLI 界面

D1 最终设计稿，按[格式识别](../architecture.md#按结构识别)与[现行终态写入器](../../../../cmd/agentdeck/main.go#L2067-L2115)核对。仅新增原因值 `source_format_unrecognized`。以下使用虚构路径，JSON 各例只摘录相关字段，未列出的计数、时间及信封字段保持原样。文本不含可选的进度行。

## 出现与恢复

确认整源异构后保留已计事实和旧游标，报告部分覆盖。空文件、半行和仍待确权的前导记录不报格式错误。来源代际或识别登记变化时重新判断，成功后清除该问题。同指纹继续报告，跳过正文。

## 统一扫描

`agentdeck scan` 两域完成但遇到同一个问题。标准输出依次写终态和去重后的警告，进度才用标准错误。只选一个域时将首行的 `usage and sessions` 换成 `usage` 或 `session`。域失败走原有 Scan incomplete 分支。

```text
Scan partial: usage and sessions. Some sources could not be read.
warnings: codex_active ".codex/sessions/x.jsonl": source_format_unrecognized
```

`agentdeck scan --format json` 的 partial 在信封顶层。两域各保留本域问题，合并去重只针对 warnings。

```json
{"command":"scan","partial":true,"warnings":["codex_active \".codex/sessions/x.jsonl\": source_format_unrecognized"],"data":{"scope":"both","usage":{"state":"completed","source_issues":[{"path":".codex/sessions/x.jsonl","category":"codex_active","reason":"source_format_unrecognized"}]},"session":{"state":"completed","source_issues":[{"path":".codex/sessions/x.jsonl","category":"codex_active","reason":"source_format_unrecognized"}]}}}
```

`agentdeck scan --format ndjson` 的最后一行。进度不带路径，result 没有顶层 warnings。

```json
{"schema_version":1,"command":"scan","generated_at":"2026-12-19T12:00:00Z","type":"result","scope":"both","partial":true,"data":{"scope":"both","usage":{"state":"completed","source_issues":[{"path":".codex/sessions/x.jsonl","category":"codex_active","reason":"source_format_unrecognized"}]},"session":{"state":"completed","source_issues":[{"path":".codex/sessions/x.jsonl","category":"codex_active","reason":"source_format_unrecognized"}]}}}
```

## 分域命令

两个命令只支持 text 和 json。沿用[命令输出](../../../../cmd/agentdeck/main.go#L5196-L5208)，不引入域内 partial、source_issues 或 NDJSON 终态。

`agentdeck usage scan` 保留 📥 USAGE SCAN 指标表，表后标准输出如下。JSON 的 data 为变动计数映射。

```text
warnings: codex_active ".codex/sessions/x.jsonl": source_format_unrecognized
```

```json
{"command":"usage.scan","partial":true,"warnings":["codex_active \".codex/sessions/x.jsonl\": source_format_unrecognized"],"data":{"imported":0,"updated":0}}
```

`agentdeck session scan` 的标准输出与 JSON 摘录如下。

```text
Partial session.scan. Some sources could not be read.
warnings: codex_active ".codex/sessions/x.jsonl": source_format_unrecognized
```

```json
{"command":"session.scan","partial":true,"warnings":["codex_active \".codex/sessions/x.jsonl\": source_format_unrecognized"],"data":{"documents":0,"removed":0}}
```

## 报表与监控

`usage stats`、`usage summary`、`usage signals` 的隐式扫描未完成时读取已提交值，沿用顶层 partial 和 `scan_incomplete`，不复制逐路径警告。只有 stats、summary 支持 `--no-scan`，已存部分覆盖仍报告 `source_coverage_partial`。覆盖不完整与是否自动重试是独立判定。单独的已缓存格式问题不触发 watch 的 `scan_pending`，其他可重试故障仍触发。

## 诊断与字段

`agentdeck doctor` 按[分类和原因](../../../../internal/doctor/doctor.go#L647-L655)分组，示例为三个文件。文本摘一行，JSON 摘一条检查。分类来自发现根，即使没有已选格式也能提供。诊断只需 resource、reason、count 和既有检查名、状态与代码。扫描的 path 沿用相对 HOME 的逻辑路径。两者均不增加原文、版本猜测或修复指令。

```text
source: warning (source_unreadable; count=3; codex_active; source_format_unrecognized)
```

```json
{"name":"source","status":"warning","code":"source_unreadable","resource":"codex_active","reason":"source_format_unrecognized","count":3}
```
