# dev_platform 项目架构与技术规范

本文档是 `dev_platform` 项目的权威架构全景与规范索引。后续开发人员及 AI 助手在理解项目、检索功能代码、新增需求或进行架构重构时，**必须以本文档及所链接的专题文档为准**。当架构、流程、依赖、配置或接口发生变化时，**必须同步更新维护对应文档**。

---

## 一、项目定位与核心能力

`dev_platform` 是一个面向团队和个人开发者的**多 Agent 协同 AI 研发工作台**，为不同协议的终端 AI Coding Agent（OpenCode V2、Pi、DeepSeek CLI、Google Antigravity CLI 与内置 Builtin Agent）及外部 IM 渠道（个人微信）提供中性同构的平台层封装：

1. **工作空间与多后端统一协同**：以工作空间（Workspace）与 Git Worktree 为研发容器，支持异构 Agent 实例隔离、并发会话与生命周期管理。
2. **实时交互工作台（v4 极简三栏）**：左栏 `UnifiedLeftNav`（默认 248px，200–320px 可调，6 个主入口：新建会话、对话、任务、知识库、组织与团队、MCP 与技能，含最近会话与单展开项目树）；中间主内容区（KeepAlive 无头保活池）；右侧按需挂载 `WorkspaceDockPanel`（`FileSidebar` 全量模式集成文件树与 Git 变更、`CodeView`/`DiffViewer` 编辑对比、Quick Open `Ctrl+P` 与图表预览）；系统/模型/Agent/引擎设置收敛至居中 `SettingsModal`（1040×760）。
3. **闭环人机确认**：权限确认（Permission）与结构化表单（Form）直接挂接在会话标准 SSE 事件流中，杜绝客户端轮询。
4. **组织中心（AI 资产与治理）**：集中定义 **AI 提示词**、**AI 助手**、**AI 员工**、**AI 团队**、**消息渠道**与**记忆库**。
5. **独立对话工作台与快捷助手**：提供 `/chat` 三列纯模型对话工作台（`ChatPanel.vue`）及 Electron 桌面端「快捷助手」独立窗口（默认 `Alt+E`），支持 `@知识库` 文档上下文直注。
6. **统一 MCP 网关、长期记忆与知识库**：内置与外部 MCP 聚合网关（`/mcp` Streamable HTTP + `platform mcp-stdio`）；全局/项目双作用域混合检索记忆库（`memories`）；基于 `<dataDir>/knowledge/` 文件系统真相源的 Markdown 知识库与 AI 整理抽屉。
7. **服务代理与 Demo 预览**：动态 ContextPath 网关（`/proxy/:alias/`），免鉴权公开暴露静态目录或本地 HTTP/WebSocket 服务。
8. **桌面端多连接并发协同**：Electron 34 外壳，基于 `WebContentsView` 视图池与按连接分配的 `127.0.0.1:0` 本地透明代理实现本地 Sidecar 与多远程服务完全隔离（已退役并移除旧顶栏 `shell.html` / `preload/shell.ts`）。

---

## 二、技术栈全景

| 层次 | 核心技术 / 依赖 | 架构职责与说明 |
|---|---|---|
| **后端语言** | Go 1.24.0 | 静态类型、跨平台编译（Linux / Windows / macOS） |
| **HTTP 与网关** | Gin v1.11.0 | RESTful 路由编排、统一 SSE 事件网关（`/api/events/bus/:uuid`）配合前端 SharedWorker 多路复用 |
| **实时通信** | Gorilla WebSocket v1.5.3 | 终端 PTY 双向字符流转发（带同源 Origin 校验） |
| **数据持久化** | GORM v1.25.7 + SQLite (`glebarez/sqlite`) | 纯 Go 嵌入式数据库（`MaxOpenConns(1)` + WAL + 5s `busy_timeout`），自建迁移链当前 **v52**（`add_llm_content_to_chat_messages`） |
| **Agent 协议栈** | `github.com/coder/acp-go-sdk` v0.20.0 | 标准 ACP Go SDK，为 `internal/providers/acp` 提供 JSON-RPC 2.0 双向通信与取消语义 |
| **系统与进程** | `creack/pty`、`golang.org/x/sys`、`crypto` | Linux/Unix POSIX PTY 与 Windows 原生 ConPTY、凭据加密与 SSH 客户端 |
| **调度引擎** | `robfig/cron/v3` | 标准 5/6/7 段 Cron 与单次定时调度 |
| **前端工程** | Vue 3.5、Vite 8.3、TypeScript 5.9、Tailwind CSS 3.4、Element Plus 2.14 | SPA，`unplugin-vue-components` 按需引入 JS，全量 `element-plus/dist/index.css`，覆盖统一收敛于 `web/src/theme/element-tokens.css`（`Ui*` 引用基线 **0**） |
| **状态与路由** | Pinia 4.0、Vue Router 5.4 | 领域驱动 Store 分层、草稿与视口状态持久化 |
| **展现渲染** | xterm.js 5.3、Monaco Editor 0.58、Marked 18.1、DOMPurify 3.4、`@plantuml/core`、Mermaid 12.3 | 终端仿真、文件编辑与 Diff、安全 Markdown、交互式图表 |
| **桌面客户端** | Electron 34、TypeScript 5.7、`electron-builder` | 原生桌面封装、Sidecar 纳管、双模透明代理与 `safeStorage` 凭据加密 |
| **测试门禁** | Go Testing + AST 守卫、Vitest 5.0、Node Test Runner、Playwright E2E | 分层依赖守卫、CSRF 拦截矩阵、OpenAPI 对齐守卫、Element Plus 边界守卫 |

**本地开发**：`./dev.sh`（Linux/WSL）提供 `build / run / dev / start / restart / stop / status / logs`；`build`、`run` 委托跨平台 `cmd/devctl`；`./dev.sh dev` 为前端 HMR 模式（`/api` 反代至 `DEV_API_PROXY`，默认 `http://127.0.0.1:18080`）。详见 [`docs/operations.md`](./docs/operations.md)。

---

## 三、分层架构体系（Claudian 五层同构规范）

```text
① 组合根     cmd/platform/ + desktop/src/main/ + web/src/{main.ts, App.vue, router.ts}
④ 契约层     internal/core/{agents,agentloop,channels,llm,mcp,platform,skills,textutil}
③ 领域服务   internal/app/{sessions,instances,projects,chat,bot,groups,tasks,terminal,mcp,memory,knowledge,...}
⑤ 异构适配   internal/providers/{acp,opencode,pi,deepseek,builtin,agy,channels/wechat}
传输编排     internal/transport/{http,httpx} + desktop/src/main/proxy.ts
持久存储层   internal/app/*/repository.go（Repository 接口 + GORM 实现）
② 前端展示   web/src/features/* + web/src/shared/ + web/src/stores/ + web/src/api/
```

### 强制依赖方向与防腐规则
- **允许方向**：① 组合根 → 任意层；③ 领域服务 → ④ 契约层；⑤ 异构适配 → ④ 契约层；② 前端 `features` → `stores`/`api` → 契约。
- **严厉禁止**（由 `internal/app/sessions/dependency_guard_test.go`、`internal/core/platform/guard_test.go`、`web/src/tests/feature-boundaries.spec.ts` 守卫）：
  - 禁止 `core → providers`、`app → providers`、`transport → providers`。
  - 禁止在通用同构层出现特定后端 ID 字面量或直接导入适配器包；通用层禁止出现后端原生轮次事件名。
  - 前端通用组件禁止按后端 ID 写 `if-else` 分支，一律由 `Capabilities` / `Descriptor` 驱动。
  - 业务包保持 OS 中立，OS 差异一律收敛至 `internal/core/platform`。
- **前端 UI 强制规范**：唯一权威为 [`docs/architecture/frontend-ui-system.md`](./docs/architecture/frontend-ui-system.md)（v3 · Element Plus 基座与五条铁律），配套可交互模板中心 [`docs/style-guide/frontend_style_guide_template.html`](./docs/style-guide/frontend_style_guide_template.html) 与视觉附录 [`docs/architecture/design-system.md`](./docs/architecture/design-system.md)。

---

## 四、模块导航索引

> 各模块的详尽职责、关键文件入口与边界约束已拆至 👉 **[`docs/architecture/module-map.md`](./docs/architecture/module-map.md)**。

| 层次 | 主要目录 | 覆盖范围 |
|---|---|---|
| **后端领域服务** | `internal/app/` | `events`、`sessions`、`instances`、`projects`、`chat`、`platformtools`、`bot`、`groups`、`tasks`（含 `flow/`）、`terminal`、`modelconfig`、`modelprobe`、`agentmodels`、`agentusage`、`agentdata`、`auth`、`secrets`、`settings`、`proxy`、`prompts`、`roles`、`database`、`knowledge`、`mcp`、`memory`、`runtime`、`paths` |
| **核心契约层** | `internal/core/` | `agents`、`agentloop`、`mcp`、`llm`、`channels`、`skills`、`platform`、`textutil` |
| **异构适配层** | `internal/providers/` | `acp`（通用底座）、`opencode`、`pi`、`deepseek`、`builtin`、`agy`、`channels/wechat` |
| **传输层** | `internal/transport/` | `http`（路由、`AccessLog`、`Compress`、静态托管、`/mcp` 外挂）、`httpx`（统一错误信封） |
| **前端应用** | `web/src/` | `api/`、`stores/`、`shared/`、`features/{chat,workspace,engines,agents,mcp,organization,groups,projects,proxies,models,settings,terminal,tasks,knowledge,prompts,files}` |
| **桌面外壳** | `desktop/src/` | `main/{index,window-manager,proxy,service-manager,connection-store,shortcut-store,shortcuts,icon}.ts`、`preload/index.ts`、`shared/types.ts` |

---

## 五、核心业务流程索引

> 17 条端到端业务流程的完整时序图与实现细节已拆至 👉 **[`docs/architecture/core-flows.md`](./docs/architecture/core-flows.md)**。

| # | 流程名称 | 核心模块 |
|---|---|---|
| 1 | Agent 消息交互与多路事件驱动流 | `sessions`、`instances`、`events`、`providers/*`、`features/chat` |
| 2 | 人机协同工具授权闭环流 | `sessions`、`PermissionReplier`、`features/chat/interactions` |
| 3 | Web 终端交互与 PTY 全双工字符流 | `terminal`、`core/platform`、`features/terminal` |
| 4 | 纯 Chat 通用大模型流式对话流 | `chat`、`core/llm`、`modelconfig`、`features/chat/pure` |
| 5 | 团队中心与多 Agent 协同流程工作树隔离调度流 | `groups`、`tasks/flow`、`sessions`、`features/groups` |
| 6 | 平台级 Agent 诊断与模型快照流 | `agentmodels`、`agentusage`、`features/agents` |
| 7 | 平台级 Agent 全局系统提示词流（`AGENTS.md`） | `settings`、`core/skills` |
| 8 | 快捷助手漂浮对话流 | `chat`、`features/chat/quick` |
| 9 | 提示词润色辅助流 | `chat/ephemeral`、`settings` |
| 10 | 服务代理与 ContextPath 动态分发流 | `proxy` |
| 11 | 桌面应用多连接并发与独立透明代理流 | `desktop/src/main/{window-manager,proxy,service-manager}` |
| 12 | 用户认证鉴权与本机首次初始化流 | `auth`、`views/LoginView.vue` |
| 13 | 全平台统一事件总线与 SharedWorker 收敛体系 | `events`、`web/src/shared/events` |
| 14 | Git Worktree 并行开发与工作区作用域流 | `projects`、`instances`、`sessions`、`features/files` |
| 15 | 消息渠道与个人微信（iLink Bot）双模交互流 | `bot`、`providers/channels/wechat` |
| 16 | 统一 MCP 管理网关与轻量级智能体记忆流 | `mcp`、`memory`、`core/mcp` |
| 17 | 知识库沉淀与 AI 整理闭环 | `knowledge`、`projects`、`features/knowledge` |

---

## 六、API 传输层与安全规范（ADR-0001）

1. **统一通信契约**：前端所有 API 请求必须通过 `web/src/api/client.ts` 的 `get()` / `mutate()` 发送；禁止业务代码直接 `fetch` 或手写 `X-CSRF-Token`。
2. **CSRF 双提交防御**：`auth.RequireCSRF()` 统一挂载在 `/api` 组；`/proxy/*`（数据面）与 `/mcp`（Bearer Token 网关）免 CSRF 直通。前端 `csrf-coverage.spec.ts` 与后端 `csrf_matrix_guard_test.go` 静态/动态守卫；`openapi_guard_test.go` 校验路由与 `docs/api/openapi.yaml` 一致。
3. **HTTP 响应压缩**：中间件顺序 `AccessLog → Compress(gzip) → Recovery → (/api: RequireCSRF)`；SSE、WebSocket Upgrade、Range/206、204/304 及 `<1KB` 响应自动跳过，包装器实现 `Unwrap()` 保障 `http.ResponseController.SetWriteDeadline`。
4. **请求体上限**：通用管理接口 `1 MiB`；对话与会话（含 base64 图片）`32 MiB`；工作区文件上传 `1 GiB`。
5. **引用完整性**：角色与提示词删除前校验关联引用，被引用时返回 `409 Conflict`。

详见 [`docs/adr/0001-csrf-in-the-transport.md`](./docs/adr/0001-csrf-in-the-transport.md)。

---

## 七、新增 Agent 后端标准步骤

1. 在 `internal/core/agents/contracts.go` 新增 `BackendID` 常量并加入 `Valid()` 白名单。
2. 新建 `internal/providers/<name>`，实现 `agents.AgentAdapter`（显式声明 `Capabilities()`）。
3. 按需实现扩展接口：`PermissionReplier`、`HistoryReader`、`SessionPrewarmer`、`SessionCommandLister`、`MCPAutoInjector`、`Diagnostician`、`UsageReporter`。
4. 导出 `Descriptor` 并编写 `descriptor_test.go`。
5. 在 `cmd/platform/main.go` 注册适配器与 Catalog（`checkBackendWiring` 启动校验一致性）。
6. 更新 [`docs/agent-compatibility.md`](./docs/agent-compatibility.md) 能力兼容矩阵。

---

## 八、测试体系与验证规范

```bash
# 核心质量门禁（vet + Go 全量单测 + Vitest 单测 + 类型检查 + 前端生产构建 + 桌面端单测）
make verify

# 端到端集成测试（Playwright E2E，串行 workers: 1，默认 E2E_VITE_PORT=15173）
make e2e
```

---

## 九、文档演进与专题索引

| 文档 | 内容 |
|---|---|
| [`docs/architecture/module-map.md`](./docs/architecture/module-map.md) | 前后端与桌面端全模块职责与代码入口地图 |
| [`docs/architecture/core-flows.md`](./docs/architecture/core-flows.md) | 17 条核心端到端业务流程与时序图 |
| [`docs/architecture/backend-boundaries.md`](./docs/architecture/backend-boundaries.md) | 后端五层边界规范与守卫规则 |
| [`docs/architecture/frontend-ui-system.md`](./docs/architecture/frontend-ui-system.md) | 前端 UI 规范 v3（Element Plus 基座与五条铁律） |
| [`docs/architecture/design-system.md`](./docs/architecture/design-system.md) | 视觉附录（Data Terminal） |
| [`docs/agent-compatibility.md`](./docs/agent-compatibility.md) | Agent 后端能力兼容矩阵 |
| [`docs/adr/0001-csrf-in-the-transport.md`](./docs/adr/0001-csrf-in-the-transport.md) | CSRF 传输层架构决策记录 |
| [`docs/operations.md`](./docs/operations.md) | 部署、运维与本地开发指南 |
| [`opencode_source.md`](./opencode_source.md) · [`pi_source.md`](./pi_source.md) · [`claudian_source.md`](./claudian_source.md) | 参照源码分析文档 |

> **同步义务**：代码涉及架构、业务流程、依赖、配置或接口变更时，同步更新本文档及对应专题文档；参照外部源码获得重要结论后同步更新对应分析文档。
