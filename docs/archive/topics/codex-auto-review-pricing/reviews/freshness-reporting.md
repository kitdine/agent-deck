---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: freshness-reporting
---

# 用量报告时效评审

## Round 1 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷评 Codex Sol max 实现。基线 `d2d688454a72be00e76d4fcb27ff29641beaeea4`，受审代码树 `fbab538dc85208c9dced6eebe60d13965311e3d5`，16 路径规范差异 SHA-256 `4b444fe344da64dab2e85dbcee1ea62a63cb8e73970a671c777f6c95d27fb52a`。作者树和受审树只差原测试注释的位置。

三个报告在实际计价事务中读取时效。检查了树重试、信封字段、原警告和 partial、损坏目录、确认与激活回退、窄终端和交互模式。只有 stale 追加价格目录提示。phase7 重新生成的差异只含三个报告的顶层 `price_catalog`。会话树筛选及文本走实际 `ReadSessionRows` 和 `renderUsageSessionsReport` 的入口，保留原查询及数值断言。

独立私有导出通过项目 wrapper 跑通 usage 两个新增用例，CLI 15 个顶层和 69 个子用例。四个在基线失败的固定日期用例改为仅在 30 天查询期间固定并恢复时钟，恢复墙钟或把时钟移出窗口均能检出。原实现者定向 CLI 14/88、日期 6/2、服务 9/46 通过，隔离端到端生成和常规对照通过。候选 CEv1 五项通过。

未发现阻塞项。summary 改在事务外读时效的变异存活，三个生产调用点的同一事务结论同时依赖源码复核；没有声称逐入口并发变异均被检出。可选模型活动明细在本地时区名称不可解析时仍取墙钟偏移，属于既有显示路径。真实数据、原生宿主、全量与整包 race 留各自门禁。
