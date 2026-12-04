# dev_platform 开发约定

> 本文件仅作开发导航与强制契约索引；具体架构细节、规范数值与实现指南已下放至各专题文档，请点击链接查阅并同步维护。

## 1. 项目全局理解与核心规范

- **权威架构全景**：[`PROJECT.md`](./PROJECT.md)（涵盖技术栈、目录索引、核心业务流、安全规范与测试门禁）
- **强制约定**：参与本项目前**必须先阅读 [`PROJECT.md`](./PROJECT.md)**；代码涉及架构、业务流程、依赖、配置或接口变更时，**必须同步更新 [`PROJECT.md`](./PROJECT.md)**。

## 2. 分层架构与边界约束

- **五层同构分层与依赖守卫**：[`PROJECT.md`](./PROJECT.md)（第三节） · [`docs/architecture/backend-boundaries.md`](./docs/architecture/backend-boundaries.md) · [`docs/architecture/claudian-refactor-plan.md`](./docs/architecture/claudian-refactor-plan.md)
- **API 传输与 CSRF 契约**：[`docs/adr/0001-csrf-in-the-transport.md`](./docs/adr/0001-csrf-in-the-transport.md) · [`PROJECT.md`](./PROJECT.md)（第六节）
- **新增 Agent 后端与兼容矩阵**：[`docs/agent-compatibility.md`](./docs/agent-compatibility.md) · [`PROJECT.md`](./PROJECT.md)（第七节）

## 3. 前端 UI 规范（强制）

- **唯一权威规范**：[`docs/architecture/frontend-ui-system.md`](./docs/architecture/frontend-ui-system.md)（整体规范、页面规范、组件规范与质量门禁）
- **可交互模板中心**：[`docs/style-guide/frontend_style_guide_template.html`](./docs/style-guide/frontend_style_guide_template.html)（**模板覆盖的页面以该模板为准**）
- **视觉附录**：[`docs/architecture/design-system.md`](./docs/architecture/design-system.md)
- **强制约定**：改动任何前端界面前必须先阅读上述规范并严格执行；UI 契约调整时需同步更新规范文档、模板中心与 [`PROJECT.md`](./PROJECT.md)。

## 4. 参照源码与分析文档

需要参照 `opencode`、`pi` 或 `claudian` 实现时，**先读分析文档定位，不足再进本地源码细读；获得新的重要结论后同步更新对应分析文档**：

| 分析文档 | 本地参照源码路径 |
|---|---|
| [`opencode_source.md`](./opencode_source.md) | `/data/projects/opencode` |
| [`pi_source.md`](./pi_source.md) | `/data/projects/pi` |
| [`claudian_source.md`](./claudian_source.md) | `/data/projects/claudian` |

## 5. 通用偏好

- 与用户交互始终使用简体中文：回复、计划、总结、审查说明等一律用中文。
- 代码、命令、路径、标识符、报错原文保持原样，不翻译。
