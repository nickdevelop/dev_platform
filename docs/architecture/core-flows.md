# dev_platform 核心业务流程与端到端时序全景

> 本文档由 [`PROJECT.md`](../../PROJECT.md) 第五节拆出，保存 17 条端到端业务流程与时序图。架构总览、模块索引与强制规则请以 [`PROJECT.md`](../../PROJECT.md) 与 [`module-map.md`](./module-map.md) 为准。

## 五、核心业务流程与端到端时序流转全景

### 1. Agent 消息交互与多路事件驱动流（Message Turn Flow）

```
[ 用户在输入框按 Enter ]
           │
           ▼
1. Web 前端 (SessionChatPanel.vue / send())
   - 提取输入文本、图片附件与选中模型
   - 调用 api/sessions.ts 的 sendProjectSessionMessage()
           │
           ▼ (HTTP POST 经 client.ts 自动注入 X-CSRF-Token 与 Session Cookie)
2. 传输层 (router.go / RequireCSRF 中间件)
   - 验证 Double-Submit CSRF 令牌一致性
   - 路由分发至 sessions.handleSendMessage
           │
           ▼
3. 会话领域服务 (internal/app/sessions/)
   - 检查会话归属，校验模型能力
   - 标记当前会话为 TurnRunning
   - 唤醒底层 instances.Service 确保适配器进程存活
           │
           ▼
4. 异构适配层 (internal/providers/*)。内置 Agent（builtin）无外部子进程：其适配器在进程内驱动模型补全与工具循环，并以 `OwnsSessionData` 后端身份把会话转写写入平台数据库（`internal/app/agentdata`），历史回放与重启续接均取自平台表
   - 将标准消息请求转化为后端专有命令 (如 pi 的 rpcCommandPrompt)
   - 捕获后端原生输出 (stdout / WebSocket)
   - 适配器将原生事件转化为标准 NormalizedEvent:
       • EventTurn (started)
       • EventMessage (text_delta, reasoning_delta)
       • EventThinking (思考内容流式输出)
       • EventToolCall (各后端提问工具如 ask_user_question 由适配器统一归一化为标准 question 契约；入参原样透传，不做裁剪) / EventToolResult (输出为工具原始输出，不做摘要；编辑工具经 metadata.files 携带统一 diff 供前端渲染 +N/-N 与补丁，缺失时回退纯文本；问答工具保留完整答案 payload 供前端结构化解析)
       • EventTurn (ended, completed/failed/cancelled)
           │
           ▼
5. 统一事件网关接入 (internal/app/events/ & internal/app/sessions/event_bus.go)
   - 将标准化事件以 channel="sessions", targetId=sessionID 封装并广播至平台统一事件网关
   - 溢出与断连可靠性闭环：缓冲满载承压时保底帧/流内容帧 100ms 入队等待，超限丢帧计数并按策略 kick 踢断该 bus 的 SSE（关键帧丢即踢、流内容帧每 8 次丢、累计每 64 次）；客户端 SharedWorker/主线程线程自愈重拨后带 lastEventId 重订，服务端按 `instances.ReplaySince` 环形重放补帧或推 resync 触发前端全量 history 重建；每帧写超时防 TCP 停滞；`/api/events/diagnostics` 暴露丢帧观测
           │
           ▼ (经 /api/events/bus/:uuid 单连接由前端 SharedWorker 跨标签页共享多路复用分发)
6. 前端执行引擎 (features/chat/execution/SessionEventStream.ts & rendering)
   - 消费 SSE 事件帧，更新 sessionLog 状态
   - 问答交互工具与统计折叠对话流（`SessionChatPanel` 使用 `MessageView display="all"`）：直接渲染用户气泡与助手 Markdown 答复（助手回复无边框），将助手消息间连续的思考块（settled `Final: true`、`DurationMs`）与工具调用按顺序聚合为默认折叠的 `.step-group`，折叠头部展示类别统计（`使用了 N 个 <类别>` 或 `思考 N 秒`，类别含 `技能` / `Shell` / `文件读取` / `文件编辑` / `搜索` / `网页获取` / `子任务` / `确认`），展开后通过 `1px` 左侧树形引导线渲染可进一步折叠的思考详情、`已加载技能 <name>` 及单行截断工具目标，点击明细支持一键打开 `TurnActivityDrawer` 查看完整输入输出与 Diff；思考与工具步骤均**不使用打字机流式输出**；底部待回答问答面板支持向下收起/展开，展开时限高并在内部滚动，避免面板过大挤压对话审阅区；答案在所有题目输出完成后于底部统一展示，解析 JSON 答案并以 1 2 3 序号每行逐项对应
   - 主对话流动态运行状态指示（MessageView kind-running）：保留基于 `deriveRunningAction` 的前端回退解析，并优先消费服务端 `TurnProjection` 推送的语义进度 `turn_progress`（`phaseLabel` 与步数进度，以纯文本单行截断展示）；过程明细按需抽屉 `TurnActivityDrawer` 仅从折叠组展开后的工具步骤触发（对话区底部不再常驻 `过程明细` 胶囊或完成后的底部控制条）。
   - Turn 级变更联动：服务端 `TurnProjection` 在 `TurnStarted` / `TurnEnded` 结合 `projects.Service.WorkspaceChangeStats` 采集工作区 Git 变更基线与净增量，通过 `turn_changes` 帧驱动 `FileSidebar` 静默刷新；本轮变更文件明细统一收纳于按需打开的 `TurnActivityDrawer` 内（支持点击跳转右侧工作区 Diff 视图），对话区底部不再常驻本轮变更文件条。
   - 服务端断线重连水合：SSE `SubscriptionSnapshot` 携带 `activeTurn`（在途 `inFlightMessage` 缓冲、当前 `progress` 与 `changes`），客户端入场或重连时立即水合。
   - 右侧面板整合为统一工作区面板（彻底移除「链路」Tab，文件树直接作为常驻 Tab 与打开的文件预览并列切换），由顶层 Tab 栏最右侧纯图标布局按钮统一控制显隐；在文件树中点击文件时新增/激活对应文件 Tab，关闭所有文件预览时自动切回文件树 Tab；外框总宽度恒定锁定，绝不占用或晃动主对话窗口宽度；操作按钮全面纯图标化。
   - 会话历史与实时 SSE 报文精简与非打字机准入：为消除巨量流式思考增量、超大工具输出及未识别事件（unknown）对平台性能与长连接稳定性的冲击，归一化裁减在**消息格式归一时**完成：各适配器的归一化出口（pi 解析器与历史读取、opencode 实时泵与历史读取、agy 归一化与转写解析、deepseek 帧/投影归一化与历史、builtin 实时发布与转写回放）统一经过契约层 `internal/core/agents/delivery.go` 的 `DeliveryGate`（`Admit` 逐条准入、`AdmitAll` 批量准入，内部调用 `BoundForDelivery` 对工具输出/输入执行 `MaxToolOutputSummaryBytes = 8 KiB` 裁剪）。仅放行对话正文（EventMessage）、**已完结的思考块（`EventThinking{Final: true, DurationMs}`）**、工具调用与工具结果（含 `ActionSkill` 技能加载类别）、权限确认（EventInteraction）、轮次状态（EventTurn）及生命周期/错误；未完结的思考流式增量（`!Final`）与 `EventUnknown` 在归一化阶段即被移除（`sessions/event_bus.go` 的 summary 订阅模式同样过滤非终态思考增量并对非问答工具输出正文截断至 `512B`，完整日志由 `TurnProjection` 承载并通过 `GET /turns/activity` 按需拉取）。内置 agent 的 LLM 上下文仍由转写库（TranscriptStore）中的完整记录重建，不受削减影响；分页由 `limit`/`before`（返回 `hasMore` 与不透明 `nextCursor`）承担，工作台首屏取最近 200 条并在顶部按需加载更早页，mention/repair 仅取 100 条尾部窗口；每页按用户消息边界对齐、`sequence` 从 1 重排，游标依赖 transcript 追加写；`includeImages=false` 时支持懒加载的适配器（opencode、builtin）清空内联 base64 并返回图片 URL，由 `GET /projects/{id}/sessions/{sessionId}/history/images/{imageId}` 按需读取，前端 `<img loading="lazy">` 渲染
   - Markdown 代码块复制按钮：结构由 `web/src/shared/markdown.ts` 输出，结构样式统一在 `web/src/shared/markdown-code.css`（在 `main.ts` 全局引入），点击委托统一在 `web/src/shared/markdown-code-copy.ts` 的 `handleCodeCopyClick`。所有 `.markdown-body` 表面（聊天、任务流）共用；表面如需自定义代码块配色（如聊天页的深色代码块），仅在其 scoped 样式中覆盖颜色，禁止再复制结构规则。
    - Markdown 通用排版（标题层级、列表符号、行内代码、引用、表格、链接）统一抽在 `web/src/shared/markdown-body.css`，同样在 `main.ts` 全局引入，为 `.markdown-body` 直接提供非 scoped 的默认排版；Tailwind preflight 会清零标题字号与 `ul/ol` 列表符号，任何新增的 Markdown 预览表面只要挂上 `.markdown-body` 即自动获得完整渲染，无需在组件内重复定义（聊天与任务流气泡原先的 scoped 重复规则已删除，仅保留深色代码块配色覆盖）。
    - 用户消息长文本折叠（`features/chat/rendering/FoldableUserText.vue`）：用户气泡正文默认只显示前 10 个**视觉行**，超出部分默认向上折叠，尾部提供「展开 / 收起」按钮。折叠高度按渲染后的实际行高（`lineHeight × 10`）与元素 `scrollHeight` 比对得出，自动换行按视觉行计数而非按换行符，并由 `ResizeObserver` 跟随气泡宽度变化重新测量；未超过 10 行不渲染按钮。历史回放与实时消息共用同一组件，提示词标签（`<Role>/<Flow>`）标签后的用户正文同样适用。
    - 右侧工作区文件面板一体化与快捷操作：文件树直接作为常驻 Tab 在右侧文件面板中展示，与打开的文件预览 Tab 并列切换，移除单独抽屉、浮动层与遮罩；顶层 Tab 栏右侧提供面板总开关；文件树基于 resolveProjectSafeDir 规范级联目录相对路径，完整支持任意层级的深层子目录懒加载展开；会话 Markdown 中的文件超链接点击时直接在文件面板中打开并自动展开面板，全链路支持项目内绝对路径识别、外部安全目录（/tmp、/var/tmp、Agent 数据目录）白名单安全放行、URL 编码解码与 Hash 行号剥离。
    - 工作区路径两形态契约（前导斜杠即语义，禁止在任何一层被吃掉）：文件预览链路上跑两种路径——**工作区相对路径**（`src/App.vue`，以项目/工作树根为基准）与**服务器绝对路径**（`/tmp/demo.py`、Agent scratch 目录等工作区之外的文件）。后端判定后者的唯一依据是 `resolveProjectSafePath` 里的 `filepath.IsAbs`（只有绝对路径才会去查 `isAllowedExternalPath` 白名单，相对路径一律 join 到项目根后 `file_not_found`），因此 `web/src/shared/utils/workspacePath.ts` 的 `normalizeWorkspacePath`（分隔符归一、重复斜杠压缩，**保留唯一前导斜杠**）与 `isAbsoluteWorkspacePath` 是唯一的归一化入口：`stores/workspaceDock.ts`（Tab 身份 key 也用它，`/tmp/a.py` 与工作区内的 `tmp/a.py` 不得撞 key）、`features/files/FileViewer.vue`（内容请求 `?path=` 原样带出前导斜杠）与 `api/files.ts` 均不得再写 `replace(/^\/+/, '')`。iframe 预览路由 `/files/preview/:ticket/*filepath` 用 **`%2F` 前缀**承载绝对路径（`/files/preview/<tk>/%2Ftmp/a.html`，Go 侧解出 `//tmp/a.html`、剥掉路由自身的一个分隔符即还原为绝对路径），**不用裸双斜杠**，避开反代 `merge_slashes` 合并重复斜杠。绝对路径 Tab 打上 `external` 标记（Tab 条「外部」徽标 + tooltip 全路径）并在预览面板**强制只读**（后端 `WriteFileContent` 本来就拒绝工作区外写入），文案「工作区之外的文件，仅供查看」由 `readonlyReason` 一路传到 `CodeView` 的只读徽标；`features/files/pathUtils.ts` 的相对链接解析只在**基目录本身是绝对路径**时保持绝对（外部 md/html 内部的相对链接），工作区相对基目录下前导斜杠仍按「项目根相对」解释（历史契约不变）。守卫：`web/src/tests/workspace-external-path.spec.ts` + `internal/app/projects/files_test.go` 的 `TestPreviewFile_ExternalAbsolutePath`。
    - 会话视口状态记忆（Session & Chat Viewport State Restoration）：通过 useViewportStore 独立记录每个会话主消息列的滚动条位置（scrollTop）与粘底状态（pinned）。当用户切换菜单、路由或切换 Tab 时，离开前自动固化当前视口状态（具备组件卸载虚假滚动事件过滤，防止记录 scrollTop=0）；再次切回该会话时：若此前处于非粘底状态（如翻看历史中间某段），无缝精确恢复到离开时的 scrollTop 与悬浮“跳至最新”状态，绝不无故强制重置滚到底部；若此前处于粘底状态或首次打开，则通过 double-rAF 等待异步排版就绪后平滑跟随最新内容，彻底根治 Tab 切换时对话界面默认滚动回顶部的问题。
    - 动态运行指示器与任务流状态：任务流状态统一采用「正在执行中…」，单 Agent 会话动态运行胶囊在无服务端 `turn_progress` 时回退「正在执行...」。
    - 源码选区划词批注与结构化 XML 封装（`features/files/CodeView.vue`、`features/chat/composer/ComposerCommentCards.vue`）：源码预览查看器（`CodeView.vue`）支持划选多行文本在末尾行号上展示 `+` 按钮，点击展开平滑嵌入且宽度上限为 300px 的行内批注面板输入说明或提问（避免弹窗移出视口）；提取文件路径、起止行号、代码片段与批注内容并注入会话输入框内顶部卡片托盘（`ComposerCommentCards.vue`），卡片固定 150px 宽并按「文件、代码摘要、描述」紧凑呈现（其中代码摘要展示两行），多张卡片并排展示并在溢出时启用横向平滑滚动条，支持快速移除及点击卡片反查定位代码行；消息提交时采用标准 XML 标签封装（`<CodeComment path="..." line="...">` 包含 `<Description>` 与 `<Snippet>`），与自然用户正文合并；对话流渲染层（`FoldableUserText.vue` / `MessageView.vue`）自动解析 `<CodeComment>` 并呈现为与输入区一致的 150px 紧凑卡片托盘，代码片段与描述提供两行缩略并支持鼠标悬停浮层展示完整内容（无需额外点击展开），点击头部可联动工作区面板平滑滚动至对应行号。
    - 会话输入区弹性高度（`features/chat/composer/ChatComposerFrame.vue` + `useComposerAutosize.ts`）：三处输入框（会话面板 / 新建会话 / 纯聊天与快捷助手）此前各自实现的输入外壳、自适应逻辑与提交快捷键分裂菜单收敛为单一组件，页面侧只保留插槽内容。高度为两态状态机：默认自适应态在 `minLines~maxLines`（会话面板与纯聊天 3~10、新建会话 5~10、快捷助手 compact 2~6）之间跟随 `scrollHeight`，上下限交由 CSS `min/max-height` 夹住，行数换算使用元素就绪后**实测行高**（外观层缩放根字号时「N 行」不失真）；顶部手柄拖拽转入手动态并解除高度上限（绝对边界 36~600px），**双击手柄复位**回自适应态。容器宽度变化由 `ResizeObserver` 触发重测（左侧菜单可拖宽会改变换行数却无任何输入事件）；KeepAlive 后台标签页读到的 `clientHeight === 0` 直接跳过写入，避免把输入框压成一条线。`#message-text` / `#first-message` 等选择器契约保持不变，契约测试见 `web/src/tests/composer-frame-autosize.spec.ts`
    - 新建会话联动工作区面板（`features/chat/composer/NewSessionPanel.vue`）：采用与 `SessionChatPanel` 同构布局并联动顶层统一工作区 `WorkspaceDockPanel`；头部支持「单 Agent 会话 / 团队协同会话」模式切换：单 Agent 模式支持配置具体 Agent 后端与模型，协同会话模式支持选择团队群组（实时呈现中控模型与专家成员）；提交协同会话时调用 `POST /api/groups/:id/collab-sessions`，自动创建群组任务与会话索引，并自动触发首次协同运行；重新选择关联项目或工作树时，自动清空已打开的文件预览标签、重置激活项为文件树，并驱动底层文件树自动重新拉取；支持在新建会话阶段直接划选代码生成批注卡片，首条消息创建会话时一并打包传递给 Agent。**关联项目与协同团队默认空值**：`initialProjectId` 只取路由（`props.projectId` / `route.params.projectId`），不回退「上次编辑过草稿的项目」；`watch(projects)` 与 `onMounted` 均不再自动选中 `projects[0]`，`onMounted` 也不再自动选中 `groups[0]`；路由不再指向项目时表单同步清空（KeepAlive 残留值不得留在空白入口上）；空值态**不加任何常驻文案**（placeholder 已表达未选），缺项由 `createBlockReason` 汇进发送按钮 title；`AppShell` 新建会话入口（左栏「新建会话」与 `Ctrl+N`）一律 `router.push({name:'session-new-global'})`，不再回落 `projects[0]`；项目行的「新建会话」（`ProjectTree` → `AppShell.openNewSession`）仍照常带入项目。**关联项目 / 工作树 / 协同团队 / 提示词 四个下拉一律 `el-select` + `el-option`**（`UiSelectMenu` 已在此退位）：下拉项呈现两行「主标题 + 次级说明（项目路径 / 工作树路径 / 团队中枢模型 / 提示词描述）」，收起态的触发器同排两者（`#label` 槽），提示词额外带 角色 / 流程 分类 chip；四个下拉均带 `fit-input-width`（浮层宽度 = 触发器宽度，不得撑宽）与 `popper-class="entity-option-popper"`（两行高度 / 选中软底 / 右缘勾选的 `.el-*` 覆盖只挂在这个认领类下进 `theme/element-tokens.css`，见 `docs/architecture/frontend-ui-system.md` §3.4）；支持输入即过滤（次级说明命中也保留）与命中高亮（`shared/composables/useSearchableOptions.ts` + `shared/textHighlight.ts`，先转义后插标记），键盘 ↑↓ / Enter / Esc 与「第一项默认活动」用 Element Plus 原生能力
    - 协同会话全链路集成（`features/chat/SessionChatPanel.vue`）：当会话分类 `session.kind === 'collab'` 时，主对话区无缝切换为协同群聊工作台（`CollabSessionChatView.vue`），右侧共享工作区完全复用 `WorkspaceDockPanel`，确保协同会话与普通会话的文件树浏览、Diff 审阅与尺寸调整体验 100% 保持一致。
   - 轮次结束时将会话状态恢复为 TurnIdle
```

---

### 2. 人机协同工具授权闭环流（Interactions Flow）

```
[ Agent 执行高危操作：命令执行 / 文件修改 / 提问 ]
                      │
                      ▼
1. 适配器层 (internal/providers/*)
   - 捕获后端的审批请求，构造 agents.PermissionRequest
   - 产生标准 EventInteraction (requested, 携带表单或权限载荷)
                      │
                      ▼
2. 会话领域层 (internal/app/sessions/)
   - 记录会话待处理交互项 (Interactions Snapshot)
   - 经 event_bus 广播至 SSE 事件流
                      │
                      ▼
3. 前端交互层 (features/chat/interactions/)
   - 收到 interactions 帧，交互队列挂起当前轮次
   - 在主界面弹出 Permission 审批卡片或 QuestionForm 表单
                      │
                      ▼
[ 用户点击“允许执行”或提交表单 ]
                      │
                      ▼
4. 传输与响应 (api/interactions.ts / mutate('POST'))
   - 调用 POST /api/projects/{id}/sessions/{sid}/interactions/permission/reply
   - 注入 CSRF 令牌发送审批结果 (once / always / reject)
                      │
                      ▼
5. 适配器解除阻塞
   - 适配器扩展接口 (PermissionReplier) 接收应答，通知 Agent 子进程恢复执行
   - 产生 EventInteraction (resolved, 带 id)，前端关闭弹窗
```

---

### 3. Web 终端交互与 PTY 全双工字符流（Terminal Flow）

```
[ 用户在左侧导航进入“终端”，或在工作区文件路径旁点击终端按钮唤出 800*500 悬浮终端窗口 ]
                         │
                         ▼
1. Web 前端 (features/terminal/XtermView.vue & ProjectTerminalModal.vue)
   - 初始化 xterm.js 实例并挂载 FitAddon
   - 滚动条自适应规则：覆盖注入 overflow-y: auto !important，未超出行数时不显滚动条，消除初始与 clear 后的突兀常驻，超出时展示精致细滚动条
   - 字体统一规范：全站终端字体默认与文件预览代码（CodeView 0.82rem，14px 基准下精准换算为 11.5px）完全对齐一致，支持用户在设置中自定义等宽字体并以平台统一字体作为默认与回退栈，切换时自动触发度量重校准与布局重排；
   - 键盘输入透传守护：绝不拦截 Escape 键关闭窗口，确保 Vim / Nano / 命令取消等快捷键原生直达 PTY
   - 浮动多终端并发与点击置顶：移除阻断性全屏黑色遮罩，窗口以 800*500 浮动展现，支持不同会话并发打开多个独立 Terminal；新窗口自动阶梯错开排布，各浮窗支持独立拖拽，点击任意窗口触发 bringToFront 自动提升 zIndex 置顶显示
   - 全局快捷栏集成：快捷工具栏（QuickAssistantLauncher）作为全局常驻容器，多终端最小化时分别缩小为对应的方形终端快捷按钮（>_），排在快捷助手按钮之后；若快捷助手未开启，终端按钮作为首项显示；点击立即还原并置顶；仅点击窗口关闭按钮（×）才真正退出终端并释放进程
   - 发起 WebSocket 连接: ws://host/api/terminal/ws/{serverId}?cols=80&rows=24&cwd={encodeURIComponent(path)}
                         │
                         ▼ (GET 请求带 Origin 与 Session Cookie)
2. 传输与同源防护 (internal/app/terminal/handlers.go)
   - 执行 checkSameOrigin 严格比对 Origin 与 Host 是否一致 (杜绝 CSWSH)
   - 校验 SessionCookie 鉴权
   - 解析并验证可选的初始工作目录 (cwd)，由 filepath.Clean 与目录有效性检查守护
   - 协议升级为 WebSocket 连接 (Upgrader)
                         │
                         ▼
3. 终端领域服务 (internal/app/terminal/service.go)
   - 本地模式：调用 core/platform 分配伪终端 (PTY)，优先读取用户配置的本地 Shell（支持自动探测的 Git-Bash、PowerShell 或自定义路径），若未配置则回退平台默认 Shell；若指定合法 cwd 则绑定 cmd.Dir，派生交互式 Shell 进程
   - 远程模式：解密 secretStore 凭据，建立 SSH Client Session
                         │
                         ▼
4. 双向全双工转发 Goroutines 与生命周期治理
   - Goroutine A：循环读取 PTY 字符流 ──► 写入 WebSocket ──► xterm.js 屏幕刷新
   - Goroutine B：循环读取 WebSocket 击键 ──► 写入 PTY 进程 stdin
   - 窗口伸缩：前端 ResizeObserver 捕获尺寸 ──► 发送二进制帧 ──► 调用 PTY.Resize()
   - 终端全局多窗口常驻保活（Persistent Project Terminal Modal）：Web 终端（ProjectTerminalModal）在主框架 AppShell 中全局挂载，支持任意页面随时唤出（快捷键 Alt+` 或工具栏按钮），支持多独立悬浮窗口、拖拽移动、缩放与多 Tab 切换。后台 PTY 与 SSH 会话在切换主视图时持续保持连接，不因页面路由改变而中断；关闭窗口或显式关闭 Tab 时安全销毁连接与清理资源。
   - Linux PTY 异步进程回收与杜绝僵死（Zombie / Defunct Reaping）：在 core/platform/unix 的 PTYSession 启动时派生专有异步回收协程（cmd.Wait()），并在 Close() 阶段执行优雅终止与等待同步闭环；不论是用户主动退出、断开连接还是进程被 kill，子进程退出状态均由内核及时消费，杜绝任何 <defunct> 僵死进程残留。
```

---

### 4. 纯 Chat 通用大模型流式对话流（Pure Chat Flow）

```
[ 用户在“Chat”分类下新建或进入模型对话 ]
                    │
                    ▼
1. Web 前端 (features/chat/quick/ + features/chat/pure/ChatComposer.vue + ChatEventBusClient.ts)
   - 通过全局快捷助手弹窗与组织中心 AI 助手对话通道发起对话，统一复用 pure/ 下的输入、模型选择与事件总线流式消费能力
   - 选用 OpenAI 兼容的模型配置 (model_id)
   - 发送文本及多张图片 (最大支持 32MiB 请求体)
   - 输入区 ChatComposer.vue 直接复用 Agent 会话输入区的共享外壳 ChatComposerFrame.vue（同一套边框、弹性文本域与分裂按钮：
     主半边发送/停止，右半边下拉选 Enter 或 Ctrl+Enter 发送），快捷助手紧凑态限 2~6 行并隐藏拖拽手柄，
     快捷键选择由 features/chat/composer/sendShortcut.ts 统一持久化，两个入口共用同一个提交键
                    │
                    ▼
2. 后端纯 Chat 服务 (internal/app/chat/)
   - 校验会话归属，存储用户消息记录
   - 委托 modelconfig 解析模型服务地址与 API Key
   - 调用 completer.go 发起带 context 的流式 HTTP 调用
                    │
                    ▼ (SSE 数据切分与事件总线分发)
3. 统一网关事件推送 (internal/app/events/ & internal/app/chat/service.go)
   - stream.go 以 SSE 格式逐块切分并持久化 Assistant 消息
   - 经 events.Manager 聚合至全局单一 SSE 管道 (/api/events/bus/:uuid，channel="chat")
   - 前端通过统一事件总线（UnifiedEventBusClient / SharedWorker）跨标签页复用单条长连接，主面板与快捷助手基于 chatId 动态订阅，消除每会话独立连接开销
   - 若对话无标题，触发 core/textutil/title.go 自动提炼标题并落库
```

---

### 5. 团队中心与多 Agent 协同流程工作树隔离调度流（Team Center & Flow Worktree Execution Flow）

平台将团队协同体系升级为「团队中心（Teams）」结合「项目协同会话（Collab Sessions）」：团队中心仅负责团队资产与专家角色定义，协同会话则是团队落地的唯一载体。实现了“定义团队成员库与中控大脑 → 在项目中创建协同会话并指定关联团队与 Git Worktree → 中控大脑带专属 Prompt 自主规划派发 → 专家 Agent 在物理隔离工作树中修改代码与自测”的全闭环：

```
[ 用户在团队中心配置专家成员与中控大脑设定，并在项目新建会话中发起协同会话（指定团队与 Git Worktree）]
                      │
                      ▼
1. Web 前端 (features/groups/CollabSessionChatView.vue)
   - 展现为团队协同 IM 群聊对话流与专家工作台
   - 经由统一事件网关（channel="tasks", targetId=runId）多路复用订阅流式事件，不再独占独立长连接
                      │
                      ▼
2. 团队领域服务与中枢引擎 (internal/app/groups/ & internal/app/tasks/flow/engine.go)
   - 提取协同总目标、团队中控模型与专属中控设定（OrchestratorPrompt）
   - 初始化 FlowRun（携带 group_id 与 worktree_id）与首条用户目标消息
   - 启动基于 Function Calling 工具驱动的 ReAct 自主调度状态机
                      │
                      ▼
3. 内置中控大脑规划与工具决策 (Orchestrator Step / FlowTools)
   - 动态装配群组专家成员清单（角色名、职责、执行后端、模型、系统提示词及历史会话 ID）
   - 将群组定义的 OrchestratorPrompt 作为【群组中控大脑角色设定与专属规范】注入系统上下文
   - 调用中控模型流式生成分析与规划，经 EventBus 广播打字机动画
   - 自主决策并发起标准 Function Calls 工具调用：
       • flow_dispatch_role: 指派角色执行（支持新建会话或传入 session_id 复用会话多轮连续对话）
       • flow_wait_session:  显式等待角色会话执行完毕并汇总结果
       • flow_ask_user:      遇到重大疑问或需人工确认时向群聊提问并挂起
       • flow_complete_task: 所有子任务合格且目标达成时提交最终报告
                      │
                      ├─────────────────────────────────────────┐
                      ▼                                         ▼
         【A. 纯推理型专家 (llm)】                 【B. 工作区 Coding Agent 角色】
         - 依赖 chat.Completer                     - 依赖 sessions.CreateInWorktree(projectID, worktreeID)
         - 携带角色设定与当前任务指令             - 在专属 Git 工作树目录中启动/复用 Agent 实例
         - 流式补全输出分析或设计方案             - 物理隔离代码变动，不污染主开发分支
                      │                                         │
                      └────────────────────┬────────────────────┘
                                           │
                                           ▼
4. 流程数据采集总线 (internal/app/tasks/flow/telemetry_bus.go)
   - 挂接各 Agent 会话事件流（PipeLiveStream），实时将流式增量推送到群聊前端
   - 两阶段状态机监听（Running -> Idle），会话结束时自动提取最终回复/错误摘要
   - 封装为结构化 TurnOutcome，以 tool 响应形式确定性回填给中枢大脑
                                           │
                                           ▼
5. 中枢大脑闭环评估与验收 (Orchestrator Evaluation)
   - 观察工具回传的角色执行产出，决定推进方向：
       • 需继续推进：调用 flow_dispatch_role 指派下一个角色或对同一角色继续追问
       • 目标圆满达成：调用 flow_complete_task 提交最终成果总结，标记 FlowRun 为 completed
       • 需用户决策：调用 flow_ask_user 挂起流程为 waiting_user
       • 达到最大步数上限 (默认 20 步)：自动挂起等待人工干预
                                           │
                                           ▼
6. 人机协同介入 (Human-in-the-Loop)
   - 用户在 IM 对话底部随时发言插话，作为最高优先级指令唤醒中枢大脑进入重规划
```

#### 5.1 群组任务融入项目会话与协同会话自动执行流（Collab Session Workflow）

平台支持在项目会话中直接创建与运行多 Agent 团队协同会话，将高阶中枢群聊与普通会话工作台同构融合，同时杜绝底层专家子会话对会话树的视觉污染：

```
[ 用户在新建会话面板切换为“团队协同会话”并选择群组，输入总目标 ]
                               │
                               ▼
1. Web 前端 (features/chat/composer/NewSessionPanel.vue)
   - 提取输入任务描述与选中的群组 ID (groupId)
   - 调用 api/groups.ts 的 createCollabSession(groupId, { projectId, worktreeId, title, prompt })
                               │
                               ▼ (POST /api/groups/:id/collab-sessions)
2. 传输层与群组领域服务 (internal/app/groups/service.go)
   - 校验群组成员与中控配置完整性
   - 自动创建 GroupTask 实体 (type="flow", status="active", 绑定项目与工作树)
   - 在 agent_sessions 登记平台中立索引行：
       kind = "collab", backend = "", instanceId = "group-<groupId>", native_session_id = "gt-<taskId>"
   - 立即调用 flowController.StartGroupRun 自动触发首次协同运行
   - 返回统一的 AgentSession 与 Task 实体
                               │
                               ▼
3. 前端会话 Tab 打开与同构渲染 (SessionChatPanel.vue)
   - 自动跳转并原地置换为协同会话 Tab（`openTabs.promoteNewSession` 携带 title 与 `kind: 'collab'`，同时将新会话同步注入 `sessionsStore` 本地索引缓存）
   - 检测到 `session.kind === 'collab'` 时，绕过单 Agent 专属的 `openSession` 与单 Agent 历史请求，消除 `unsupported_capability` 报错与 `disconnected` 误标
   - 主对话区同构渲染 `CollabSessionChatView.vue`，右侧工作区无缝复用 `WorkspaceDockPanel.vue`，保持左右双栏布局、文件树与代码预览体验完全一致
   - 顶部呈现中控大脑与专家成员芯片，实时监听任务事件网关 (`channel="tasks"`, `targetId=runId`，字段对齐 `envelope.eventType` 与增量 `chunk`)，断线重连（`onReconnect`）自动补齐增量消息
                               │
                               ▼
4. 底层专家会话静默执行、防挂起与隔离防污染 (internal/app/tasks/flow/)
   - 中控大脑通过 `flow_dispatch_role` 派发的 Coding Agent 专家会话在专属工作树中执行
   - **自动化子会话免挂起机制（Zero-Hanging Execution）**：
     • Prompt 级注入协同执行规范：严禁底层 Agent 调用提问类工具（如 `question`、`ask_user_question`）挂起等待，要求根据常识与工程规范自主决策推进，并在总结报告中呈现疑问；
     • 遥测总线双层自动解挂（`InteractionAutoReplier`）：`pipeLiveStream` 在实时流收到 `EventInteraction (InteractionRequested)` 时立即自动应答表单并批准权限；`CollectSessionTurn` 轮询中扫描挂起表单与权限并自动应答，杜绝子 Agent 进程卡死在无人交互界面上
   - `tasks.GetTaskSessionIDs` 自动联合查询所有协同流派生的底层 session_id
   - 左侧项目会话树默认过滤并隐藏这些专家子会话，防止会话列表爆炸
   - 用户如需审查专家执行细节，可在 CollabSessionChatView 中点击“查看专家会话”在模态窗中直接下钻检视
```

---

### 6. 平台级 Agent 诊断与模型快照流（Diagnostics & Model Snapshot）

- **诊断归属**：`GET /api/agent-backends/diagnostics` 是平台级接口。前端只在「平台设置 → Agent」中展示：每张 Agent 卡片内提供可折叠诊断详情，`warning` / `error` 默认展开。项目设置不再读取诊断，也不再展示 machine service 提示。
- **模型持久化与治理**：`internal/app/agentmodels` 管理平台级模型快照与治理。`agent_models` 保存每个 backend 的模型行（含 `enabled` 开关、显示名称、上下文上限等个性化配置，并以 `name_customized` 区分用户自定义名称与后端同步名称），`agent_model_catalogs` 保存最后同步时间；唯一索引为 `(backend, model_id)`。
- **读取**：`GET /api/agent-backends/{backend}/models` 只读数据库，不调用 Agent；Agent 离线时仍返回上次成功快照。从未刷新返回 `models: []` 与 `updatedAt: null`。
- **手动刷新与增量合并**：`POST /api/agent-backends/{backend}/models/refresh` 调用适配器 `ListModels(ctx, "")`。刷新采用**增量差量合并（Upsert/Merge）算法**：保留用户已配置的启用/停用状态、用户自定义名称与上下文限制；未被用户自定义的名称会跟随后端最新名称更新（pi 无实例时通过短生命周期 RPC 读取带显示名称的目录），补充/更新后端新模型或属性，清理已废弃模型。刷新失败保留旧快照；空结果清空模型但更新同步时间。
- **模型配置修改与启用/停用**：`PATCH /api/agent-backends/{backend}/models`（支持带 `/*model` 或请求体指定 `modelId`）支持更新指定模型的启用状态、自定义名称、上下文上限 Token 限制及多模态图片输入支持。`PUT /api/agent-backends/{backend}/models/enabled` 提供全量启用/清空，供 Agent 设置页一键全选/清空使用。前端 Agent 设置页提供按名称搜索、已启用优先排序、快捷启停 Checkbox 与模型编辑表单。
- **下游消费端过滤**：工作台会话模型选择器（`ModelSelect.vue`）与计划任务表单（`TaskFormPage.vue`）自动过滤 `enabled: false` 的模型，只向终端用户展示已启用的模型；若历史选中的模型被停用，选择器平滑回退至首个可用模型。
- **刷新失败可观测性**：HTTP 响应只给稳定错误码（`model_list_failed` / `service_not_running` / `unsupported_capability`），适配器返回的底层原因（例如 deepseek 共享宿主启动超时）在服务端日志以 `agent models: refresh <backend> failed: ...` 记录并做密钥脱敏；排障时先看这条日志，不要只看 access log 的 502。
- **deepseek 宿主启动预算**：deepseek 的刷新会懒启动共享 `dsh` 宿主，启动超时默认 30s（`dsh` 自身打印 launch URL 实测 4.9~5.3s，因此不可下调到秒级；可用 `DEEPSEEK_STARTUP_TIMEOUT` 覆盖）。参见 `docs/agent-compatibility.md` 的 deepseek transport 小节。
- **刷新策略**：无 TTL、无后台刷新、无轮询、无定时任务。只有运维员在 Agent 设置页点击“刷新”才会同步。空目录表示平台级/后端默认作用域，不考虑项目目录级模型配置。
- **边界**：Agent 模型属于各 Agent 后端的模型字典，支持平台级启停与配置覆盖；平台「模型」设置中的 OpenAI 兼容模型服务保持独立，服务于纯 Chat 对话。
- **引擎与后端策略控制（统一单一数据源）**：单轮/协同最大步数与助手平台工具开关统一收敛至平台引擎配置：`PUT /api/settings/engines/steward`（`enablePlatformTools` 真正门控 `chat.Service` 的平台管理工具注入）、`PUT /api/settings/engines/coder`（`maxSteps`，动态注入内置 Agent `builtin`，Descriptor 默认 30 步、支持 `-1` 解除限制）、`PUT /api/settings/engines/orchestrator`（`maxSteps`，动态注入 `tasks/flow.Engine` 协同调度轮数），已退役曾被前者覆盖失效的冗余端点 `PUT /api/agents/{backend}/max-turn-steps`；后端是否支持空闲断开时长由 Descriptor `supportsIdleTimeout` 能力元数据驱动渲染，前端禁止硬编码后端 ID。

---

### 7. 平台级 Agent 全局系统提示词流（Global Agent System Prompt / AGENTS.md）

```
[ 设置 → Agent → 全局设置 (编辑并保存系统提示词) ]
                       │
                       ▼
1. 平台设置 (internal/app/settings)
   - 权威落盘：直接写入平台数据目录 dataDir/AGENTS.md，数据库 settings 表持久化双重保障
   - 跨平台普通文件同步：以标准安全写入（非软链接，彻底杜绝 Windows 1314 特权限制）同步写入 OpenCode 全局路径 ~/.config/opencode/AGENTS.md
   - REST 接口：GET /api/settings/agent-general 与 PUT /api/settings/agent-general
                       │
                       ├──────────────────────────┬──────────────────────────┐
                       ▼                          ▼                          ▼
2. OpenCode 适配器 (opencode)             3. Pi 适配器 (pi)             4. DeepSeek 适配器 (deepseek)
   - 机器级守护服务内建 Watcher 自动热重载   - 启动 RPC 子进程时参数追加：  - 派生 dsh 进程时环境变量注入：
   - 原生监视 ~/.config/opencode/AGENTS.md   `--append-system-prompt`       `DSH_AGENTS_HOME=<dataDir>`
   - 会话创建与消息流零代码侵入            指向数据目录 AGENTS.md 文件      - dsh 原生直接加载数据目录指令
                       │                          │                          │
                       └──────────────────────────┴──────────────────────────┘
                                                  │
                                                  ▼
5. 会话工作台与主对话流（高信噪比与零注入风险保证）
   - 系统提示词直接进入各 Agent 内核最高优先级系统级上下文（System / Harness Instructions）
   - 会话创建与轮次调度零代码侵入，主对话流（用户消息气泡、历史记录回放）100% 保持纯净，绝无拼接与泄露
```

---

### 8. 快捷助手漂浮对话流（Quick Assistant Flow）

```
[ 设置 → 外观 → 开启“显示快捷助手漂浮按钮” ]
                    │
                    ▼
1. 平台设置 (internal/app/settings)
   - 读写 settings 表 quick-assistant.config，默认关闭
   - GET/PUT /api/settings/quick-assistant
                    │
                    ▼
2. 主框架 (web/src/features/workspace/AppShell.vue)
   - 开关开启时挂载 QuickAssistantLauncher
   - 左侧导航栏（`UnifiedLeftNav`）可通过顶栏折叠按钮或 `Alt+1` 收折/展开，收折后不保留窄边工具栏，仅在视口左上角固定悬浮展开按钮（`.left-restore-fab`）；「最近（跨项目）」分组支持折叠/展开并持久化至 `localStorage`
   - Markdown / HTML / PlantUML 预览界面与知识库工作台（`MarkdownPreview`、`KnowledgeWorkspacePage`、`HtmlPreviewModal`、`PlantumlArtifactView`）去掉多余留白与限宽，铺满可用容器空间
   - 工具栏呈现为横向方形按钮组，默认在视口右上角贴边固定，上下左右无边距限制且支持自由拖拽到界面任意位置，默认半透明，鼠标悬停完全显示；位置独立持久化
                    │
                    ▼
3. 弹窗 (features/chat/quick/QuickAssistantPanel.vue)
   - 弹窗位置与工具栏完全解绑，支持按住 Header 在视口内自由拖拽定位（带 12px 边界保护与独立持久化）
   - 以 480×600 打开所选助手的对话弹窗；每次打开（含切换助手）都进入新的空白对话草稿
   - 首条消息发送时才在助手分组内创建会话记录，避免产生空会话；关闭再打开不会恢复上一次会话
   - Header 操作区支持最近 5 条对话下拉选择切换与开启新对话；历史会话由用户在下拉中自行选择
   - 显示所选助手的名称、图标与专属模型，独立 quickAssistant store
                    │
                    ▼
4. 纯 Chat 领域 (internal/app/chat)
   - 助手具备默认模型、系统提示词、自定义图标和浮窗配置
   - 新建对话在指定助手下创建，系统提示词隐式注入模型上下文且不污染消息列表
   - 彻底解除历史固定分组锁定限制，所有助手平级可管理
   - 主 Chat 页面与弹窗各自维护 SSE 流，互不关闭
```

### 9. 提示词润色辅助流（Prompt Polish Flow）

- **内置润色助手与基线保护**：平台内置 `SystemKey = "prompt-polish"` 的「提示词润色助手」（`EnsureBuiltinGroups` 在启动时幂等确保其存在，预置 `DefaultPromptPolishSystemPrompt` 作为默认指令基线，禁止删除并在组织中心标记「系统内置」）；用户可微调其系统提示词或通过 `POST /api/chat-groups/:id/reset-prompt`（编辑弹窗「恢复默认提示词」）一键重置为内置基线，不允许将提示词润色切换到其他自定义 AI 助手。
- **全局配置与双向联动**：在「设置 → 外观 → 快捷助手」下方通过 `GET/PUT /api/settings/prompt-polish` 控制全局启用开关（`enabled`）与模型选择（`modelId`，经 `PromptPolishModelAccessor` 与内置润色助手 `DefaultModelID` 读写同一数据源）；未开启或未选择模型（`modelId=0`）时会话输入框不渲染润色按钮。
- **前端交互**：`PromptPolishButton.vue` 以纯图标按钮挂载于 `NewSessionPanel.vue` 与 `SessionChatPanel.vue` 输入区域底部动作栏的发送按钮左侧（输入框为空时禁用）。当已有会话存在历史消息时升级为分割下拉按钮：主按钮直接润色（不带上下文），下拉菜单提供「附带当前会话信息润色」。点击后以 `el-popover` 紧凑悬浮卡片形式在按钮上方展开并自动发起首轮润色；支持底部微调追问、`Esc`/取消销毁，点击「确定」后将最后一轮助手回复覆盖回主输入框。
- **会话上下文提取与裁剪**：`polishContext.ts` 提取「会话名称 + 首轮用户输入 + 最后一轮用户输入（单轮去重） + 最后一轮助手回复」，自动折叠超过 10 行的代码块并在超长（> 800 字）时保留首尾各 400 字摘要。
- **无状态流式接口**：前端经 `api/client.ts` 的 `streamPost` 调用 `POST /api/chats/ephemeral/stream`（支持可选 `context` 字段；后端将首条 user 消息重写为 `<raw_prompt>` 包裹形态，带上下文时先给出 `<conversation_context>` 隔离块并声明「仅作背景、不作答案」），后端 `chat.Service.StreamEphemeral` 固定路由到内置 `prompt-polish` 助手读取其默认模型与系统提示词并直接流式返回，不落库且不污染快捷助手历史。

---

### 10. 服务代理与 ContextPath 动态分发流（Service Proxy & Gateway Flow）

```
[ 客户端访问 http://host:port/proxy/:alias/*subpath ]
                           │
                           ▼
1. 传输路由编排 (internal/transport/http/router.go)
   - 路由优先命中 /proxy/*any，先于 SPA 静态回退 (NoRoute) 处理
   - 检验尾部斜杠：若为裸别名 /proxy/:alias，返回 301 永久重定向至 /proxy/:alias/，确保相对资源正常解析
                           │
                           ▼ (免登录公开直连，数据面无 Session 校验)
2. 动态网关分发器 (internal/app/proxy/gateway.go)
   - 提取 alias，自 service/repository 查找匹配且处于 Enabled 状态的代理规则；不存在或未启用直接返回 404
   - 分支 A：静态目录 (directory)
       • 防穿越与隐含文件隔离：目标路径由 paths.Resolve 规范化绝对路径，并经由 safeStaticFS 阻断符号链接逃逸与敏感点文件/目录（如 `.git`、`.env`，仅放行 `.well-known`），清除写入截止时间以支持大文件下载
       • 默认索引与目录树：目录下有 index.html 则直接渲染；无 index.html 则自动生成安全文件树浏览列表，支持直接点击下载
   - 分支 B：端口反代 (port)
       • WebSocket 升级侦测：若标头包含 Upgrade: websocket，清除连接截止时间、剥离平台认证凭证（`platform_session`、`platform_csrf` Cookie 与 `X-CSRF-Token` 头，同时保留第三方自身 Cookie）并重写转发头后通过 c.Writer.Hijack() 升级原生 TCP 连接，全双工双向 io.Copy 透传 (满足 Vite/Webpack HMR)
       • HTTP 反向代理：清除响应写入截止时间并启用即时流式 Flush（支持 SSE），剥离平台 `platform_session`/`platform_csrf` Cookie 与 `X-CSRF-Token` 防同源站点凭证泄漏至上游第三方服务，通过 httputil.ReverseProxy 透明代理至 127.0.0.1:<target_port>，自动剥离 /proxy/:alias 前缀并追加 X-Forwarded-Prefix: /proxy/:alias
                           │
                           ▼
3. 控制面治理 (internal/app/proxy/handlers.go & web/src/features/proxies)
   - 代理管理接口 (/api/proxies) 强制继承 RequireSession 与 RequireCSRF 双提交防护
   - 支持实时连通性探测 (net.DialTimeout 200ms 检测回环端口是否处于监听状态)
   - 前端提供一键在新标签页打开、剪贴板一键复制链接、在线状态徽标与开关启停
```

---

### 11. 桌面应用多连接并发与独立透明代理流（Desktop Multi-Connection & Proxy Pool Flow）

```
[ 用户启动桌面客户端 / 顶栏切换或管理多服务连接 ]
                         │
                         ▼
1. 桌面壳主进程与懒加载启动 (desktop/src/main/index.ts)
   - 执行单实例互斥锁判定 (requestSingleInstanceLock)，防多进程竞争；
   - 读取 ConnectionStore（activeId / openIds / shortcutConnectionId），启动时仅对 activeId 执行 ensureConnectionReady()
     按需拉起本地 Sidecar（若为 local）及专属代理端口，其余 openIds 留在顶栏呈待加载态，点击后再按需拉起；
   - 触发全局快捷键 Alt+E / Alt+T 或托盘菜单时，按 shortcutConnectionId 静默按需拉起对应代理与窗口，不打扰主窗口视图。
                         │
                         ▼
2. 独立透明代理池与 WebContentsView 隔离 (proxy.ts + window-manager.ts)
   - ProxyManager 为每个已激活连接分配独立 127.0.0.1:0 回环端口（ConnectionProxy），各连接静态托管 web/dist 并透传 /api、/proxy、/mcp 与 WebSocket；
   - WindowManager 主窗口全高承载当前激活连接视图（已移除退役的 36px 顶部 shell.html），通过 Map<connId, WebContentsView> 维护视图池，每个视图使用独立 partition: 'persist:conn_<id>'；
   - 切换顶部标签或打开新连接仅切换 WebContentsView 显隐与布局，绝不停止本地 Go 服务或切断其他连接的 SSE/WS 长连接；
   - 会话内点击终端按钮时主进程通过 event.sender.id 反查所属 connId，打开或追加到该连接专属的独立终端窗口（Map<connId, TerminalWindowEntry>）。
                         │
                         ▼
3. 渲染进程适配与运行态上报 (shared/desktop.ts & ConnectionSettings.vue & AppShell.vue)
   - 后端业务 Store（openTabs / auth / UnifiedEventBusClient）保持纯单后端模型不变，依赖独立端口与独立 partition 实现 Cookie / CSRF / 状态物理隔离；
   - useDesktopConnection() 依据主进程按视图下发的 selfConnectionId 判定自身连接类型（isLocal），避免多连接切换串扰；
   - AppShell.vue 在桌面端防抖（300ms）上报运行中会话数与待确认交互数，驱动顶栏非聚焦标签的后台状态角标。
```

---

### 12. 用户认证鉴权与本机免命令行首次初始化流（First-Run Localhost Setup & Auth Flow）

```
[ 平台首次启动且数据库未配置密码 ]
                 │
                 ▼
1. 访问来源探测 (internal/app/auth/handlers.go)
   - 客户端访问 GET /api/auth/session
   - 服务端提取底层 TCP 连接 remote address (c.Request.RemoteAddr) 并校验 net.ParseIP().IsLoopback()
   - 若 !authenticated 且 !passwordConfigured 且 isLoopback:
       • 响应 sessionResponse 携带 { authenticated: false, needsSetup: true, csrfToken: "..." }
   - 若来自非本机（外部网络/公网）：
       • needsSetup 保持 false，绝不向外部网络泄漏系统未初始化的脆弱状态
                 │
                 ▼
2. Web 前端渲染 (views/LoginView.vue & stores/auth.ts)
   - Auth store 解析 session 响应，检测到 needsSetup === true
   - 页面自动切换为“首次平台密码初始化”引导模式（提示：检测到首次在本机启动，请设置初始访问密码）
   - 表单呈现“设置平台密码”与“确认密码”两个输入框，前端校验两次输入一致性
                 │
                 ▼ (用户点击“设置密码并登录”，经 client.ts 自动注入 X-CSRF-Token)
3. 首次密码持久化 (POST /api/auth/setup)
   - 传输层 RequireCSRF 中间件执行 Double-Submit 校验
   - handler 再次强制校验 isLocalClient(c)，非本机直接 403 Forbidden (local_access_only)
   - 校验密码非空与原子防重 (若已设置过立即返回 409 Conflict password_already_set)
   - 执行 Argon2id 哈希持久化 (auth.SetPassword)
   - 自动登录闭环：直接为当前连接创建会话 (s.sessions.Create)，植入 Session Cookie 并签发新 CSRF Token
                 │
                 ▼
4. 前端状态流转
   - 接收到已认证的 sessionResponse (authenticated: true)
   - Auth store 状态更新为已登录，路由无缝跳转至主工作区 (home)
   - 命令行 platform set-password 保留作为无浏览器/无头服务器运维的兼容兜底
```

---

### 13. 全平台统一事件总线与跨标签页连接收敛体系（Unified Event Bus & SharedWorker Architecture）

针对浏览器对同域名并发长连接限制（最多 6 个）导致的“长连接过多引发页面假死/请求挂起”顽疾，平台在传输层构建了全局统一的事件网关体系，彻底消灭分散的烟囱式长连接：

```
【多标签页浏览器环境】                                               【服务端传输与领域层】
 ┌──────────────────────────────────────────────┐                ┌───────────────────────────────┐
 │ 标签页 A (Tasks)   标签页 B (Chat/Session)    │                │ 领域服务                      │
 │      │                  │                    │                │ (sessions / chat / tasks)     │
 │      └────────┬─────────┘                    │                └──────────────┬────────────────┘
 │               │ 内部消息通道 (MessagePort)     │                               │ 内部发布领域事件
 │               ▼                              │                               ▼
 │ ┌──────────────────────────────────────────┐ │                ┌───────────────────────────────┐
 │ │  SharedWorker 共享线程                   │ │ 全浏览器唯一   │  全局统一事件网关             │
 │ │  (event-bus.worker.ts)                   │ │   SSE 长连接   │  (internal/app/events/)       │
 │ │  - 维持唯一直连长连接                     │◄╞═══════════════╡│  - 维护 clientBus 映射        │
 │ │  - 跨页合并订阅 / 去重广播                │ │  (/api/events/ │  - 统一动态订阅 / 退订中枢    │
 │ └──────────────────────────────────────────┘ │   bus/:uuid)   └───────────────────────────────┘
 └──────────────────────────────────────────────┘
 ┌──────────────────────────────────────────────┐                ┌───────────────────────────────┐
 │ 控制台终端面板 (Terminal Pane)                │ 专用独立 WS   │  PTY 终端管理器               │
 │ (按需开启，关闭即销毁)                        │◄══════════════╡│  (/api/terminal/:id)          │
 └──────────────────────────────────────────────┘                └───────────────────────────────┘
```

- **核心架构原则**：
  1. **终端物理隔离**：控制台终端（PTY）包含高频 ANSI 控制字符与流式键盘输入，维持独立的物理 WebSocket，严防海量终端日志阻塞业务指令与推送通道。
  2. **下行统一多路复用**：除终端外的所有业务状态推送（工作台会话 `sessions`、纯对话 `chat`、协同流程任务 `tasks` 及系统通知 `system`），全部多路复用收敛到单一 SSE 管道：`GET /api/events/bus/:uuid`。
  3. **前端 SharedWorker 跨页单连接共享**：前端引入 `web/src/shared/events/event-bus.worker.ts`。无论用户在浏览器中打开多少个标签页，整个浏览器进程与后端**始终只保持 1 条 SSE 物理连接**；各标签页通过 `MessagePort` 接入该 Worker，由 Worker 实现跨页订阅合并去重与精准消息分发。
  4. **优雅降级（Graceful Degradation）**：针对不支持 SharedWorker 的特殊无痕模式沙箱或 Vitest 测试环境，前端自适应降级为单标签页主线程直连，对外保持 100% 相同的前端调用契约。
  5. **统一信封协议（EventEnvelope）**：下行数据统一格式：
     ```json
     {
       "busId": "bus-uuid",
       "channel": "sessions" | "chat" | "tasks" | "system",
       "targetId": "s1" | "1024",
       "eventType": "delta" | "status" | "turn" | "interactions" | ...,
       "timestamp": 1700000000000,
       "payload": { ... }
     }
     ```
  6. **安全规范对齐与轻量快照重连（策略 A）**：
     - 动态订阅/退订接口（`POST/DELETE /api/events/bus/:uuid/subscriptions`）保持在主线程通过 `client.ts` 的 `mutate()` 发送，严格受 CSRF 传输层双提交令牌与 Session 会话保护。
     - 当客户端因网络波动重连成功时（触发 `reconnected`），各业务 Store 对当前正处于激活展示态的实体（如当前会话、当前流程任务）主动调用现有 HTTP GET 接口刷新一次全量快照，实现零后端内存堆积的高可靠断线自愈。
  7. **废弃旧路由与私有流（零兼容包袱）**：
     已彻底废除并物理移除原各自烟囱式构建的私有总线、单点长连接端点与死代码：
     - 原会话单点事件流与总线：`GET /projects/:id/sessions/:sessionId/events`（及 `StreamSession`）、`/api/events/:uuid`、`/api/events/:uuid/subscriptions`
     - 原纯对话单点事件流与私有总线：`GET /chats/:id/events`（及 `StreamChat`）、`internal/app/chat/event_bus.go`、`/api/chat-events/:uuid`、`/api/chat-events/:uuid/subscriptions`
     - 原协同流程任务端点：`/api/tasks/flows/:runId/events`
     - 前端死代码：彻底清理废弃的 `sessionEventsPath` 与 `chatEventsPath`，长连接推送完全收敛至单长连接网关 `/api/events/bus/:uuid`

---

### 14. Git Worktree 并行开发与工作区作用域流（Git Worktree Flow）

```
 [ 项目设置弹窗：ProjectSettingsDialog ]
                 │
                 ▼
 1. 项目设置 (internal/app/projects/worktree.go)
    - GET  /api/projects/:id/worktrees
    - POST /api/projects/:id/worktrees  { branch?, baseBranch?, commit?, path? }
    - DELETE /api/projects/:id/worktrees/:worktreeId
    - 默认目录：<项目父目录>/<仓库名>-worktrees/<branch-slug>
    - 创建：git worktree add -b <branch> <path> <base/commit>（支持基于分支或通过 Commit ID 创建，基于 Commit ID 时若留空分支名自动派生 wt-<shortHash>；分支名支持 git 接受的任意 UTF-8 名称并透传 git 错误，校验口径见第 3 节 projects/ 模块）
    - 移除：先校验脏工作区 → StopProjectWorktreeInstances → git worktree remove
    - 分支保留，工作树记录删除
                 │
                 ▼
 2. 会话创建 (POST /api/projects/:id/sessions, worktreeId 可选)
    - sessions.CreateInWorktree
    - instanceForBackend 按 (projectId, backend, worktreeId) 精确复用实例
    - 无实例时 instances.StartInWorktree → 经
      ProjectDirectoryResolver.ResolveWorktreeDirectory 取得规范化目录
    - agent_instances.worktree_id / agent_sessions.worktree_id 同时落库
                 │
                 ▼
 3. 会话内文件与 Git 面板
    - 所有文件/Git/预览接口接受可选 ?worktreeId=
    - projects.workspaceRoot 统一解析作用域：0 = 主工作区，非 0 = 工作树
    - 预览 Ticket 保存 projectId + worktreeId，跨作用域无法复用
    - 分支切换成功后同步 project_worktrees.branch
                 │
                 ▼
 4. 前端状态
    - stores/worktrees.ts 按项目缓存工作树，创建/移除同步刷新
    - NewSessionPanel 仅对 Git 项目展示“工作树”选择，草稿保存 worktreeId
    - SessionChatPanel 以 activeSession.worktreeId 作为文件/Git 面板作用域
    - ProjectTree / ProjectSessionItem 展示工作树分支标签
```

**边界与语义**：
- 工作树只能在 Git 仓库根目录创建；项目子目录不算仓库根。
- 自定义目录必须是绝对路径、位于项目工作区之外、目标不存在。
- 移除工作树会停止其运行实例；历史会话仍保留索引，但续接会返回 `worktree_unavailable`。
- 项目解除登记只删除平台记录与工作树记录，磁盘上的项目目录与工作树目录均保留。

---

### 15. 消息渠道与个人微信（iLink Bot）双模双向交互流（Message Channels Flow）

```
 [ 组织中心 -> 消息渠道 (/org/channels, ChannelListView.vue) ]
                  │
                  ├── 1. 双模目标绑定与单渠道上下文配置 (internal/app/bot/)
                  │      - 模式 A (assistant)：绑定 AI 助手 (ChatGroupID) + 可选模型覆盖 (ModelID)；沿用该助手自身提示词与平台工具策略，无额外 Bot 引擎配置
                  │      - 模式 B (agent)：绑定项目 (DefaultProjectID) + 可选 Git 工作树 (WorktreeID) + 角色 (PromptID / SystemPrompt) + 内置 Agent (由组合根注入 defaultAgentBackend) + 可选模型 (AgentModel)
                  │      - 每渠道独立配置投递参数：Typing 心跳 (TypingIndicator)、自动通知 (AutoNotify)、回复分片上限 (MaxReplyLength)
                  │      - 兼容重定向：历史路由 /engines/bot 重定向至 /org/channels
                  │
                  ├── 2. 渠道建立与微信扫码授权
                  │      - POST /api/bot/channels 落库渠道定义（此时不预建对话或会话）；提交后可立即发起 /ilink/bot/get_bot_qrcode 扫码授权
                  │      - 扫码确认后落库 BotToken/AccountID 并启动 Listen 长轮询（GET/PUT /ilink/bot/getupdates 持久化游标，errcode=-14 自动标记 expired）
                  │
                  ├── 3. 单渠道入站串行调度与 /new 轮转 (internal/app/bot/)
                  │      - 按渠道单写串行队列消费入站文本（From != AccountID 防自回环），持久化 (channel_id, external_user_id) 的 context_token
                  │      - 快捷命令：/help、/whoami、/new（及 new、新建会话、/reset；亦可经 POST /api/bot/channels/:id/new 轮转）
                  │      - assistant 模式：首条消息懒创建 Chat (source="bot", bot_channel_id=channel.ID) 并绑定 ChatID；后续续用该对话经 chat.Service.SendAndWait 推理；该类 BOT 对话从快捷助手与助手常规历史列表中物理隔离，仅渠道抽屉通过 ?source=bot&channelId= 检索
                  │      - agent 模式：首条消息懒创建 builtin AgentSession (source="bot", bot_channel_id=channel.ID, permission_mode="auto") 并绑定 ActiveSessionID；首条真实消息自动拼装 <Role name="..."> 提示词块；后续复用意图并按需 Continue 恢复；通过 sessions.WaitTurn(AutoResolveInteractions: true) 默认自动放行交互并提取摘要
                  │
                  └── 4. 出站清洗与项目侧边栏标识
                         - SanitizeOutput (Markdown -> 纯文本) + SplitMessage (<=MaxReplyLength 按段切分) -> ilink SDK 带 context_token 逐条回复
                         - agent 模式创建的 BOT 会话在项目工作台 ProjectSessionItem.vue 展示 `BOT` 分类徽标，支持一键跳转至对应项目会话页
```

### 16. 统一 MCP 管理网关与轻量级智能体记忆流（Unified MCP Hub & Agent Memory Flow）

```
 [ MCP 管理 (/mcp/*) ]                            [ 组织中心 -> 记忆库 (/org/memories) ]
                  │                                                │
                  ├── 1. MCP 聚合接入与网关暴露 (internal/app/mcp/)  └── 2. 长期记忆服务与混合检索 (internal/app/memory/)
                  │      - 内置 Provider (KindBuiltin="internal")          - global / project 作用域隔离与脱敏存储 (memories 表)
                  │        + 外部 stdio/http 服务 (mcp_servers 表)         - 纯 Go SQLite BLOB float32 向量 + CJK/ASCII 混合检索
                  │      - 统一对外网关：/mcp (Bearer Token 鉴权)            （未配 Embedding 模型时自动降级关键词+重要度排序）
                  │        及 CLI 桥接：platform mcp-stdio（-url 桥接 HTTP 网关） - 内置 MCP 工具：memory_{search,get,save,update,delete}
                  │      - 外部 Agent 接入：OpenCode / Pi (MCPConfigSyncer)     - 可配自动召回 (AutoRecall Top-K 注入系统上下文)
                  │        与 Antigravity / ACP (会话级自适应注入 HTTP 或 stdio)  与每轮结束异步提炼 (AutoExtract 有界队列去重入库)
                  │
                  └── 3. 多端消费与作用域过滤
                         - 编码 Agent（builtin + opencode/pi/agy）：默认全量自动挂载已启用 MCP（外置工具在 confirm 模式触发审批）
                         - AI 助手（chat_groups）与 BOT 渠道（bot_channels）：通过 enable_mcp 与 enabled_mcp_servers 按需勾选过滤
```

### 17. 知识库沉淀与 AI 整理闭环（Knowledge Base & Organizer Flow）

```
[ 会话收集（MCP） ]                     [ 知识库工作台 (/knowledge/:kbSlug) ]
                 │                                            │
                 ├── 1. MCP 读写闭环 (knowledge/mcp_provider.go)
                 │      - 注册内置 MCP 模块 knowledge，暴露 knowledge_save_to_inbox（写入）与 knowledge_read（一次性读取全文）
                 │      - 仅用户明确指令时触发，生成 YYYY-MM-DD-<slug>.md 与 Frontmatter 写入 inbox/
                 │                                            │
                 ├── 2. 磁盘真相源与数据库同步 (internal/app/knowledge/)
                 │      - SQLite knowledge_bases 存库清单，文档与子目录以 <dataDir>/knowledge/<slug>/ 为唯一真相源
                 │      - 增删改库时自动同步根目录 AGENTS.md（含库清单、归档规范、安全边界与记忆抑制规则）
                 │      - projects.EnsureSystemProject 注册隐藏系统项目 (system_key='knowledge')
                 │                                            │
                 └── 3. 人工维护与右侧 AI 整理侧栏 (features/knowledge/)
                        - 树形目录 CRUD、跨库移动归档、预览/源码双视图（MarkdownPreview + CodeView）
                        - 右侧 AI 整理侧栏固定绑定隐藏系统项目与内置 Agent，复用标准会话组件
                        - 轮次完成或触发 turn_changes 时静默刷新左侧知识库计数与当前目录树
```

---

