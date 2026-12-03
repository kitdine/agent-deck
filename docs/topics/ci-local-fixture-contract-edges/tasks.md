---
status: active
created: 2026-12-03
---

# CI 本地工作流夹具边界 — 任务

来源为 Beads `ad-bug-ci-local-fixture-contract-edges`。工作区使用 `feature/ci-local-fixture-contract-edges`，分支创建基线为 `0fa765c450f73f861a7b29bc1de72161379daa17`。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| UX | n/a | n/a |
| tasks.md | [x] | [x] |

本地测试接口无用户界面，UX 文档不适用。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `fixture-validation` | [x] | [x] |

### 1. fixture-validation

核对 [需求](requirements.md) 和 [校验方案](architecture.md)，修复两个已复现的边界。验证真实 release.yml 的步骤解析和原有表达式夹具回归，使用 `make check-ci-docs-tools` 执行本地工具套件。
