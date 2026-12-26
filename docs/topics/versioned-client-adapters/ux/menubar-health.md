---
status: active
created: 2026-12-19
---

# 版本化客户端适配：菜单栏健康页

D1 最终设计稿。以[共享原型](../../../../prototype/README.md)的健康详情和下列 420 pt 标本为准。标本展示 T5 已批准的底部布局，只有靠右的健康入口，去除服务商摘要和竖线。T1 按自身门禁装配，T3、T5、T7 共享菜单栏原型先合入 T5。顶部 Provider 入口沿用现有设计。Widget 不显示来源问题。

T5 装配前，三条仅限 T1 场景的 CSS 在旧原型中预览最终页脚。此时任务 8 的 420 pt 原生比对只验健康详情卡片、警告点和相应交互，页脚其余部分按当前原生契约验收。T5 装配时移除这三条样式，重跑本专题标本检查，并在版本组合的原生界面复核无摘要、无竖线的 420 pt 页脚。T5 已装配，三条样式已移除。下表 12 张标本按 T5 页脚重渲，与装配前相比只有页脚区域变化：分隔线下移 1 pt，健康图标与警告点随之下移，卡片与文案不变。

## 行与文案

既有「无法读取的会话文件 / Unreadable session files」行右侧显示「警告 / Warning」，标题旁显示数量。下方依次显示目录和原因，不提供操作按钮。页脚亮警告点，不因这条检查单独出横条。问题排在已通过检查的折叠行前，返回与展开沿用原有交互。恢复后移除此组，无其他问题时撤去警告点。无该原因时其他检查照旧。

| 原因 | 简体中文 | English |
| --- | --- | --- |
| `source_format_unrecognized` | AgentDeck 还不认识这个文件的格式。已计入的用量保留不变。 | AgentDeck doesn’t recognize this file’s format yet. Usage already counted is kept. |

按 [CLI 诊断](cli.md#诊断与字段) 的每个 resource、reason 组合呈现一行，count 为组内文件数。code 固定为 `source_unreadable`，name 为 source。resource 沿用 Codex 会话目录、Codex 归档会话目录、Claude 项目目录，其余为其他会话目录。未知原因用「文件无法读取。 / The file could not be read.」。Go 健康词表、Swift 原因集合与双语文案同步，线格式不升版。不显示路径、原始类型或升级建议。

## 渲染标本

以下链接与 Git blob 成对登记。三个状态各有中英文、浅深色。均由共享 HealthDetail、HealthCheckRow 渲染，截图中中文新原因占一行，英文占两行，数量和警告未遮挡，组间无重叠或截断。折行按可用宽度自然发生。标本证明层级、用词和窗口内布局，原生字体与实际数据绑定在任务 8 比对。

- `sourceFormat` 展示 Codex 会话目录 3 个文件，验证单组警告与健康入口。
- `sourceMixed` 在同一 Codex 归档目录分别显示格式未知 2 个、损坏 1 个，验证同名行按原因拆分。
- `sourceFallback` 以其他目录 1 个未知格式和 Claude 项目目录 2 个通用读取错误，验证两种独立回退。

| 标本 | git hash-object |
| --- | --- |
| [sourceFallback-en-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceFallback-en-dark.png) | `8c295588e57881fd9fe7b39f73a51d4d99b5577e` |
| [sourceFallback-en-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceFallback-en-light.png) | `9ea1e285b8a3456077ecd60aa9cabbdbf0611800` |
| [sourceFallback-zh-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceFallback-zh-dark.png) | `a83ef4f679138a6534c6cbcf786af03301751376` |
| [sourceFallback-zh-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceFallback-zh-light.png) | `68071bba6cac33a58641a3a7edac778ad8acc657` |
| [sourceFormat-en-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceFormat-en-dark.png) | `f311367d41db0205efd7f4fd9169ade0ff9ccbe7` |
| [sourceFormat-en-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceFormat-en-light.png) | `f56a8e325ccb1628e63647fdf5e8b508e981a710` |
| [sourceFormat-zh-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceFormat-zh-dark.png) | `5d35c9b2077be9d2a1e68e6c0daf1cd67d122337` |
| [sourceFormat-zh-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceFormat-zh-light.png) | `cbd00e5e394e99a118c61fcd76ef966b4ae498b9` |
| [sourceMixed-en-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceMixed-en-dark.png) | `21e47804bbe2bfe25b97f47e2f63a279815c51b4` |
| [sourceMixed-en-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceMixed-en-light.png) | `09a6eeaaf9a0b1e97e5f9092e282d0fc7fe87966` |
| [sourceMixed-zh-dark.png](../../../../prototype/specimens/versioned-client-adapters/sourceMixed-zh-dark.png) | `3f936c7c68c9e20fdb90214bcec969206fbd3212` |
| [sourceMixed-zh-light.png](../../../../prototype/specimens/versioned-client-adapters/sourceMixed-zh-light.png) | `ea6daeced08fba0d902c0b8289528f03d45bd92f` |

## 复现与最终核对

在 prototype 下运行，检查使用独立目录，不更新其他专题。交互入口为单文件预览的 `?width=420&health=sourceMixed&lang=zh&theme=dark`，点击页脚健康图标。框架与最终设计一并提交独立复评，评审对象包含本页、架构的字段处置、共享组件、用例及上述标本。通过后才确认分解。

```sh
node --test src/sourceHealth.test.js src/i18n.test.js
npm run build:single
node tools/menubar-specimens.mjs --source-health --out specimens/versioned-client-adapters
node tools/menubar-specimens.mjs --source-health --check
```
