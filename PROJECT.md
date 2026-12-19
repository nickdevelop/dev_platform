# dev_platform 项目架构与技术规范

本文档是 `dev_platform` 项目的权威整体架构与实现设计描述。后续开发人员及 AI 助手在理解项目、检索功能代码、新增需求或进行架构重构时，**必须以本文档为准**。当需求发生变化、新增业务功能或发生架构调整时，**必须同步更新维护本文档**。

---

## 一、项目定位与核心能力

`dev_platform` 是一个面向团队和个人开发者的**多 Agent 协同 AI 研发工作台**。其核心目标在于解决不同终端 AI Coding Agent（如 OpenCode V2、Pi、DeepSeek CLI）协议各异、交互割裂、缺乏集中管控的问题，提供中性同构的平台层封装：

1. **工作空间与多后端统一协同**：以工作空间（Workspace）作为核心研发容器，统一接入异构的 AI Coding Agent，支持开箱即用的多 Agent 实例隔离、生命周期管理与并发会话。
2. **实时交互工作台**：统一的 Web 端会话界面，支持类型化轮次追踪、流式响应（SSE）、代码 Diff 预览、富文本 Markdown 清洗与 PlantUML / Mermaid 交互式图表渲染；主对话流直接渲染用户与助手答复（助手消息无多余气泡边框），助手消息间连续的思考过程与工具调用默认折叠为统计步骤组（如「使用了 1 个 技能」「使用了 1 个 Shell」），思考链与工具调用均以非打字机终态呈现，展开后通过树状引导线展示思考时长/已加载技能/单行命令目标并支持唤起 `TurnActivityDrawer` 检查详情，同时保留人机问答交互卡片与高信噪比阅读体验；Markdown 渲染安全放行 `file://` 等本地协议以支撑外部 Agent 输出的文件锚点跳转，流式渲染具备未闭合代码块自动补全防御机制杜绝排版跳动；会话与 Markdown 预览代码块全面接入轻量级语法高亮体系（按平台 light、warm、cool、dark 4 大主题自适应高对比度语法配色，代码块底色采用表面弱化主题色而非突兀黑底，右上角配备纯图标悬浮复制按钮不占用额外空行）；Mermaid 架构图与流程图渲染支持原生 SVG 文本与主题自适应；会话 Markdown 中的文件超链接（`file:///...` 或工作空间相对/绝对路径、系统临时目录 `/tmp` 与外部 Agent 运行时文件）点击时自动拦截并直接在右侧文件面板中打开，自动展开面板，全链路支持工作空间内绝对路径识别、URL 编码解码与 Hash 行号剥离，后端 `resolveProjectSafePath` 具备安全作用域内的绝对路径智能换算防御以及受信任外部安全目录（`/tmp`、`/var/tmp`、Agent 数据/缓存目录）白名单校验（工作区相对路径与服务器绝对路径是两种不可互换的形态，**前导斜杠就是「工作区之外」的唯一标记**，全链路由 `web/src/shared/utils/workspacePath.ts` 归一化并保留，iframe 预览路由以 `%2F` 前缀承载它；外部文件 Tab 带「外部」徽标并强制只读）；右侧文件树懒加载具备规范的父子相对路径级联，确保多级子目录展开时完整保留父级层级前缀且支持无限层级平滑展开；PlantUML 与 Mermaid 架构图渲染支持标准标签及模型前缀变体（`plantuml`、`puml`、`uml`、`mermaid`、`mmd` 等），工作空间文件预览同样支持图表交互式渲染（Markdown 与 PlantUML 文件预览默认使用源码方式，可一键切换渲染预览与源码，支持共享放大查看器）；工作区文件预览支持直接编辑非二进制且未截断的文本文件（文件打开即为可编辑态，不再提供编辑/退出/保存/换行按钮，`Ctrl+S` / `Cmd+S` 快捷保存、Tab 缩进、未保存状态 chip 指示；关闭文件 Tab（点 × / 鼠标中键）时若有未保存修改弹出放弃修改二次确认），保存时按当前项目/工作树作用域安全写回磁盘；闭合围栏即时就绪绘制（无需死等整条长回复结束），Markdown 切片 `.markdown-seg` 具备独立 BFC 隔离（`display: flow-root`），且无论正常预览、流式等待或源码退化均具备完整的独立卡片容器与等宽隔离，杜绝图表与文本混排错乱；会话模型严格遵循持久化记忆优先级（用户显式选择 > 会话创建指定 > 会话持久化记录 `session.model` > 历史执行回溯 > 首次可用兜底），避免切换与刷新导致模型重置；主工作区采用顶边平齐的多栏联动架构（Workbench Layout）：左侧二级菜单栏支持鼠标拖拽调宽（200px~480px，双击恢复默认 272px，固定态与悬浮态共用并持久化）；会话主交互区顶部为纯化的会话标签条 `SessionTabs`（原项目设置与项目管理已全面迁移为规范的 `el-dialog` 居中弹窗 `ProjectSettingsDialog` 与 `ProjectsManagementDialog`），中间为工作区文件预览与变更面板（`WorkspaceDockPanel`），最右侧为独立文件树面板（`WorkspaceFileTreePanel`），各栏顶边绝对平齐且工作区面板（`Alt+2`）与文件树面板（默认隐藏，`Ctrl+\` / `Cmd+\` 切换显隐，宽 `200px~480px`）共置于右侧容器 `.workbench-right-dock` 内，文件预览面板采用 `flex: 1` 填充：任何分隔线拖拽均只重分配相邻两侧面板宽度而不影响其他面板，隐藏文件树面板时其区域自动由文件预览面板扩充；`SessionTabs` 与 `WorkspaceDockPanel` 共享 `WorkbenchTabStrip` 与 `shared/styles/workbench-tabs.css`，统一为带顶部 2px Accent 指示条的 VS Code 风格卡片 Tab，溢出时默认隐藏原生滚动条并在悬停时展示底边细条漂浮滚动条，支持鼠标滚轮直接左右滚动而尾部操作按钮固定不随滚动；工作区与文件状态由集中模型（`stores/workspaceDock.ts`）统一管理，原常驻「工作区文件」Tab 聚焦 Git 变更信息（支持按文件夹分组与树形展示切换且默认按文件夹分组、提交选择第一行展示 `shortHash + date` 与提交详情页展示完整 `hash + date`、暂存/取消暂存/放弃/提交，非 Git 项目仍显示顶部项目路径与打开终端按钮而主体区为空），全量文件树（`FileSidebar` 的 `files-only` 模式，含目录树懒加载、搜索、右键菜单上传/下载/删除）独立承载于最右侧文件树面板，文件编辑器除保留内置 `Alt+W` 外支持 Electron 桌面端通过 `Ctrl+W` / `Cmd+W` 关闭当前激活文件 Tab（有未保存修改时弹出放弃修改二次确认）；支持工作区目录锁定（Pin），锁定后切换会话不改变工作区文件树；支持跨项目或跨工作树无缝切换：切换项目或工作树时，文件树自动跟随新作用域，但所有已打开的文件 Tab 保持打开、未保存草稿完整保留，支持继续浏览或编辑非本工作区文件，且非当前工作区文件 Tab 具备醒目的告警边框与来源项目芯片标记（`is-foreign`），鼠标悬停提示完整所属工作区来源，关闭后无法在当前文件树/搜索中找到除非切回原工作区；会话 History 与实时 SSE 传输实施高信噪比事件削减，仅传输并保留对话、交互问答与权限确认，彻底剥离冗余的思维链和常规工具调用，大幅减轻网络与渲染开销，保证高并发长会话下的极致性能与连接稳定性）；面板整体锁定外框总宽度，内部弹性伸缩（flex: 1 撑满），主对话区宽度恒定，彻底消灭对话内容跳动与晃动；动态运行指示器文案统一为「正在执行...」。新建会话表单**不随机挑协同团队，也不回落到首个项目或全局旧草稿**：协同团队默认为空；关联项目在显式入口（项目行的「新建会话」按钮、恢复的新建会话 Tab / 带 `projectId` 的新建会话路由）带入对应项目，Tab 栏「+」与 `Ctrl+N` 在当前处于项目会话时自动填充当前会话所属项目（无激活项目会话时开空白表单），且若已存在尚未使用的新建会话 Tab 则直接切回该 Tab 而不覆盖其已关联项目，未选项目时下拉留 placeholder、发送按钮置灰并用 title 说明缺哪一项（**不写常驻解说文案**，历史上自动选中第一个项目 / 上次草稿项目才是「会话建到错项目」的根源）；新建会话表单将工作空间选择与 Agent 分段开关（Switch 形态）各自独立成行（Agent 行紧随工作空间行），Git 工作空间在工作空间行后增加“工作树”选择（主工作区或已创建的工作树，草稿按工作空间保存 worktreeId）；会话右侧文件树、文件预览与 Git 面板按该会话的 worktreeId 作用域读取，与 Agent 实际工作目录一致；输入区统一收敛为共享外壳组件 `ChatComposerFrame.vue`（会话面板、新建会话、纯聊天与快捷助手四处共用，工具栏整合模型选择、权限下拉模式与统一发送/停止按钮及提交快捷键分裂菜单，业务侧经插槽注入 `@` 补全浮层、提示词与引用会话标签、代码批注卡、图片托盘与附件按钮），文本域高度按**视觉行数**自适应（会话面板与纯聊天 `3~10` 行、新建会话 `5~10` 行、快捷助手 `2~6` 行，上下限由 CSS 夹住、超限内部滚动），顶部手柄拖拽即转手动高度、双击手柄恢复自适应；会话与新建会话输入框统一通过 `@` 提及接入提示词、引用会话与知识库文档（默认检索工作区文件并在清单中内置 `@提示词`、`@会话` 与 `@知识库` 入口，选中后二级展开对应列表，提示词按首轮允许角色与流程、后续轮次仅允许流程过滤；`@会话` 由后端能力 `Capabilities.SessionReference` 门控显隐，实时查询当前项目过滤掉渠道 `bot` 与协同 `collab` 的单 Agent 会话列表并展示最后交互时间；`@知识库` 不受后端能力限制，跨库扁平聚合全部 `.md` 文档并支持按文档名/路径/所属库名过滤且支持多选）；选中的提示词、引用会话与知识库文档上浮为输入框上方胶囊标签（`角色 | 名称 | ×`、`流程 | 名称 | ×`、`会话 | 名称 | ×`、`知识库 | 库名 / 文档名 | ×`），输入框正文仅保留纯透传文本以便提示词润色隔离，`/` 斜杠命令开头时整条原样透传且上方标签自动置灰提示；普通消息发送时按 `<Role>` / `<Flow>` 在前、用户输入在中、`<referenced_session id="..." title="..." />` 与 `<knowledge_doc kb="..." path="..." title="..." />` 在后（`---` 分隔）的规范组装（支持 MCP 的 Agent 通过内置工具 `session_read` 按需读取纯对话内容：短会话直出，超长会话自动导出至 `/tmp` 临时文件并返回行号索引供分段读取；通过内置工具 `knowledge_read` 一次性读取完整知识库文档内容），会话标题只取用户输入；会话气泡将提示词、引用会话与知识库文档渲染为“角色 | 名称”、“流程 | 名称”、“会话 | 名称”、“知识库 | 库名 / 文档名”与可折叠正文（自闭合引用直接渲染为胶囊标签）；发送快捷键提示内嵌于输入框占位文本，不在输入组件下方额外占行；顶层视图引入 KeepAlive 缓存已打开标签页，配合 Markdown LRU 记忆化解析与 Git 状态跨 Tab 复用，保证 Tab 切换毫秒级秒切且杜绝长会话重复重绘，并在关闭 Tab 时自动回收非活跃消息内存；Agent 身份以官方图标标识：会话列表与会话 Tab 显示目录提供的 SVG（`iconUrl`），内置 Agent 为平台自绘图标，缺图标时回退 `shortName` 文字芯片；右侧文件树的展开状态、搜索、变更/所有文件 Tab 与提交选择按会话保存在 `stores/fileTreeState.ts` 内存中，收起文件树或右侧面板后再打开保持不变，关闭该会话 Tab 即释放；会话面板实现完整的 onActivated/onDeactivated 生命周期，当已关闭或数据被释放的 Tab 再次打开时自动检测并恢复会话历史与事件流，视口滚动记忆具备组件 detach 虚假滚动过滤与 double-rAF 尺寸就绪保证，杜绝复用休眠实例导致的界面空白与滚动重置到头部问题；支持全局快捷键 `Alt+1` 快速收折/展开左侧侧边栏、`Alt+2` 唯一收折/展开右侧工作区面板、`Ctrl+\`（Mac 为 `Cmd+\`）在工作区模式快速显示/隐藏最右侧独立文件树面板、`Ctrl+W`（Mac 为 `Cmd+W`，Electron 桌面端）与内置 `Alt+W` 关闭当前激活文件 Tab、`Ctrl+N`（Mac 为 `Cmd+N`）在项目工作区模式下直接打开新建会话页面、`Alt+\`` 快速呼出/最小化终端浮窗（在 AppShell 集中管理防重入并在事件捕获阶段优先拦截，配合 Xterm 自定义按键处理器放行，确保终端聚焦时仍可平滑切换最小化）；会话主界面与新建会话界面（由 `WorkspaceDockPanel` 统一承载，严格对齐右侧文件树当前生效或锁定的 `effectiveScope` 目录）均支持快捷键 `Ctrl+P`（Mac 为 `Cmd+P`）快速呼出搜索弹层（Quick Open，单行复合搜索条 + 悬浮结果卡形态，选中结果直接在右侧工作区面板对应目录作用域下打开），搜索类型为搜索条左侧前缀下拉（文件名 / 内容，也可按 `Tab` 键秒级切换），文件搜索在 Git 项目下严格遵循 `.gitignore` 过滤无关文件与目录、非 Git 项目全量扫描不过滤，结果行命中词高亮（先转义后插标记防注入）且活动项自动滚动可见；内容搜索极速返回匹配文件、行号及代码摘要，且支持按文件后缀过滤（后缀 chip 单选下拉：预设 Java、前端 JS/TS、Go、Python、SQL、Shell 脚本、C/C++、Rust、样式、配置数据、文档等后缀组，面板顶部支持手动输入自定义后缀（如 `*.kt` 或 `kt,json`）并可一键追加进选项列表，无结果时可一键切换全部后缀重试；过滤经后端 `exts` 参数在 git grep pathspec 与工作区扫描两条路径上生效，默认全部后缀不限制），搜索模式（文件名/内容）与后缀过滤（含自定义追加的后缀）跨呼出记忆（组件内存记忆，同会话内下次呼出沿用上次的检索姿态，刷新页面恢复默认），底部状态条实时显示检索范围与命中统计，回车确认即可在右侧预览区打开并自动滚动高亮到对应行号；文件查看器支持 `Ctrl+F` 行内查找高亮，并类似 VSCode 支持 `Ctrl+G`（Mac 为 `Cmd+G`）快速跳转到指定行号；代码与文本预览（CodeView）初始化默认开启自动换行（word wrap），以 `Alt+Z` 快捷键切换换行（对齐 VSCode 习惯，由容器统一监听避免双通道重复触发，不再提供右上角切换按钮）；文件树切换为“变更”时，点击变更文件通过参数透传直接以 Diff 模式在预览区打开 Git 差异对比视图并标有 Diff 徽标（在“所有文件”下点击则保持全量内容浏览）；会话对话界面顶部轻量化精简（彻底移除标题下方的物理路径、Git 分支及运行中等元信息，仅保留 Agent 后端标识、会话标题与删除按钮），将项目真实物理路径与当前 Git 分支统一归位至右侧“工作区文件”Tab 顶部栏并在“所有文件”选项右侧直观呈现。
3. **闭环人机确认**：提供权限确认（Permission）与结构化表单（Form）的人机交互流，杜绝客户端轮询，所有交互直接挂接在会话标准事件流中。
4. **组织中心（AI 资产与对象治理）**：一级「组织」中心纯粹负责 AI 资产对象的定义、配置与编排，下辖 **AI 助手**（单模型人设与平台工具配置）、**AI 员工**（具备指定引擎与模型的专职数字员工）、**AI 团队**（由中控调度大脑及编制内 AI 员工构成的作战单元），组织内部不承载事务性执行，专注对象生命周期管理。界面设计遵循统一标准：新增与编辑采用 **`el-dialog` 弹窗 + `el-form` 行内校验**（表单字段错误走行内提示，保存结果用 `ElMessage`），**破坏性操作统一用 `ElMessageBox.confirm` 确认**；AI 助手、AI 员工与 AI 团队三者保持严格一致的弹窗表单结构与字段分区，并保留**路由 Query 双向同步**（`?action=new` / `?edit=id` 可直接链接到具体对象）；列表统一由 `el-table` 承载，多选编制采用 `el-checkbox-group` 卡片网格勾选后回显。详见 `docs/architecture/frontend-ui-system.md`。
5. **快捷助手与即时交互**：全站移除独立的一级对话菜单与浏览器端内置浮窗，日常即时对话与平台轻量工具交互统一收敛至 Electron 桌面端「快捷助手」独立原生窗口，通过全局快捷键（默认 `Alt+E`）Switch 显隐切换（窗口内全局 `ESC` 在无浮层时切换新会话，点关闭彻底销毁，支持历史会话切换、多模态图片、`@` 知识库文档引用与流式响应）；快捷助手引用知识库时前端复用胶囊标签与 `<knowledge_doc kb="..." path="..." title="..." />` 自闭合标签，后端 `chat.Service` 通过 `chat_messages` 双字段设计（`content` 保留展示原文，`llm_content` 仅在含知识库引用时由 `KnowledgeDocReader` 展开注入正文并固化首轮快照，空值回退 `content`）直接将文档上下文注入 LLM 请求而不依赖 MCP 工具调用。
6. **服务代理与 Demo 预览**：提供统一的动态 ContextPath 网关，支持将服务器上的静态文件目录（Directory Serving）或本地监听端口的 HTTP 服务（Port Reverse Proxy）通过平台端口以独立 ContextPath（`/proxy/:alias/`）直接暴露；免登录公开访问，支持外部快速分享与查看 demo，全协议透传并支持 WebSocket 升级（完美兼容 Vite/Webpack 等开发工具的 HMR 热更新）。
7. **桌面端多连接并发协同**：提供原生桌面客户端外壳（Electron 架构），支持“本地单机自带服务（Sidecar 按需拉起与优雅停机）”与多台“远程云端/团队服务”并发运行；主窗口顶部提供 36px 服务连接标签栏（Host Shell），内容区基于 Electron 34 `WebContentsView` 视图池与按连接分配独立 `127.0.0.1:0` 端口的 `ProxyManager` + 独立 `persist:conn_<id>` Partition 实现物理与会话完全隔离，切换标签秒级无重载且后台 SSE/WS 与本地 Go 服务持续运行；无缝穿透跨域与 SameSite Cookie 限制，并动态对齐 Origin 保证终端 WebSocket CSWSH 安全校验 100% 契约一致；支持系统托盘驻留、按连接独立的终端多 Tab 窗口、以及固定绑定 `shortcutConnectionId`（支持静默按需拉起）的全局快捷键（默认 `Alt+E` 快捷助手、`Alt+T` 独立终端）。

---

## 二、技术栈全景

| 层次 | 核心技术 / 依赖 | 架构职责与说明 |
|---|---|---|
| **后端语言** | Go 1.24.0 | 静态类型、跨平台编译（Linux / Windows / macOS） |
| **HTTP 与网关** | Gin v1.11.0 | RESTful 路由编排、全局统一 SSE（Server-Sent Events）事件网关（`/api/events/bus/:uuid`），配合前端 SharedWorker 共享工作线程实现全浏览器跨标签页单长连接多路复用，根除浏览器并发长连接耗尽问题 |
| **实时通信** | Gorilla WebSocket v1.5.3 | 终端 PTY 双向字符流转发（带严密 RFC 6455 同源 Origin 校验） |
| **数据持久化** | GORM v1.25.7 + SQLite (`glebarez/sqlite`) | 纯 Go 实现的嵌入式数据库（无需 CGO），自建迁移版本链（当前 **v52**，含 `prompts` / `agent_roles` / `chat_groups` / `agent_models` / `service_proxies`、内置 Agent 转写表 `agent_builtin_sessions` / `agent_builtin_messages`、v38 Git 工作树体系 `project_worktrees`、v40 团队中心 `groups` / `group_members` / `group_tasks`、v42–v44 外部渠道与 `kind='collab'` 回填、`bot_channels` / `agent_sessions.source` 物理隔离、v45 向量模型与维度、v46–v47 `memories` / `mcp_servers` / `mcp_tool_configs`、v48 统一全后端会话历史持久化表 `agent_session_messages`、v49 `agent_sessions.execution_mode`、v50 `knowledge_bases` 与 `projects.system_key`、v51 `agent_sessions.form_policy`，以及 **v52 `chat_messages.llm_content`**） |
| **Agent 协议栈** | `github.com/coder/acp-go-sdk` v0.20.0 | 标准 ACP（Agent Client Protocol）Go SDK，为 `internal/providers/acp` 提供 JSON-RPC 2.0 双向通信、通知屏障、取消语义与完整强类型协议模型 |
| **系统与进程** | `creack/pty`、`golang.org/x/sys`、`crypto` | 跨平台子进程生命周期管理、Linux/Unix POSIX PTY 与 Windows 原生 ConPTY（Pseudo Console API）分配、安全密码哈希与 SSH 客户端 |
| **调度引擎** | `robfig/cron/v3` | 支持标准 5/6/7 段 Cron 表达式（秒、分、时、日、月、周、年）及单次定时调度 |
| **前端工程** | Vue 3.5 (SFC, `<script setup>`), Vite 8.3, TypeScript 5.9, Tailwind CSS 3.4, PostCSS 8.5, **Element Plus 2.14 + @element-plus/icons-vue + unplugin-vue-components** | 单页面应用（SPA），组合式 API，原子化样式与全局扁平微圆角规范。**UI 基座已迁至 Element Plus**：模板里的 `<el-*>` 由解析器按需引入 JS，样式采**单文件全量** `element-plus/dist/index.css`（函数式 API 不在模板解析器射程内），层叠顺序固定 `element-plus → style.css → theme/element-tokens.css`；全部库级 token 映射与密度桥接集中在 `web/src/theme/element-tokens.css`；新增/编辑表单统一走共享外壳 `web/src/shared/components/EntityFormDialog.vue`（分区骨架类在 `web/src/shared/styles/entity-editor.css`），列表页主体为 v3 三段式（Type 01：通栏白底 `.page-header` + L0 灰底 `.page-list-body` 托 L1 白卡 `.surface-card--flush`，内为 `.list-band-toolbar` 固定顶 / `el-table` 铺满中间 / `.list-band-footer`（L2 浅灰衬底）固定底；v2 过渡别名 `.list-page-* / .list-panel-* / .settings-*` 与 `shared/styles/settings-page.css` 已随 v3 全量换装删除），工具条统一走 `web/src/shared/components/ListToolbar.vue`（左全局动作按钮 / 右搜索表单 + 搜索 + 重置，表单内控件间距 4px、枚举筛选框 120px / 关键词框 150px、控件统一 default 28px；枚举分类值走 `entity-chip` + 与皮肤无关的 `--cat-hue-1…6` 分类色轴，状态值才用语义 `type`），列表空行统一走 `web/src/shared/components/ListEmptyState.vue`（loading 行形骨架 / filtered / empty 三态），页头与骨架节奏类在 `web/src/shared/styles/list-page.css`（含 `.status-dot-sm--warning/-danger/-muted` 语义档位），弹窗由 `App.vue` 的 `el-config-provider` 全局垂直居中、宽度固化 480/640/720 三档（辅助动作入 `#head-extra`，底栏仅取消/保存；只读/工具型弹窗走裸 `el-dialog` 单「关闭」且 `.el-dialog__body` 为**唯一**滚动容器，内部禁止叠加 `display: flex` + `max-height`，否则带 `overflow: hidden` 的 flex 子卡自动最小尺寸会解析为 `0` 而被压缩、`overflow` 静默裁掉后续行且父容器不产生滚动条）；工作区右侧文件面板（`WorkspaceDockPanel` + `WorkspaceFileTreePanel` + `FileSidebar`）已对齐 v3：`WorkbenchTabStrip` 与两处面板头部统一 `36px` 4px 栅格、Tab 圆角走 `var(--radius)`、外部/跨工作区/Diff 标记走 `el-tag` 单一 chip 档位、未保存脏点走 `.status-dot-sm--warning`、空态走 `ListEmptyState`、`FileSidebar` 已清零 `dark:` 工具类与 `text-slate-* / text-sky-* / text-amber-*` 彩虹色相并改走语义 token；全站一致性由 v3 五条铁律约束（100% 铺满 + 24px 左基准线 + L0/L1/L2 三层表面不反转，铁律见 `docs/architecture/frontend-ui-system.md` §1.3）；规范见 `docs/architecture/frontend-ui-system.md`，`web/src/tests/ui-element-boundary.spec.ts` 负责把库内部选择器挡在业务组件之外并锁定 `Ui*` 退役棘轮（当前基线 **0**） |
| **前端状态与路由** | Pinia 4.0, Vue Router 5.4 | 领域驱动的 Store 分层，支持草稿跨会话暂存 |
| **前端展现渲染** | xterm.js 5.3, Monaco Editor 0.58, Marked 18.1, DOMPurify 3.4, `@plantuml/core` | 终端仿真、文件查看/编辑与 Diff 对比（`CodeView` / `DiffViewer`）、安全 Markdown 流式渲染、PlantUML 在线绘图 |
| **桌面客户端外壳** | Electron v34, TypeScript, Node.js 原生 HTTP/WebSocket 透明代理, `electron-builder` | 原生跨平台桌面封装（Linux/Windows/macOS，禁用/移除默认原生菜单栏）、Sidecar 本地子进程纳管、双模网络同构代理与凭据加密安全存储 |
| **测试与质量门禁** | Go Testing + AST 静态扫描守卫; Vitest 5.0 (1000+ 单测全量通过); Node.js 原生 Test Runner; Playwright E2E | 源码级架构分层守卫、CSRF 防绕过拦截矩阵、平台 UI 库组件单测、**Element Plus 边界守卫（`ui-element-boundary.spec.ts`：库内部 `--el-*` / `.el-*` 不得泄漏到业务组件，退役中的 `Ui*` 原语引用数只降不升）**、协同流程群聊单测、桌面代理与连接单测、全流程端到端自动化 |

**本地开发工具链**：`./dev.sh`（Linux/WSL）提供 `build / run / dev / start / restart / stop / status / logs`，其中 `build`、`run` 委托跨平台的 `cmd/devctl`（Windows 直接 `go run ./cmd/devctl build|run`）。`./dev.sh dev [vite args]` 是**前端热更新模式**：只起 Vite dev server（HMR），不起也不杀后端，同源 `/api` 由 `web/vite.config.ts` 反代到 `DEV_API_PROXY`（默认 `http://127.0.0.1:18080`，即 `./dev.sh run` 的默认监听端口；`./dev.sh start` 默认 18081，需自行覆盖该变量），`DEV_UI_PORT` 改 Vite 端口（默认 5173），`DEV_UI_HOST` 改绑定地址（默认 `0.0.0.0`，**不绑 127.0.0.1**，因为平台是纯 HTTP 局域网服务，开发 UI 要与构建产物一样可从局域网访问；需要仅本机时设为 `127.0.0.1`）；`E2E_API_PROXY` 优先级高于 `DEV_API_PROXY`，保证 `make e2e` 始终指向自己的临时后端。详见 `docs/operations.md`。

---

## 三、分层架构体系（Claudian 五层同构规范）

项目严格对齐 Claudian 的五层架构体系，将“与具体 Agent 无关的通用同构层”和“必须因后端而异的异构层”彻底解耦：

```
① 组合根     cmd/platform/（Go 服务入口）+ desktop/src/main/（Electron 桌面主进程）+ web/src/{main.ts, App.vue, router.ts}（Vue 挂载）
④ 契约层     internal/core/{agents,agentloop,channels,llm,mcp,platform,skills,textutil}（标准协议/事件/注册表/中立基础）
③ 领域服务   internal/app/{groups, sessions, instances, agentmodels, agentusage, projects, chat, platformtools, tasks, terminal, settings, auth, knowledge, ...}
⑤ 异构适配   internal/providers/{acp, opencode, pi, deepseek, builtin, agy}（实现 core 契约，向组合根导出 Descriptor；acp 为可复用标准 ACP 协议底座）
传输编排     internal/transport/{http,httpx}（路由编排、统一 `ErrorResponse` 信封、AccessLog 与 gzip 压缩中间件、静态资源 SPA 托管）+ desktop/src/main/proxy.ts（桌面透明反代）
持久存储层   internal/app/*/repository.go（`Repository` 接口 + `GORMRepository` 实现，解耦领域 Service 与具体 SQLite/GORM 读写）
② 前端展示   web/src/features/{organization, workspace, projects, settings, terminal, tasks, knowledge, engines, agents, mcp}、web/src/shared/
```

### 依赖方向与防腐规则（守卫强制执行）：
- **依赖方向**：① 组合根 → 任意层；③ 领域服务 → ④ 契约层；⑤ 异构适配 → ④ 契约层；② 前端 features → 状态/API → core 契约。
- **严厉禁止**：
  - 禁止 `core → providers`、`app → providers`、`transport → providers`。
  - 禁止在通用同构层（`internal/app` 及 `internal/transport`）中出现任何特定后端 ID 字面量（如 `BackendOpenCodeV2`、`"opencode-v2"`、`"pi"` 等）或直接导入适配器包。由 `dependency_guard_test.go` 递归遍历全目录进行 AST 源码级拦截。
  - 前端通用组件禁止针对后端 ID 写 `if-else` 分支，所有功能差异必须基于契约能力集（`Capabilities`）或中性元数据（`Descriptor`）进行门控驱动。
  - **前端 UI 规范（强制，唯一权威）**：[`docs/architecture/frontend-ui-system.md`](./docs/architecture/frontend-ui-system.md)（**v3 · Element Plus 基座 + 全站一致性五条铁律**，含引入契约、token 覆盖契约、密度契约、Type 01~05 页面骨架、组件选型对照表与可执行质量门禁）；其视觉暂承自 [`docs/architecture/design-system.md`](./docs/architecture/design-system.md)（v1 · Data Terminal，现为视觉附录），配套可交互模板中心（5 套标准模板与可复制 Vue 片段）：[`docs/style-guide/frontend_style_guide_template.html`](./docs/style-guide/frontend_style_guide_template.html)。以下为摘录：
    0. **组件库优先与单一覆盖点**：控件一律用 Element Plus（模板不手写 import），对库样式的任何干预只能写在 `web/src/theme/element-tokens.css`；皮肤只来源平台 token，组件内不得出现 hex 色值与像素字号。
    1. **静谧中性镀层（Quiet Chrome）**：外壳、边框、侧栏底纹使用低对比度中性语义 token（`bg-surface-muted`、`border-border`、`text-platform-text-muted`），禁止随意引入高饱和彩虹色相（如多色彩点、硬编码 `blue-*` / `purple-*` / 霓虹发光底纹）。全站强调色统一收敛至语义 Accent（`text-accent` / `bg-accent` / `border-accent`）。
    2. **标准字阶阶梯（Typographic Scale）**：Page Title 20px（`--text-size-20`，不写 Tailwind `text-lg`）、Card Header 14px (`text-sm`)、Body 与表格数据单元格 12px（继承 `--el-font-size-base`，**不写 `text-2xs`**——数据区一行里出现两档字号就是排版坏了）、表头 / 行内动作 / chip 11px（chip 全平台只一档：高 16px 含 1px 描边 / `0 4px`，等于 12px 正文的行盒，不得大过它标注的词；`html .el-tag` 统一负责，页面不写尺寸）。`text-2xs`（10px）不再进表格；严禁 `text-3xs` 与非标准十进制 rem。全站字体族固定 "Google Sans Code" + "Noto Sans SC"，由 `tailwind.config.js` 的 `fontFamily` 接 `--font-family` / `--font-mono`，组件内禁止硬编码字体栈。
    3. **严格 4px 栅格与真实度**：所有间距、高宽均需对齐 4px 倍数栅格（如 h-8=32px、p-1.5=6px、gap-2=8px），杜绝非标准小数类名；去除无意义的 `animate-ping` 呼吸抖动动效，保持界面专业、稳定与静谧。控件密度固定三档 small 24 / default 28（`--control-height`）/ large 32：**列表页工具条与弹窗表单用 default 28（不写 `size`）**，只有表格行内操作用 `size="small"`，同一行不得出现两种高度；分页 `size="small"` + `background`（页码方块被 token 层钉在 24px，摘掉 `size` 会让条数下拉回 28px）。弹窗底栏固定「取消 / 保存」两个词、不带图标、间距交回库的 12px。

---

## 四、模块职责划分与功能代码索引地图（核心导航罗盘）

本节是开发人员与 AI 快速定位功能代码、添加新功能的检索指南。修改代码时必须确保改动严格落在对应职责包内。

### 1. 后端同构领域服务层（`internal/app/`）
通用业务逻辑，**严禁硬编码任何特定后端 ID 或导入 `internal/providers/*`**。

| 模块目录 | 核心职责与功能边界 | 关键入口与核心文件 | 协作与边界约束 |
|---|---|---|---|
| **`events/`** | **统一多路复用事件网关**。平台级统一事件中枢与 SSE 网关服务（`UnifiedEventBusManager`）。下行事件多路复用统一收敛至单连接 `/api/events/bus/:uuid`，解耦具体业务领域（支持 `sessions`、`chat`、`tasks`、`system`、`bot` 频道），通过动态主题订阅接口（`POST/DELETE .../subscriptions`）实现各业务页面即插即拔；统一心跳保活（15s keep-alive）与客户端断开内存垃圾回收（GC TTL 60s，超时 `removeBusIfInactive` 清理时会快照剩余订阅并逐条回调对应 `ChannelHandler.OnUnsubscribe`，保证断连彻底释放下游会话/流任务转发器与 goroutine）；**单消费独占与连接置换保证（Connection Displacement）**：同一 ClientBus UUID 接入新连接（重连、刷新或竞态请求）时，分配单调递增代次 `connID`，立即主动终止并置换（displace）旧连接的 `StreamBus` 循环，并将残留未读事件 FIFO 顺延平滑搬移至新 channel，彻底根除同一 bus 多连接并发轮询 channel 导致的事件分流与序号跳号问题；旧连接退出时经 `connID` 守卫验证，绝不误将新连接置为 inactive 或触发 GC 销毁，退出 defer 仅在无新连接接替且失活时才排空未投递消息；具备关键帧入队保护（覆盖 `turn` / `turn_started` / `turn_ended` / `turn_changes`、`interaction` / `interaction_requested` / `interaction_resolved`、`lifecycle`、`resync`、`status_change`、`error` 等核心状态机事件与 `message/thinking/delta/chunk` 流内容帧在缓冲满时提供 100ms 等待入队保底；而高频进度摘要帧 `turn_progress` 可平滑覆盖丢弃而不误踢连接）、慢客户端丢帧警告日志与原子丢帧计数器（`DroppedCount`）；**缓冲溢出可靠性闭环**：关键帧丢弃、流内容帧每第 8 次丢弃或累计第 64 次丢弃时主动踢断该 bus 的 SSE 连接（kick），迫使客户端带序号重订并经 `instances.ReplaySince` 环形重放或 resync 全量重建补齐缺口——把"在线静默丢帧"转化为可恢复转移；每帧写入前施加 45s 递进写超时（write deadline = 3×心跳），防止 TCP 停滞的客户端令 StreamBus 循环永久阻塞而缓冲无限溢出；提供 `GET /api/events/diagnostics` 诊断端点（各 bus 的 active/订阅计数/积压帧数/丢帧计数）；彻底取代原先各业务烟囱式独立建长连接的历史架构，与前端 SharedWorker 协同彻底消灭浏览器同域名 6 连接耗尽假死问题。 | `service.go`（服务封装与依赖编排）、`bus.go`（多路复用总线与心跳调度、连接置换与独占消费、GC 退订回调、溢出 kick、诊断快照）、`handlers.go`（统一 SSE 与订阅 REST API、diagnostics 路由）、`models.go`（通用信封协议 `EventEnvelope` 与 `ChannelHandler` 契约） | 纯通用同构层，定义 `ChannelHandler` 接口供各业务领域实现快照与生命周期钩子，不直接耦合底层 Agent 或特定业务逻辑。 |
| **`sessions/`** | Agent 会话工作台核心领域。维护会话元数据索引（`Kind`: `"agent" \| "collab"`）、**全后端统一会话消息持久化（`HistoryRecorder` + `agent_session_messages`）**、类型化轮次追踪、**服务端在途轮次投影（`TurnProjection`）**、人机交互决策仲裁、草稿会话预热（`PrewarmSession`/`DiscardPrewarmSession`）与命令/技能调度（ListCommands/ListProjectCommands/SendMessage/Create/TurnActivity/ReloadHistory）。**DB 优先读历史与全后端实时落库**：用户消息（经 `BeginUserSend`/`EndUserSend` 防失败残留与流式回显去重）及服务端常驻流归并后的终态 `NormalizedEvent`（`thinking` / `tool_call` / `tool_result` / `assistant` / `error`）由 `HistoryRecorder` 实时写入 SQLite 表 `agent_session_messages`（大图片转存 `<dataDir>/session-history-images/` 以保留离线 `/history/images/:imageId` 可读性）；`HistoryPage` 优先查库分页（Agent 损坏或离线仍可查看历史与图片），仅当数据库为空且非 `pending-` 会话时自动从后端初始化回填一次；提供 `POST /api/projects/:id/sessions/:sessionId/history/reload`（`ReloadHistory`）显式走 Agent 重读并按有序前缀语义匹配增量写入（分叉时全量替换，失败不破坏既有记录）。`TurnProjection` 在内存中按会话保留最近 5 轮投影：① 归约在途助手文本缓冲（`InFlightMessage`），在 `SubscribeSession` 返回的 `SubscriptionSnapshot.ActiveTurn` 中随入场/重连即刻水合，消除断线后前端盲猜等待；② 将高频 `thinking` 与 `tool_call`/`tool_result` 实时语义折叠为轻量 `turn_progress`（150ms 节流，含当前动作语义与步数），同时在 SSE 出口默认 `summary` 模式下过滤原始 `thinking` 与非提问类工具帧（保留 `ActionQuestion` 交互工具，支持 `detail="full"` 切回全量）并对非终态文本 `message` delta 执行 25ms 窗口合并；③ 在 `TurnStarted` 采集工作区基线并于编辑工具完成/轮次结束时结合 `WorkspaceChangeInspector` 与工具级 `FileDiff` 生成 `turn_changes`，驱动前端工作区变更实时刷新与一键 Diff；提供按需步骤明细接口 `GET /api/projects/:id/sessions/:sessionId/turns/activity`（优先返回内存实时步骤，淘汰轮次回退 `HistoryPage` 实时归约）。会话索引记录所属项目的 `worktree_id`：0 表示主工作区，非 0 表示平台登记的 Git 工作树；创建时经 `CreateInWorktree` 在该作用域复用/启动实例，续接、历史读取与重绑均回到原工作树；同时记录 `source`（如 `"bot"`）、`bot_channel_id` 与每会话级 `permission_mode`（如 `"auto"`），当创建请求或渠道会话配置为 `"auto"` 时在权限仲裁与下游派发中优先覆写放行，支持内置 Agent 渠道会话默认自动放行与 UI 标识；提供 `IndexCollabSession` / `GetCollabSession` / `TouchCollabSession` 为协同团队会话管理 `"collab"` 索引行并隔离单 Agent 专属操作（`Send` / `Interrupt` / `HistoryImage` 等），`dependency_guard_test.go` 守卫通用层严禁出现 `opencode-v2`/`pi`/`deepseek`/`builtin`/`agy`/`group-flow`/`wechat` 等后端字面量或导入 `providers`。列表查询 `List` / `ListPaged` 共用 `reconcileList` 对齐状态，且 `setStatus` 仅在状态实际变化时落库，避免 SQLite 单写连接无效写锁。**草稿预热与斜杠命令透传**：对于声明 `Capabilities.SessionPrewarm` 的后端（如 ACP），新建会话页按 `(projectId, worktreeId, backend)` 单槽位预开运行态草稿会话（`POST /api/projects/:id/sessions/prewarm`，未发送前不写数据库，切换条件/超时/关闭页面时自动 `DiscardPrewarmSession` 回收；发送首条消息时携带 `draftId` 直接转正，前端对「平台已启用模型 ∩ 草稿返回后端可用模型」求交集展示；已记录外部 Agent 本地可能残留未发送空会话文件作为已知副作用）；平台不定义自有斜杠命令也不执行任何斜杠命令（历史 `PlatformCommands`、`ExecuteCommand`、`CompactSession` 与 `POST .../command`、`POST .../compact` 端点已全部下线，平台侧不再提供上下文压缩能力，压缩交由后端自有命令承担）：实现 `SessionCommandLister` 的后端由后端返回原生命令，其余后端仅返回**该后端可见的**两层目录（项目 `.skills/` 与用户 `~/.agents/skills/`）`/<skill-name>` 补全——平台级 `<dataDir>/skills/` 不参与补全，因为只有内置 Agent 会读取该目录（经系统提示词技能清单），对外部后端补全它等于提供无法解析的幽灵命令；用户输入（含 `/...`）在后端与前端统一原样透传给底层 Agent。Agent 图标经 `GET /api/agent-backends/:backend/icon` 返回 Descriptor 内嵌的 SVG（目录项 `iconUrl` 指向该路径，响应带沙箱 CSP 与 nosniff，无图标返回 404）；会话索引列表（全量 List 与分页 ListPaged）统一遵循 `updated_at DESC, created_at DESC, id DESC` 降序排序；`updated_at` 是**最后交互时间**，只有真实交互（发送消息、实例流上的实时事件、轮次边界与轮次结束回调）才抬升它，实例重绑（rebind）、续接（continue）、模型更新与**历史回放读取**等查看类操作一律走列级更新保护，不触碰该列（`HistoryPage` 不再依据回放事件时间戳回写 `updated_at`，前端 `loadHistory` 同样不覆盖会话 `updatedAt`），杜绝「点开历史会话即被顶到列表最前」的排序漂移；下行状态事件与交互快照统一接入全局事件网关（`events.Manager`，channel: `sessions`），已完全移除历史 `sessions.StreamBus`/`bus.out` 冗余双总线，并在最后一次退订时回收空闲 `ClientBus`；提供面向任务编排与内部订阅的强类型通道订阅接口 `SubscribeSession`，并通过共享轮次监视工具 `WaitTurn` / `ExtractLatestSummary` 同时服务协同流 `tasks/flow` 与消息渠道 `bot`。 | `service.go`（核心契约、构造与能力查询）、`history_store.go`（全后端消息落库/图片资产/实时归并器 `HistoryRecorder` 与 `computeReloadDelta` 增量对齐）、`projection.go`（服务端轮次语义投影、在途文本快照与变更集归约）、`sessions_crud.go`（List/Paged 共享 `reconcileList`、Create/Continue/Collab 索引与草稿预热管理）、`sessions_turns.go`（DB 优先 `HistoryPage`、`ReloadHistory`、TurnActivity/Send/Interrupt/Stop/Subscribe/Reconcile）、`sessions_skills.go`（`SessionCommandLister` 路由与 `/<skill-name>` 发现）、`watch.go`（共享轮次等待、自动交互审批与最新摘要提取）、`handlers.go`（HTTP 路由处理含 `history/reload` 与 `worktreeId`/`prewarm`）、`event_bus.go`（实例流分级监听、delta 合并并转发至 `events.Manager`）、`service_interactions.go`（审批管理） | 子包 `turns/` 专注轮次状态机；子包 `store/` 专注索引与 `agent_session_messages` 持久化；不关心底层进程如何生成，仅依赖 `internal/core/agents` 与 `internal/core/skills`，通过 `WorkspaceChangeInspector` 抽象接口解耦工作区变更统计。 |
| **`instances/`** | Agent 运行时实例生命周期管理。管理宿主子进程派生、退出监控、事件流单向上游订阅、环形重放缓冲（按 16 MiB / 2048 条双上限淘汰，保留连续事件后缀）。实例按“项目 + 后端 + `worktree_id`”隔离：主工作区为 0，非 0 时经 `ProjectDirectoryResolver.ResolveWorktreeDirectory` 取得工作树目录；支持 `StartInWorktree` 与 `StopProjectWorktreeInstances`。定义领域级哨兵错误（`ErrDirectoryUnavailable`、`ErrWorktreeUnavailable`、`ErrProjectNotAuthorized`）隔离外部工作区异常。 | `service.go`（实例调度、工作树启动/停止与停止）、`replay.go`（断线重放缓存）、`repository.go`（实例持久化与自愈，含 `worktree_id`） | 保证实例间严格逻辑隔离；不触碰会话层业务逻辑；停止实例走此路径。 |
| **`projects/`** | 项目工作区与文件生命周期。项目目录登记/注销/移动/重命名、安全路径校验（防路径穿越）、工作区文件安全上传（`UploadFile`）、安全删除（`DeletePath`，严禁删除项目根目录）、附件流式下载（`handleFileDownload`，注入 `Content-Disposition` 附件头）、项目 Git 状态（`IsGit` 标记与 `GitInfo`）、工作区变更行数统计与基线签名（`WorkspaceChangeStats`）、Git 提交历史（`GitCommits` / `GitStatusWithRef`）、Git 工作区版本闭环管理（文件暂存 `StageFiles`、移出暂存 `UnstageFiles`、放弃工作区变更 `DiscardFileChanges`、提交变动 `CommitChanges` 及本地分支管理 `ListBranches` / `CheckoutBranch`）、文件统一 Diff 差异比对（`GitFileDiff`）、全量文件树遍历（去 `.gitignore` 与常规点文件过滤，严格隔离 `.git` 元数据目录）、工作区文件读取与短时只读预览 Ticket 鉴权（支持带 CSP Sandbox 的免 Cookie 通配符静态资源安全加载）。**系统项目隔离**：`projects.List()` 默认过滤 `system_key = ''`，`EnsureSystemProject` 幂等保障平台内置系统项目（如 `system_key = "knowledge"`），且 `UpdateName` / `Rename` / `Move` / `Unregister` 拒绝修改或删除系统项目（`ErrSystemProjectProtected` → 403 `system_project_protected`）。**Git Worktree 生命周期**：`ListWorktrees` / `CreateWorktree` / `RemoveWorktree`，默认创建到仓库同级 `<repo>-worktrees/<branch-slug>`，移除前停止该工作树全部实例并拒绝脏工作区，分支保留。**分支名校验（`validateBranchName`，工作树与 checkout 共用一份）以 git 自身能力为准**：仅拦截空值与开头 `-`（防 `git` CLI 将其解析为命令选项），其余一切（含中文、日文、emoji 等 UTF-8 名称及各类合法 ref）均交由 `git` 自行校验并执行；若 `git` 拒绝，由 `respondServiceError` 通过 `git_operation_failed` 的 `message` 字段透传 `git` 原生错误，前端 `describeApiError` 优先展示该 `detail`。**非 ASCII 分支的目录名末尾追加 6 位分支名摘要**：历史 slug 规则把每个汉字折叠成 `-`，`测试分支` 与 `另一分支` 会撞进同一目录并把第二次创建报成误导性的 `worktree_exists`；纯 ASCII 分支的目录派生保持逐字节不变，存量工作树不受影响。**仓库根判定（`requireGitRoot`）只认 `git rev-parse --show-prefix` 是否为空，严禁拿 `--show-toplevel` 与登记路径做字符串比较**：git 在 Windows 上输出正斜杠而平台存的是 `filepath` 规范的反斜杠形态，且 git 会把软链接/挂载点解析为物理路径，字符串比较会让真正的仓库根在 Windows 上必然被拒（历史故障）；非仓库目录返回 `not_a_git_repo`，仓库子目录返回独立的 `not_git_root`（两者修复方向不同，不得合并错误码）；git 拒绝原因由 `gitOutputLimitErr` 取出 stderr 落服务端日志（`projects: worktree refused for ...`），只留 access log 的 400 无法排障；所有文件/Git/预览接口支持可选 `worktreeId` 作用域（0 为主工作区）。项目侧边栏设置直接与 Tab 栏和 `projects-management` 路由联动，项目排序与显隐状态通过后端数据库持久化存储（`GET/PUT /api/projects/display-config`），杜绝关闭平台后重置。 | `service.go`（项目生命周期、系统项目保障与预览 Ticket、工作树服务与显示配置）、`worktree.go`（工作树创建/移除/目录解析）、`files.go`（工作区文件树、上传/删除/下载与内容读取，支持工作树作用域）、`handlers.go`（项目、工作树与文件路由）、`git.go` / `git_status.go` / `git_ops.go` / `git_diff.go`（Git CLI 操作集成、差异比对与工作树作用域） | 不知道 Agent 的存在；项目删除时协同通知 `instances` 销毁对应进程；移除工作树通过 `InstanceStopper` 停止该工作树实例。 |
| **`chat/`** | 纯模型非 Agent 直接对话系统。支持助手（Assistant）多级对话管理：支持助手专属配置（默认模型、系统提示词隐式注入模型上下文、图标配置/首字符自适应、浮窗快捷入口挂载、平台管理权限开关 `EnablePlatformTools` 与单轮最大工具步数 `MaxToolSteps` 控制）；移除固定分组锁定限制，所有助手平级可管理；对话只能在助手上新建（支持内部构建空对话 `CreateEmptyChat`、创建系统静默对话 `CreateSilent` / `CreateSilentWithMeta`、写入通知 `AppendNotice` 与外部渠道同步调度入口 `SendAndWait`）；支持无状态临时流式补全（`StreamEphemeral` / `POST /api/chats/ephemeral/stream`，复用助手默认模型与系统提示词，不落库且不污染助手历史，用于提示词润色等轻量场景）；**BOT 对话来源隔离**：`Chat` 携带 `source` 与 `bot_channel_id`，默认 `GET /api/chats` 与按助手查询（`?groupId=...`）自动过滤排除 `source='bot'` 的对话（即使渠道与快捷助手共用同一 AI 助手也不会混入快捷助手历史），仅当显式传入 `?source=bot`（及可选 `&channelId=...`）时 via `ListFiltered` 检索渠道专属对话；多模态图片上传（支持 32MiB 大请求体）、SSE 流式补全；支持流式 Function Calling / Tool Loop 调度（通过依赖反转注入中立的 `ToolExecutor` 接口及可选 `ToolPolicyResolver` 钩子）；下行生成增量与消息事件统一接入全局事件网关（`events.Manager`，channel: `chat`），彻底退役 `GET /chats/:id/events`、`StreamChat` 及废弃的内部私有事件总线（已删除 `event_bus.go`）。 | `service.go`（助手与对话管理、GetGroup 查询、CreateSilentWithMeta 与 ListFiltered 过滤、上下文系统提示词组装与 SendAndWait）、`ephemeral.go`（无状态流式补全 `StreamEphemeral` 与 SSE 路由）、`repository.go`（对话与消息持久化、来源隔离查询）、`completer.go`（调用 OpenAI 兼容端点、分片聚合 tool_calls）、`tools.go`（中立工具定义与执行接口）、`stream.go`（SSE 事件帧切分） | 严禁导入 `sessions`、`instances`、`projects` 或 Agent 契约，与 Agent 流程物理隔离；系统提示词只注入请求上下文，不在对话消息气泡中体现；事件总线统一由 `events.Manager` 调度。 |
| **`platformtools/`** | 平台自身能力工具适配层。实现 `chat.ToolExecutor` 契约，将平台的项目管理（`projects.Service`）、提示词管理（`prompts.Service`）、团队列表/协同启动（`groups.Service`）以及 Agent 会话索引与工作流操作（`sessions.Service`）封装为 OpenAI 兼容的 JSON Schema Tools（既保持向后兼容的 7 项 Steward 默认工具，又通过 `ToolCatalog` 与 `FilteredExecutor` 提供包含 `platform_list_worktrees`、`platform_list_agent_backends`、`platform_create_session`、`platform_get_session_status`、`platform_send_session_message`、`platform_interrupt_session`、`platform_list_teams`、`platform_create_collab_session` 在内的 15 项可精细授权工具，并支持通过 context `WithSessionWatchCallback` 在创建会话后自动挂载异步通知监视）；由组合根（`cmd/platform`）统一组装注入。 | `executor.go`（Steward 工具路由、`ToolCatalog` 元数据目录与 `FilteredExecutor` 白名单执行器）、`session_tools.go`（工作树查询、会话创建/状态追踪/续发/打断与团队协同触发工具） | 依赖 `projects`、`prompts`、`sessions` 与 `groups` 领域服务，不直接接触数据库与底层进程。 |
| **`bot/`** | **外部 IM 消息渠道接入与双模路由调度中心**。面向个人微信等外部消息渠道的统一接入与单渠道上下文调度中心（无独立「Bot 引擎」人设或工具白名单，直接复用 AI 助手或内置 Agent 能力）：<br>• **双模目标绑定与懒建上下文**：每个渠道工作在单渠道上下文模式，支持两种绑定模式：`assistant`（绑定平台现有 AI 助手 `ChatGroupID` + 可选 `ModelID` 覆盖，沿用该助手自身提示词与平台工具开关）与 `agent`（绑定项目 `DefaultProjectID` + 可选 `WorktreeID` + 角色 `PromptID` / `SystemPrompt` + 由组合根注入的 `defaultAgentBackend` 即内置 Agent + 可选 `AgentModel`）。创建渠道时不预先创建对话或会话；首条入站消息到达时才懒创建一条 `source='bot'` 的专属对话（绑定至 `ChatID`）或 `source='bot'`、`permission_mode='auto'`（默认自动放行）的内置 Agent 会话（绑定至 `ActiveSessionID`）。<br>• **入站串行处理与 `/new` 上下文轮转**：按渠道建立单写串行队列消费入站消息（`From != bot AccountID` 防自回环），持久化 `(channel_id, external_user_id)` 的 `context_token`；支持 `/help`、`/whoami` 与 `/new`（含 `new`、`新建会话`、`/reset` 别名，亦可通过 `POST /api/bot/channels/:id/new` 从控制台触发）：轮转创建新的 `source='bot'` 对话或重置活跃会话并在下一条消息注入 `<Role name="...">` 提示词块。<br>• **`agent` 模式同步执行与轮次监视**：`agent` 模式首条真实消息经 `sessions.CreateWithOptions(Source:"bot", BotChannelID, PermissionMode:"auto")` 派发，后续消息自动复用/续接（`Continue`）并通过 `sessions.WaitTurn(AutoResolveInteractions: true)` 等待轮次完成，提取摘要并经脱敏与按渠道 `MaxReplyLength` 分片回传。通过组合根注入 `SetWatchContextWrapper` 解耦 `platformtools` 回调绑定。 | `service.go`（核心构造、启停与共享广播）、`channels.go`（渠道 CRUD、扫码状态机与启停管理）、`inbound.go`（双模入站串行调度、`/new` 轮转与输入心跳）、`session_watch.go`（`PolicyForChat` 与异步会话监视）、`repository.go`（渠道、上下文令牌与监视持久化）、`handlers.go`（REST 路由含 `POST /bot/channels/:id/new` 与 SSE 频道快照）、`models.go`（领域 DTO 与 `TargetModeAssistant`/`TargetModeAgent` 定义） | 依赖 `core/channels`、`chat`、`sessions`、`projects`、`prompts`、`events`、`secrets` 与 `database`（不直接依赖 `platformtools`），通过组合根注入 `defaultAgentBackend` 与 `watchWrapper`，严禁导入 `internal/providers/*` 或硬编码后端常量。 |
| **`groups/`** | **团队领域服务（Team Center）**。负责团队定义（`Group`，含中控调度大脑模型 `OrchestratorModel`、中控大脑系统提示词与团队规范 `OrchestratorPrompt`）与团队专家成员纳管（`GroupMember`，直接多选复用全局角色库 `agent_roles`）；彻底移除独立分散的群组任务列表与流程任务表单，统一收敛至项目协同会话（Collab Sessions）：用户在新建会话中选择团队后，系统经 `CollabSessionIndexer` 契约调用 `sessions.Service.IndexCollabSession` 写入 `kind='collab'` 会话索引，并通过 `TouchCollabSession` 保证最后交互时间精确抬升（完全解耦 `database.AgentSession` 直接读写）；协同事件统一接入全局事件网关（`events.Manager`，channel: `tasks`）。 | `model.go`（团队领域模型/DTO）、`service.go`（业务逻辑与协同生命周期）、`repository.go`（持久化存储与成员联合查询）、`group_provider.go`（flow.GroupProvider 契约适配）、`handlers.go`（REST 路由编排） | 纯通用同构层；依赖 `roles`、`projects`、`sessions`、`tasks/flow` 与 `events`，不直接耦合底层特定 Agent 后端。 |
| **`tasks/`** | 计划任务与单 Agent 自动化调度引擎。支持标准 5/6/7 位 Cron 表达式（秒、分、时、日、月、周、年，配合前端 CronBuilder 可视化生成器、双向反解析引擎与后10次执行时间自动推断）与单次定时、并发配额控制池（最多 5 并发）、执行历史记录；任务中心已彻底退役旧版独立 `TaskTypeFlow` / `FlowTaskExecutor` 及 `/api/tasks/:id/roles`、`/api/tasks/:id/flows`、`/api/tasks/flows/*` 端点（创建/触发 `flow` 类型任务明确返回 `ErrFlowTasksNotImplementedYet`），聚焦标准单 Agent 模板自动化任务。底层协同流程中枢引擎（`internal/app/tasks/flow/`：`Engine`、`FlowTools`、`TelemetryBus`、`EventBus`）专供团队协同会话通过 `Engine.StartGroupRun` 驱动多 Agent 工作树闭环（因其包含 DB 持久化挂起状态 `waiting_user` 与步间预算控制，保留独立调度循环而不强行并入无状态 `core/agentloop.Runner`）；通过 `GroupProvider` 派发专家 Agent 时直连 `CreateInWorktree`；`TelemetryBus` 通过 `sessions.Service.SubscribeSession` 直连下游 Agent 会话实时事件流；**协同子会话过滤屏蔽**：`GetTaskSessionIDs` 联合查询所有协同流派生的底层专家子会话 ID，默认在普通会话树过滤隐藏；流式事件统一接入 `events.Manager`（channel: `tasks`，`flowSubs` 按 `busID` 引用计数，仅当最后一个客户端总线退订或 GC 清理时释放下游流订阅）。 | `scheduler.go`（后台轮询调度器）、`executor.go`（标准任务执行器）、`service.go`（任务 CRUD 与状态同步）、`flow/engine.go`（内置大脑 ReAct 协同调度引擎与工作树派发）、`flow/tools.go`（中枢 Agent 工具集）、`flow/telemetry_bus.go`（流程数据采集总线）、`flow/event_bus.go`（协同流事件分发总线） | 任务触发时调用 `sessions.Service` 创建或复用特定 Agent 会话执行，协同流中枢大脑通过 `modelconfig.Service` 与 `Completer` 驱动，通用层与底层异构 Agent 完全解耦。 |
| **`terminal/`** | Web 在线交互式终端。本地 PTY 分配（Linux POSIX PTY 与 Windows 原生 ConPTY 双向支持）、本地 Shell 自动扫描（Windows 环境下优先探测并推荐 Git-Bash，兼顾 PowerShell 7 / Windows PowerShell / CMD；Linux 探测 bash/zsh/sh）与自定义路径手动配置及合法性校验（配置由 `settings` 表 `terminal.local_shell` 持久化，本地会话统一生效）、终端字体偏好配置（`GET/PUT /api/terminal/config` 与 `POST /api/terminal/config/reset`，支持用户自定义等宽字体并以平台统一字体 `Google Sans Code` + `Noto Sans SC` 作为默认与回退栈）、远程 SSH 会话池、WebSocket 双向字符转发、终端窗口 Resize 协同、同源 Origin 防御。REST 路由错误响应全面对齐 `errorResponse` 与 `c.AbortWithStatusJSON` 统一错误枚举规范。 | `handlers.go`（WebSocket 升级与同源拦截、REST 路由）、`service.go`（会话调度、本地 Shell 与终端配置管理）、`session.go`（LocalSession / SSHSession 封装） | 调用 `internal/core/platform` 分配底层 PTY；不依赖具体 Agent 业务。 |
| **`modelconfig/`** | 平台模型服务商与模型元数据配置。管理 OpenAI 兼容服务地址、模型列表、API 凭据安全关联、端点动态解析，并按模型级区分 `llm`（对话/推理）与 `embedding`（记忆与知识库向量，含可选 `dimensions`）：`ResolveModel` / `ResolveModelByNameOrID` 严格限定为 `llm` 模型，新增 `ResolveEmbeddingModel` / `ResolveEmbeddingModelByNameOrID` / `ListEmbeddingModels` 专供 Embedding 消费，不设全局默认 Embedding 模型以防向量空间漂移。 | `service.go`（模型服务与分类型解析）、`repository.go`（配置存储） | 为 `chat`、`tasks/flow`、`builtin` 适配层与后续记忆/知识库提供隔离的模型解析与字典。 |
| **`modelprobe/`** | 模型连通性探针。提供模型服务 `/models` 抓取与按模型类型分流的连通性探针：LLM 测 `/chat/completions`，Embedding 测 `/embeddings` 并返回延迟与探测向量维度 `dimensions`。 | `probe.go`（模型抓取与 LLM/Embedding 连通性测试） | 供设置中心与模型管理页调用。 |
| **`agentmodels/`** | 平台级 Agent 模型快照与治理。持久化每个后端最近一次刷新的模型清单，并支持平台级启用/停用及配置修改（显示名称、上下文上限、图片支持）；默认读取数据库，不调用 Agent；手动刷新时调用适配器并执行增量原子合并，保留用户自定义配置与启用状态；提供单模型编辑与全量启用/清空批量接口（`PUT /agent-backends/{backend}/models/enabled`）。 | `service.go`（List/Refresh/UpdateModel/SetAllEnabled）、`repository.go`（快照读写、增量合并与批量启停）、`handlers.go`（模型 API） | 只依赖 `core/agents` 契约、注册表与数据库；不感知具体后端；不提供项目级清单。 |
| **`agentusage/`** | 平台级 Agent 使用量与配额查询服务。提供对支持配额统计的 Agent 后端（实现 `UsageReporter` 契约）的实时配额、速率限制与使用量查询（路由 `GET /api/agent-backends/{backend}/usage`）；通过统一注册表解耦异构后端，通用层不包含任何具体后端字面量，支持前端手动刷新与实时状态呈现。 | `service.go`（服务封装与类型断言）、`handlers.go`（REST 路由编排） | 纯通用同构层，仅依赖 `core/agents` 的 `Registry` 与 `UsageReporter` 契约；不感知具体后端。 |
| **`auth/`** | 用户认证鉴权与安全防御。用户密码哈希校验、Session 令牌生命周期、本机首次免命令行密码设置引导、全局 CSRF 双提交校验与自动轮转中间件。 | `middleware.go`（`RequireCSRF` / `RequireSession`）、`csrf.go`（令牌生成与双提交比对）、`handlers.go`（登录/登出/首次密码设置） | 全局路由拦截第一关。 |
| **`secrets/`** | 敏感凭据脱敏与安全存储。管理第三方 API Key 与 SSH 密码，提供流式/日志敏感数据实时脱敏过滤器。 | `store.go`（加密存储与读写）、`redact.go`（正则脱敏过滤） | 用于模型配置、终端 SSH 凭据以及防止日志泄露。 |
| **`settings/`** | 平台全局偏好设置。管理外观主题（浅色/暖阳/冷灰，移除深色；字号仅接受 12/14/16 三档，历史 12–20 值读取时归并到最近档位）、快捷助手开关、全局提示词润色助手配置（`prompt-polish.config`，`GET/PUT /settings/prompt-polish`）、全局 Agent 系统提示词（AGENTS.md）落盘与跨后端配置同步、Tab 隔离的多 Agent 后端开关配置、可执行文件路径与运行模式、dsh 守护进程空闲断开时长，以及四引擎策略配置（`EnginesSetting`：助手 Steward / 会话 BuiltinCoder / 协同 Orchestrator / 内核 Core，已移除全局 `BotConfig`）；并新增后端工具权限模式（confirm / auto）、历史读取模式（`historyMode` / `PUT /agents/:backend/history-mode`，如 `agy` vs `acp`）配置与"平台持久化会话数据"门控标志（`sessionDataOwner`，由 Descriptor 声明）。 | `service.go`（系统偏好、快捷助手开关与提示词润色助手配置）、`engines.go`（四引擎全局配置读写）、`general.go`（全局系统提示词文件管理与跨 Agent 同步）、`agents.go`（各 Backend 的配置状态、空闲超时、权限模式与历史读取模式）、`handlers_agents.go`（设置 API 与 agent DTO） | 仅消费契约的 `Catalog`，不直接感知后端实现细节；全局提示词以平台数据目录 `dataDir/AGENTS.md` 为唯一权威源，跨平台文件同步写入各后端，不依赖 Windows 受限的软链接；快捷助手与提示词润色配置独立于外观配置存储。 |
| **`proxy/`** | 动态 ContextPath 服务代理网关。将服务器静态文件目录（含目录树浏览与防穿越）或本地端口 HTTP 服务反向代理至平台单一端口；全协议透明转发、自动剥离 ContextPath 前缀、支持 WebSocket 协议升级（HMR）与端口连通性探测。 | `service.go`（CRUD、参数校验与端口探测）、`gateway.go`（动态反代与文件服务分发器）、`handlers.go`（管理 API） | 数据面（`/proxy/*`）完全免鉴权公开直通；控制面（`/api/proxies`）严格执行 Session 与 CSRF 认证；不感知具体 Agent 业务。 |
| **`prompts/`** | 平台提示词管理。管理角色类（`role`）与流程类（`flow`）提示词，支持多维度关键词与分类筛选，供角色管理、纯对话助手、多 Agent 协同流程与新建 Agent 会话作为统一权威源引用；新建 Agent 会话同时消费角色类与流程类提示词，角色类以 `<Role name="名称">`、流程类以 `<Flow name="名称">` 包裹后作为首条用户提示词发送；不再支持 `{user_prompt}` 占位符替换。 | `model.go`（模型定义）、`service.go`（CRUD 与分类过滤）、`repository.go`（持久化存储）、`handlers.go`（REST 路由） | 供平台各中心与 `platformtools` 组合调用；与具体 Agent 后端无关。 |
| **`agentdata/`** | 内置 Agent 转写数据域服务。承载"声明拥有自身会话数据"（Descriptor `OwnsSessionData`）的后端在平台数据库中的会话转写：adapter 侧经组合根注入的 `TranscriptStore` 契约读写，设置中心侧提供会话数据管理（分页列表 / 单条删除 / 批量清空，路由 `GET/DELETE /api/settings/agent-data/sessions...`）。删除时联动清理会话工作台索引行（组合根绑定 `sessions.Service.DeleteIndexByNative`），运行中的轮次拒绝删除（409 `session_busy`）；本包不出现任何后端 ID 字面量，服务的目标后端由组合根绑定。 | `store.go`（GORM 转写表读写与生命周期管理）、`handlers.go`（管理 REST API） | 只依赖 `database` 与 `core/agents`；purger 与 activity gate 为组合根注入的函数钩子，保持包的完全后端中立。 |
| **`roles/`** | 全局专家角色管理。将多 Agent 协同流程中的角色抽取为平台一等实体，统一人设名称、职责描述、执行引擎（Backend）、分配模型（Model）与标识色彩；统一关联并动态同步提示词库中的角色类提示词，供多 Agent 协同流程与对话助手按需选用与复用。 | `model.go`（角色模型与 DTO）、`service.go`（角色 CRUD 与提示词动态同步）、`repository.go`（持久化存储与平滑兼容转换）、`handlers.go`（REST API 路由） | 依赖 `core/agents` 契约与 `prompts.Service` 接口，与具体后端实现解耦。 |
| **`database/`** | 平台数据持久化基础设施。GORM 数据库连接池初始化、版本化自动迁移（当前 **v50** 迁移链：v35–v48 演进至 `agent_session_messages`；v49 为 `agent_sessions` 增加 `execution_mode`；**v50 (`create_knowledge_bases_and_system_project_fields`) 为 `projects` 增加 `system_key` 列与条件唯一索引 `idx_projects_system_key`，并新建 `knowledge_bases` 表**）。迁移历史模型与当前活动模型（`models.go`）严格解耦，废弃表结构内聚为 `migrations.go` 私有影子类型。连接池设置纯 Go SQLite 驱动 `MaxOpenConns(1)`，结合 WAL 模式、5 秒 `busy_timeout` 与 `:memory:` 内存库测试兼容性，配合 `setStatus` 状态未变跳过落库策略避免读接口触发无效写锁。 | `database.go`（SQLite 连接与连接池配置）、`migrations.go`（版本演化迁移逻辑与私有迁移模型） | 单一 SQLite 数据库；纯 Go 驱动无需系统 SQLite 动态库。 |
| **`knowledge/`** | **个人与团队 Markdown 知识库域服务与内置 MCP Provider**。以 `<dataDir>/knowledge/` 本地文件系统为文档与目录结构唯一真相源，内置不可删除的收集箱（`inbox`）并支持自定义知识库元数据持久化（`knowledge_bases`）；实现路径防穿越校验、`.md` 格式门控、YAML Frontmatter 解析注入、原子落盘、`<dataDir>/knowledge/AGENTS.md` 受控同步（含知识库清单、GTD 归档规范与记忆抑制指令），并通过 `SystemProjectEnsurer` 将知识库根目录注册为隐藏系统项目（`system_key = "knowledge"`）；实现 `coremcp.ToolProvider`（`knowledge_save_to_inbox` 写入收集箱；`knowledge_read` 一次性读取指定知识库文档完整内容）并预留 `OnDocumentChanged` 扩展钩子。 | `models.go`（DTO 与扩展钩子）、`repository.go`（`knowledge_bases` 持久化）、`fs.go`（目录扫描、路径安全校验与 Frontmatter 解析）、`agents_md.go`（`AGENTS.md` 自动生成）、`service.go`（Bootstrap/CRUD/树/文档读写重命名移动删除/写收集箱）、`mcp_provider.go`（`knowledge_save_to_inbox` / `knowledge_read`）、`handlers.go`（`/api/knowledge/*`） | 仅依赖 `core/agents`、`core/mcp`、`paths`、`projects`（窄接口）与 `database`，严禁包含后端字面量。 |
| **`mcp/`** | **平台统一 MCP 管理与聚合网关引擎**。统一纳管外部 MCP 服务（`stdio` 本地进程与 `http` Streamable HTTP）及平台内置 MCP 能力（如 `memory` 记忆服务，按 `KindBuiltin="internal"` 标识）；负责连接池监控、单服务按 ID 加锁防并发重复派生（`connectLockFor`）与重连、`env`/`headers` 凭据交由 `secrets.Store` 加密落盘；支持单工具级启停、工具别称与自定义描述覆盖（`mcp_tool_configs` 表，对内/对外统一使用生效别称与描述并路由回原始工具名），以及工具 `inputSchema` 定义查看；按 `<slug>__<tool>`（或自定义别称）暴露统一可执行工具给内置 Agent / AI 助手 / BOT；并通过 `/mcp`（Streamable HTTP + Bearer Token 鉴权，独立挂载于 `NewHTTPHandler` 以绕开浏览器 Cookie/CSRF）与子命令 `platform mcp-stdio`（启动时若未显式指定 `--listen`，由组合根通过 `atomic.Value` 动态读取实际 `net.Listen` 端口推导网关地址，完整兼容 `--listen :0` 临时端口）对外暴露统一聚合 MCP 服务；当 `autoSyncAgents` 开启或配置变更时，协同 `agents.MCPConfigSyncer` 自动写入本机支持静态配置同步的编码 Agent（如 `pi`），而基于 ACP 底座的后端（`opencode-v2` / `agy`）则通过 `MCPAutoInjector` 在会话级动态注入网关。 | | `service.go`（服务聚合、连接池、工具覆盖与外部服务冷却重连）、`gateway.go`（MCP 统一网关 HTTP / Stdio 传输与 Provider 适配）、`sync.go`（编码 Agent 同步治理）、`helpers.go`（DTO 组装、别称校验与纯工具函数）、`repository.go`（`mcp_servers` 与 `mcp_tool_configs` 持久化）、`handlers.go`（`/api/mcp/*` 管理接口）、`types.go` | 仅依赖 `core/mcp`、`core/agents`、`settings`、`secrets` 与 `database`，严禁包含后端字面量或直接导入 `providers`。 |
| **`memory/`** | **轻量级智能体长期记忆域服务与内置 MCP Provider**。提供 `global`（全局）与 `project`（项目隔离）双作用域记忆 CRUD、`agents.RedactSecrets` 入库前密钥脱敏；支持基于纯 Go SQLite `BLOB` 浮点向量 + 内存余弦相似度与中英文/CJK 分词关键词的混合检索引擎（当未配置 `embeddingModelId` 或请求失败时平滑降级为关键词 + 重要度排序，零 C 库依赖以保持 `CGO_ENABLED=0` 跨平台构建）；提供 `RecallForPrompt`（按策略配置自动拼装 `<recalled_memories>` 上下文注入）、有界后台异步提炼 Worker（`ExtractCh` 缓冲队列，每轮对话后抽取偏好/决策/经验并去重落库）以及实现 `coremcp.ToolProvider` 的内置 MCP 工具集（`memory_search` / `memory_get` / `memory_save` / `memory_update` / `memory_delete`）。 | `service.go`（CRUD、混合检索、自动召回与异步提炼 Worker）、`embedding.go`（Embedding API 调用、BLOB 编解码与余弦相似度）、`mcp_provider.go`（5 个内置 MCP 工具适配器）、`repository.go`（`memories` 持久化）、`handlers.go`（`/api/memories*` 与 `/api/settings/memory`） | 依赖 `core/mcp`、`core/agents`、`modelconfig`、`settings` 与 `database`，由组合根注册进 `mcp` 与记忆钩子。 |
| **`runtime/`** | 单实例互斥控制。通过工作目录文件锁（lockfile）防止多个服务端进程并发冲突打开同一个 SQLite 数据库。 | `single_instance.go`（跨平台文件排他锁实现） | 组合根启动时最先获取，退出时最后释放。 |
| **`paths/`** | 跨平台路径解析与安全性校验。规范化路径表示，防范 `../` 目录穿越攻击，检验项目工作区授权边界。 | `paths.go`（安全路径判定与绝对路径规范化） | 被 `projects`、`instances` 等模块作为安全基座调用。 |

---

### 2. 核心契约与抽象层（`internal/core/`）
纯定义与中立策略，**禁止依赖任何业务层或异构适配层**。

| 模块目录 | 核心职责与关键文件 |
|---|---|
| **`agents/`** | **Agent 统一核心契约**：<br>• `contracts.go`：`BackendID`、`AgentAdapter` 主接口、能力声明 `Capabilities`、标准消息/模型载荷。<br>• `events.go`：类型化轮次 `EventTurn`、标准交互事件 `EventInteraction`、流式增量事件。<br>• `extensions.go`：平台命令模型（`PlatformCommand`、`CommandCategory`：action/prompt）与可选扩展接口（`SessionCompactor`、`PermissionReplier`、`HistoryReader`、`UsageReporter`、`Diagnostician`、`MCPAutoInjector` 以及 **MCP 自动配置同步契约 `MCPConfigSyncer` / `MCPGatewayConfig` / `MCPSyncStatus`**）。<br>• `descriptor.go` & `registry.go`：后端元数据描述符（含 `SupportsMCP` 标记）、`Catalog` 目录树与全局适配器注册表。 |
| **`mcp/`** | **零外部依赖纯 Go MCP JSON-RPC 2.0 协议基座**：<br>• `types.go`：标准 MCP 工具、请求/响应与能力协议类型、`ToolProvider` 接口。<br>• `client.go`：`StdioTransport`（统一经 `platform.New().Process()` 受控派生与清理）与 `HTTPTransport`（Streamable HTTP + `text/event-stream` 响应解析）。<br>• `server.go`：统一 MCP Server（支持 HTTP Handler 与 Stdio 双向 JSON-RPC 服务循环）。<br>• `config_json.go`：公共配置文件 `ReadJSONObject` / 原子 `WriteJSONObject`（供 `opencode` / `pi` 适配层复用）。 |
| **`llm/`** | **OpenAI 兼容 HTTP 公共客户端基础**：<br>• `openai.go`：`ValidateBaseURL`、`NewPostRequest`、带秘密脱敏与响应大小保护的 `PostJSON`（供 `chat`、`memory`、`modelprobe` 复用，消除重复 HTTP/JSON 样板）。 |
| **`channels/`** | **外部 IM 渠道接入中立契约**：<br>• `contracts.go`：`ChannelDescriptor`、`ChannelAdapter` 接口（`StartQRLogin`/`PollQRLogin`/`Listen`/`Send`/`SendTyping`）、凭证载体 `Credentials`、登录态模型 `LoginSession`、上下行消息 `InboundMessage`/`OutboundMessage`、`TypingCapable` 与 `ErrSessionExpired`。<br>• `registry.go`：渠道适配器注册表 `Registry`（按渠道类型动态路由，屏蔽底层 iLink 等协议细节）。 |
| **`skills/`** | **Agent Skills 平台通用规范与技能基础设施**：<br>• `skills.go`：Skill 模型定义、YAML Frontmatter 解析与 System Prompt 技能清单格式化（`FormatSkillsForPrompt`，仅注入 name/description/location，正文由 Agent 按需 read）。<br>• `loader.go`：三层级技能发现（项目级 `<projectDir>/.skills/`、用户级 `~/.agents/skills/`、平台级 `<dataDir>/skills/`）与优先级去重；平台级目录仅供内置 Agent 的系统提示词消费，不进入会话斜杠补全（见 `sessions/`）。历史后端展开注入（`ReadSkillInstructions` / `BuildSkillInvocationPrompt` / `ResolveSkill` / `FindSkillByName`）已随斜杠命令透传改造删除。 |
| **`platform/`** | **操作系统差异化抽象**：<br>• `platform.go`：统一导出 `Process`、`PTY`（含 `ScanShells` 与 `DefaultShell` 契约）、`Terminal` 端口接口。<br>• `new_unix.go` / `new_windows.go`：Linux/Unix 与 Windows 的条件编译实现，Windows 下实现基于 Windows 10/11 `kernel32.dll` 的 ConPTY 封装与 Git-Bash/PowerShell 注册表/PATH 探测器。<br>• 子包 `policy/`、`fake/`、`unix/`、`windows/`：跨平台路径策略、测试伪造平台实现、各 OS 原生实现。 |
| **`textutil/`** | **通用文本工具**：<br>• `title.go`：依据首条消息智能截断与推导会话标题。 |

---

### 3. 异构适配层（`internal/providers/`）
具体 Agent CLI 或服务协议的物理翻译官。向组合根导出 `Descriptor` 并实现 `AgentAdapter`。

| 模块目录 | 适配模式与通信机制 | 职责说明 |
|---|---|---|
| **`opencode/`** | **共享单进程 + 通用 ACP 底座** | 封装 OpenCode CLI，内嵌组合 `internal/providers/acp.Adapter`（以 `opencode acp` 启动共享单进程并按 `SessionId` 多路复用工作区并发会话）；原生支持老会话 `session/load` 续接与历史回放、ACP `ConfigOptions` 模型探测、`SessionPrewarmer` 草稿预热、`SessionCommandLister` 原生斜杠命令发现与原文透传（后端自有命令如 `/compact` 由后端自行执行）、`PermissionReplier` 工具权限审批，以及会话级自适应 `MCPAutoInjector` 网关注入（已移除旧版 `opencode serve` REST/SSE 轮询、机器级服务管理与静态 `opencode.json` MCP 同步）。 |
| **`pi/`** | **常驻子进程 + JSON-RPC** | 以 `pi --mode rpc` 运行；通过 `--append-system-prompt` 原生挂载数据目录全局 `AGENTS.md` 文件指令；通过 stdin/stdout 全双工派发 `prompt`、`abort`、`set_model` 命令；解析 Edit Diff 增量；承接扩展 UI 的 `confirm` → 权限确认映射；`mcp_sync.go`（`SupportsMCP: true`）无损维护 `~/.pi/agent/mcp.json` 中的 `mcpServers.dev_platform` 节点挂载统一网关。 |
| **`deepseek/`** | **共享 Host 进程 + WebSocket** | 启动并监控共享的 `dsh` 服务（懒启动、30s 启动超时、支持平台设置空闲回收时长，默认 30min；注入 `DSH_AGENTS_HOME` 原生加载全局指令）；通过 WebSocket 客户端双向转发消息；管理子代理（Subagent）级联关系；该后端无原生 MCP 配置机制，Descriptor 保持 `SupportsMCP: false`。 |
| **`builtin/`** | **进程内直驱（无外部二进制）** | 平台内置主力 Coding Agent：直接驱动平台共享的 OpenAI 兼容模型服务（经组合根注入 `ModelResolver`：优先列出支持 function calling 的模型，当平台未勾选任何"支持工具调用"模型时回退列出全部可用文本模型；目录 ID 采用平台 wire model_id（跨服务同名时按 "provider/model" 限定），按标记行精确解析并兼容历史数字 ID），领域上下文模型（`context_model.go`）与 OpenAI 线缆格式在 `completer` 边界解耦；进程内自建流式 SSE 客户端与 ReAct 工具循环，支持**单步连续只读工具安全并发执行**（最多 6 并发且严格按调用/结果相邻配对落库）；工具集 `tools/` 保持 **8 项核心工作区工具**（`read` / `write` / `edit` / `ls` / `find` / `grep` / `bash` / `ask_user`；`confirm` 模式下 `read`/`ls`/`find`/`grep` 及只读无副作用 `bash` 排查命令如 `git status/diff/log`、`pwd`、`go version` 等经 `IsSafeReadOnlyBashCommand` 自动放行，高危命令 `IsHighRiskBashCommand` 触发强风险警示；`bash` 在 Windows 下优先探测 Git Bash 并回退 `cmd.exe`；`find`/`grep` 具备 `fd`/`rg` 探测优先 + 后台无阻塞按需下载至 `<dataDir>/bin` + 含 `.gitignore` 过滤的纯 Go 即时降级；`ask_user` 接入标准 `InteractionForm`）+ **2 项内核编排工具**（`todo_write` 维护已确认约束红线与 Todo 步骤清单，经 `PrepareContext` 动态贴尾防遗忘并在 `Build` 态 `BeforeTurnEnd` 核对未完成步骤；`subagent` 自动按需派生上下文隔离的只读 `explore` 探索子代理，受限于只读工具集与可配置步数预算（默认 30 步，触顶时自动执行末步无工具强制汇总防止调研成果丢失），并在 Agent 设置中支持按子代理角色独立配置模型、未配置时继承主模型）+ 经组合根动态注入的 `ExternalTools`（内置记忆与外部 MCP 工具）。具备 **双维度输出截断（2000 行 / 50KB）+ 会话级临时文件落盘自动清理（`SessionContext`）**、**Read-Before-Edit + SHA256/Size 外部变更乐观锁 + 轻量模糊匹配编辑**、**两段式改-查-验闭环（`edit`/`write` 后即时单文件语法快检 `runPostEditCheck` + `Build` 态改码未验时 `BeforeTurnEnd` 验证门禁）**、**`Plan / Build` 双态门禁（`Capabilities.PlanMode` 驱动，`Plan` 态硬拦截 `write`/`edit`/`bash` 与需审批外部 MCP）**、`TranscriptStore` 持久化（含 **Micro-Compaction 旧工具输出请求层微裁剪** 与 **Compaction Checkpoint 75% 主动压缩/溢出兜底重试**，`TranscriptPlanState` 跨重启恢复约束与清单且对 UI 回放不可见）、两层 `AGENTS.md` + 三层 Agent Skills 静态系统提示词组装、**`HookPipeline`**、**JSON Schema 前置校验**、**Doom Loop 自纠提示**、**流式瞬态错误指数退避重试**、**Steering 插队纠偏** 与 5 阶段 `PluginProvider` 契约。工具调用事件与转写严格成对，中断或取消补发 `isError` 结果保证状态闭合。 |
| **`acp/`** | **通用 ACP Stdio 协议底座（共享单进程多会话）** | 基于 `github.com/coder/acp-go-sdk` 构建的供应商中立 ACP Stdio Adapter 底座（`adapter.go`、`host.go`、`instance.go`、`session.go`、`models.go`、`normalizer.go`）；每个后端维护**全局共享长驻子进程（`sharedHost`）**并按 `SessionId` 多路复用多个工作区并发会话（`initialize` 仅握手一次，支持空闲超时自动回收与 `cmd.Wait()` 无僵尸清理）；统一承载实例状态、订阅扇出、`pending-` 延迟绑定与并发防重入、规范通知型 `session/cancel`、`session/close` 清理、**基于 `ReplayCollector` 的通用 `session/load` 历史回放收集与标准 `HistoryReader` 实现**（实时流屏蔽 `suppressUpdates` 期间采集 `user_message_chunk`/`agent_message_chunk`/`agent_thought_chunk`/`tool_call`/`tool_call_update` 并收敛切片）、**历史会话按需 `ListSessionCommands` 懒触发 `session/load` 获取真实 `available_commands`**、会话级 `Cwd` 与 `PermissionMode`（`SendMessage` > `CreateSession` > 全局设置）协议原生隔离、诚实关闭客户端侧 `fs`/`terminal` 能力声明、`ConfigOptions`（`model` + `thought_level` 变体 `#variant`）模型探测与下发、按 `McpCapabilities.Http` 自适应注入平台统一 MCP 网关（支持 HTTP 直连，否则自动降级通过 `platform mcp-stdio -url ...` HTTP→Stdio 桥接，Bearer Token 走 `Env` 注入，实现 `MCPAutoInjector`）、`session/update` 到 `NormalizedEvent` + `DeliveryGate` 归一化，并通过 Hook 供具体后端组合复用。不绑定特定 `BackendID`，也不直接向组合根注册。 |
| **`agy/`** | **共享单进程 + 通用 ACP 底座** | 封装 Google Antigravity CLI，内嵌组合 `internal/providers/acp.Adapter` 实现全局单进程多会话、ACP `ConfigOptions`（`model` + `thought_level` 变体）模型探测及会话级自适应 MCP 注入（已移除 `MCPConfigSyncer`），自身仅聚焦 `agy` 个性化扩展：纯协议启动参数（`agy acp --stdio`，目录与权限交由 ACP `Cwd` 与 `session/set_mode` 隔离，其中 `confirm` 映射为 `"default"` 尊重用户本地偏好）与工作区信任预写入（`EnsureWorkspaceTrusted`）；`usage.go` 解析 `agy -p /usage` 实现 `UsageReporter`；`history.go` 支持设置项 **`HistoryMode`** 动态切换：默认解析本地 `transcript.jsonl` / `transcript_full.jsonl`，选择 `"acp"` 时委托底座走标准 `session/load` 协议回放实现 `HistoryReader`。 |
| **`channels/wechat/`** | **个人微信 iLink Bot 长轮询 + SDK** | 实现 `core/channels.ChannelAdapter` 契约（Type=`wechat`）：`login.go` 对接 `/ilink/bot/get_bot_qrcode` 与 `/ilink/bot/get_qrcode_status` 完成二维扫码授权（含 `scaned`→`scanned` 拼写兼容及 `ilink_bot_id`/`ilink_user_id` 凭据提取）；`listen.go` 基于持久化 `get_updates_buf` 游标执行 `/ilink/bot/getupdates` 长轮询（`errcode=-14` 触发会过期状态，指数退避容错），过滤仅消费用户态入站文本（`MessageType==1` 且非 Bot 自身账号，无额外用户白名单拦截）；`adapter.go` 复用 `github.com/lib-x/ilink` 客户端完成带 `context_token` 回执的消息派发与 `SendTyping` 打字状态上报；`format.go` 提供 9 类 Markdown→纯文本清洗（`SanitizeOutput`）与按段落边界 2000 字符切分（`SplitMessage`）。 |

---

### 4. 前端应用架构（`web/src/`）

```
web/src/
  ├── api/             ── 网络传输层（client.ts 统管 CSRF，子文件映射后端 RESTful API）
  ├── stores/          ── 全局领域状态（agents, projects, settings, auth, models, chats, quickAssistant, drafts, viewport, fileTreeState, ...）
  ├── shared/          ── Provider 中性通用控件、领域状态基座与工具（Markdown、PlantUML、Color、Format；`shared/chat/` 沉淀纯逻辑与流式传输原语 `SessionEventStream` / `EventBusClient` / `useChatStream` / `chatEntries` / `sessionLog`，`shared/types/` 沉淀跨层类型契约；根层文本设施 `highlight.ts` 代码高亮切片与 `textHighlight.ts` 纯文本命中高亮（`escapeHtml` 先转义 + `highlightMatch` 后插 `<span>`，类名由调用方传入））
  │     ├── events/    ── 统一事件总线前端设施（event-bus.worker.ts 跨标签页单连接 SharedWorker：连接 error/CLOSED 后 3s 自愈重拨且状态保持 `reconnecting`（触发主线程 reconnectListeners 的带序号重订重放）、busId 所有权仲裁（首个 tab 建立 bus，后续 tab 经 init 回复采纳胜者 busId 并持久化，杜绝多 tab 各持 sessionStorage busId 互踩单连接）；UnifiedEventBusClient.ts 主线程单例与 fallback 本地 EventSource（CLOSED 同样自愈重拨）；event-types.ts 全线事件类型单一来源清单（worker 与 fallback 共享，含 `lifecycle/unknown/ready`，防漂移））
  │     ├── composables/ ── Provider 中性通用设施（useDraggablePosition.ts 浮动拖拽定位与持久化；useActivityPane.ts 会话工作区活动面板激活状态与布局控制；useSearchableOptions.ts `el-select` 的可搜索下拉选项状态（一个下拉一份查询串，自定义 `filter-method` 同时接管「主标题 + 次级说明 + chip」的过滤与命中高亮，高亮类固定 `entity-option-hit`；由 `SearchableSelect.vue` 内部调用，业务侧不再直接接 `filter-method`））
  │     ├── components/── Provider 中性业务通用控件（ModelSelect.vue 平台统一模型选择器；SearchableSelect.vue 可搜索下拉（包 `el-select`：主标题 + 次级说明两行选项、输入即过滤（次级说明参与匹配）+ 命中高亮 + 分类 chip + 收起态触发器同排显示次级说明，props 只有 `modelValue` / `options` / `placeholder` / `noDataText` / `monoLabel`（标识符在主标题上时等宽）/ `monoSub`（标识符在次级说明上时等宽）/ `labelOnly`（收起态只回显主标题，浮层仍两行），其余属性透传给 `el-select`，单选专用）；McpServerChecklist.vue（统一 MCP 启用开关与多选清单，供 AI 助手与消息渠道编辑弹窗复用）；ServerDirectoryPicker.vue 服务器目录选择器；CronBuilder.vue 可视化 Cron 生成器；RunningIndicator.vue 呼吸态标识；BackendTag.vue；BackendIcon.vue（支持 `kind === 'collab'` 协同徽标，无后端字面量）；BackendDiagnostics.vue；MarkdownPreview.vue（统一安全 Markdown + 代码高亮 + PlantUML/Mermaid 预览渲染器，供文件预览与知识库复用）；PlantumlViewer.vue；`diagrams/`：{PlantumlBlock,MermaidBlock}.vue 图表渲染块；`quick-search/`：QuickFileSearchDialog.vue + quickSearchExt.ts + quickSearchHighlight.ts；`flow/`：{FlowMessageItem,FlowRoleBadge}.vue 协同消息气泡与角色徽标）
  │     ├── utils/     ── Provider 中性工具函数（promptBlock.ts 协议化 Prompt 块文本解析与处理；modelOptions.ts 模型下拉的同一份选项目录与两行文案（主标题=模型名、次级说明=服务名），`isUsableTextModel` 严格要求 `usable && modelType === 'llm' && supportsText`，`isUsableEmbeddingModel` / `embeddingModelOptionsById` / `embeddingModelOptionsByModelId` 专供 Embedding 模型选取；按落库字段分 `modelOptionsById`（`ModelDto.id`）/ `modelOptionsByModelId`（模型 id 字符串）两个取值口径，引擎自带目录用 `modelSelectOption(value, model, provider)`）
  │     ├── styles/    ── Provider 中性样式片段（composer-select.css 统一选择器微质感样式）
  │     └── ui/        ── 历史中性 UI 原语（增量迁移至 Element Plus，已清退零引用组件）：
  │           ├── components/── 业务无关共享复合组件（`EntityFormDialog`、`ListToolbar`、`ListEmptyState`、`SearchableSelect`、`CronBuilder`、`CodeMirrorEditor` 等；原 `shared/ui/` 的 `Ui*` 原语已全部迁往 Element Plus 并清零删除）
  │           └── index.ts   ── 统一入口导出
  ├── features/        ── 业务领域垂直拆分目录（各 feature 规范化导出接口，`tests/feature-boundaries.spec.ts` 同时守卫 feature DAG 与严禁 `stores`/`shared`/`api` 反向导入 `features`）：
  │     ├── chat/      ── Agent 工作台（核心）
  │     │     ├── composer/      ── 输入框外壳组件（ChatComposerFrame.vue：外壳/弹性文本域/发送分裂菜单，四处界面共用）与高度状态机（useComposerAutosize.ts）、模型选择器、图片附件槽、斜杠命令调度器（slashActionDispatcher.ts）与多源补全（ProviderSlashSource 按会话持久化缓存真实命令并在缓存为空时按需向后端请求）、通用附件上传调度器（useAttachmentUploader.ts）与键盘快捷键控制器（useComposerKeyboard.ts）
  │     │     ├── execution/     ── SessionEventStream.ts 事件流消费与状态维护；EventBusClient.ts 会话↔统一总线装配（带序号重订触发 `ReplaySince`/resync 重放）；会话 store 的 applyTurn 在轮次结束时若仍有未收到 final 的流式条目，延迟触发 repairDanglingEntries 按 history final 快照回填（在线丢帧自愈）
  │     │     ├── interactions/  ── 权限确认卡片、表单队列、审批事件派发
  │     │     ├── pane/          ── 会话头部子组件拆分（SessionHeader.vue 接管会话头部元数据与删除触发；useActivityPane.ts 共享视图状态；原独立 WorkspacePreviewPane.vue 已物理移除并全面收敛至 features/workspace/WorkspaceDockPanel.vue；快速文件搜索已迁至 shared/components/quick-search/）
  │     │     ├── rendering/     ── MessageView.vue 消息/交互卡片渲染（纯净主对话流只渲染对话消息、问答交互卡片与权限审批卡片，剥离思考与常规工具调用）、logModel.ts 纯逻辑；图表块 {PlantumlBlock,MermaidBlock}.vue 已下沉至 shared/components/diagrams/
  │     │     ├── state/         ── 会话日志推导状态模型（sessionLog.ts）
  │     │     ├── pure/          ── 对话输入与流式传输原语（ChatComposer.vue, ChatModelSelect.vue, ChatEventBusClient.ts, useChatStream.ts, chatEntries.ts，供快捷助手及对话通道复用；旧独立纯 Chat 多栏页面已下线移除）
  │     │     └── quick/         ── 快捷助手横向方形工具栏、每次打开新建对话的 480×600 弹窗、自由拖拽定位（复用 shared/composables/useDraggablePosition）与最近对话下拉
  │     ├── workspace/ ── 平台三栏主框架（AppShell.vue，48px 紧凑一级栏与 272px 二级侧栏，z-index: 70 全圆角防遮挡折叠把手；安装 openTabs 容量裁剪守卫：轮次 running 的会话 Tab 永不被自动 trim 挤掉——被挤掉即触发无条件退订、后台流式会话失联，手动关闭仍走退订；SessionTabs 会话 Tab 右键菜单提供「刷新会话」全量刷新与「重新加载」走 Agent 增量更新 DB 历史）、分类导航条（CategoryRail.vue，48px 紧凑宽度，终端以全局悬浮窗 ProjectTerminalModal 与设置中心终端服务器配置协同提供）、全局浮动入口挂载点（quickAssistant 启动器）、会话 Tab
  │     ├── engines/   ── 平台引擎配置中心（EnginesView.vue 主视图、EnginesSidebar.vue 二级导航（`el-menu` router 模式），二级菜单顺序：助手引擎 → 会话引擎 → 协同引擎）：助手引擎（AssistantEngineView.vue，单轮最大工具调用步数与平台管理工具控制）、会话引擎（CoderEngineView.vue，单回合最大执行步数控制与工作区规范分层）、协同引擎（OrchestratorEngineView.vue，多 Agent 流程最大编排步数调度）；步数控件统一 EngineStepControl（el-input-number + el-segmented）。
  │     ├── agents/    ── 顶级 Agent 配置中心（AgentsView.vue 主视图、AgentsSidebar.vue 二级导航、AgentSettingsView.vue，将「全局设置」与各异构 Agent 后端拆分为独立子菜单项；内嵌 `BuiltinDataPanel.vue` 与 `AgentUsagePanel.vue`）。**进入 Agent 配置页零后端探测（硬契约）**：首屏只读配置（`GET /agents`、`GET /settings/agent-general`、`GET /agent-backends` 与 `GET /agent-backends/{b}/models` 的数据库快照），启动诊断（分区「重新检测」按钮）、service 状态探测（分区「检测状态」按钮，未探测前状态 chip 显示「未检测」而非猜测的「未启动」）与使用量查询（`AgentUsagePanel` 首屏显示「尚未查询」占位 + 「查询使用量」按钮）一律由运维手动触发，页面从不自动发起，也无任何定时器；全量 Element Plus（零 Ui*），保存结果只报一次 ElMessage，破坏性确认走 ElMessageBox，模型编辑走 EntityFormDialog，详见 `docs/architecture/frontend-ui-system.md`（存量迁移待办与 `Ui*` 退役棘轮）。
  │     ├── mcp/       ── 顶级 MCP 管理中心（McpView.vue 主视图、McpSidebar.vue 二级导航、McpSettingsView.vue 与 McpServerDialog / McpToolList / McpToolEditDialog / McpToolSchemaDialog，将「统一网关」「Agent 同步」「内置能力」「外部服务」四块配置拆分为独立子菜单项）。
  │     ├── organization/ ── 组织中心（OrganizationView.vue 主视图、OrgSidebar.vue 二级侧栏（`el-menu` router 模式），二级菜单顺序：AI 提示词 → AI 助手 → AI 员工 → AI 团队 → 消息渠道 → 记忆库，纯对象资产、渠道绑定与实体治理）：AI 提示词（OrgPromptsView.vue，分类管理角色类与流程类提示词资产）、AI 助手（AssistantListView.vue / AssistantEditDialog.vue，支持勾选启用 MCP 及特定 MCP 服务）、AI 员工（EmployeeListView.vue / EmployeeEditDialog.vue）、AI 团队（TeamListView.vue / TeamEditDialog.vue）、消息渠道（`channels/`：ChannelListView.vue / ChannelEditDialog.vue / ChannelQrLoginDialog.vue / ChannelChatDrawer.vue，支持绑定 AI 助手或项目+角色+内置 Agent 的双模外部 IM 渠道治理、MCP 服务勾选覆盖、单渠道上下文 `/new` 轮转与历史对话隔离查看）、**记忆库（`memories/`：MemoryListView.vue / MemoryEditDialog.vue / MemoryPolicyDialog.vue，支持全局与项目级记忆的增删改查、混合索引策略与重建向量索引）**；列表页统一复用 `shared/components/ListToolbar.vue`（工具条）与 `shared/components/ListEmptyState.vue`（loading / filtered / empty 三态），页头与节奏类来自 `shared/styles/list-page.css`；模型选择（助手默认运行大模型 / 员工运行模型 / 团队调度大脑模型 / 渠道模型覆盖 / 渠道抽屉跟随模型）统一用 `shared/components/SearchableSelect.vue` + `shared/utils/modelOptions.ts` 的一份目录（两行：模型名 / 服务名，两行都参与搜索与命中高亮），且**不预填「目录第一条」**——新建表单从空值起步由人挑模型（助手空值 = 跟随服务配置的主力模型，员工与团队靠必填校验拦住提交）
  │     ├── groups/    ── 团队协同会话工作台主体视图（CollabSessionChatView.vue，复用 shared/components/flow/FlowMessageItem.vue，通过 `@open-session` 事件委托宿主 SessionChatPanel 模态检视专家子会话以切断跨 feature 循环；团队资产 CRUD 已统一收敛至 `organization/` 组织中心）
  │     ├── projects/  ── 项目侧边栏（ProjectSidebar.vue，统管 Zone A 操作【新建项目/项目管理】/Zone B 检索与过滤/Zone C 树容器）、项目设置弹窗（ProjectSettingsDialog.vue，项目改名、路径只读、Git 状态、工作树创建/列表/移除与非 Git 说明；创建工作树的门禁取后端 `git-info` 的 `isGit`/`root`（后端真跑过 git 的权威口径），`project.isGit` 只探测 `.git` 存在与否、仅用于区块显隐，拿它当许可会让按钮亮起却必然 400；仓库子目录与 git 未识别态在创建卡片内给出 `worktree-blocked-hint` 说明并把状态徽标切为「Git 未识别」）、全局项目管理弹窗（ProjectsManagementDialog.vue，支持调整项目顺序与显隐、打开项目设置、解除登记）、项目树（ProjectTree.vue，取消定时轮询，采用本地状态就地响应与按需加载；Git 项目名称前显示 Git 标识；项目行提供新建会话（关联项目的唯一自动带入入口，路由 `projects/:projectId/sessions/new`）与项目设置入口；展开项目时加载工作树标签）、会话卡片项（ProjectSessionItem.vue，展示工作树分支标签与 `BOT` 来源徽标 `session.source === 'bot'`）、统一项目弹窗（ProjectManageDialog.vue，仅 register/create 两种模式）、新建项目弹窗（支持自定义项目名称、可视化路径选择与子目录创建）
  │     ├── proxies/   ── 服务代理的可复用部件：创建/编辑表单弹窗（ProxyEditDialog.vue，`EntityFormDialog` + `el-form` 校验）、可视化目录选择器（ProxyDirectoryPicker.vue，薄包 shared/components/ServerDirectoryPicker.vue）。旧的整页列表 ProxiesView.vue 已删除（无路由引用），代理管理唯一入口是设置中心 → 服务代理
  │     ├── models/    ── 顶级模型管理中心（ModelsView.vue 主视图、ModelsSidebar.vue 二级导航 + 顶部「新增服务」按钮，每个模型服务作为独立子菜单项；ModelServiceView.vue 参照 AI 提示词页采用三段式全高列表布局：页头展示服务名称与 API 地址/模型数量，工具条集成「获取模型 / 手动添加 / 编辑服务 / 删除服务」与类型/关键词筛选，`el-table` 内通过 `el-switch` 直接启停模型、操作列使用图标按钮，底部固定分页；ServiceFormDialog.vue 复用服务弹窗）
 │     ├── settings/  ── 设置中心（SettingsView.vue，v3 已废止居中 1080px 画布，与 Type 01 同为 100% 铺满 flex 槽，由路由页自持通栏 `.page-header` + L0 `.page-scroll-body`）：外观设置（AppearanceSettings.vue，12 款预设主题走 `el-radio-group` 卡片、字号三档、PlantUML 渲染引擎与快捷助手开关）、服务代理设置（ProxySettings.vue，`el-table` + 行内 `el-switch`）、服务连接（ConnectionSettings.vue，`el-table` + `EntityFormDialog`，「测试连接」在弹窗 `#head-extra`）、终端服务器（TerminalSettingsView.vue，字体预设 `el-select` + 字体族输入、本地 shell `el-radio-group` 卡片、SSH 服务器 `el-table` 三态空态）、设置侧边导航（SettingsNav.vue，`el-menu` router 模式，与 OrgSidebar / EnginesSidebar 同构，顺序固定：外观 → 服务代理 → 服务连接 → 终端服务器）。**全模块已 Element Plus 化（零 `Ui*`、零 `dark:` 工具类）**：页头与分区卡节奏统一来自 `shared/styles/list-page.css` 的 v3 骨架类（`.page-header` / `.page-scroll-body` 全宽画布 + `.surface-card` L1 白 + `.surface-card-head/-title/-desc` + `.inset-switch-row` L2 + `.form-measure` 880px，内嵌 `el-table` 不套），`shared/styles/settings-page.css` 已退役，`tests/settings-table-budget.spec.ts` 按满幅画布重算为 **947px** 列宽预算（1365 − 48 − 272 − 2×24 − 2×18 − 15），破坏确认走 `ElMessageBox`、结果只报一次 `ElMessage`；时间列用 `shared/format.ts` 的 `formatListTime()` 手工拼接 `YYYY-MM-DD HH:mm`。历史死代码 SettingsRolesView.vue / SettingsPromptsView.vue（提示词管理早已迁至组织中心首项）已删除；原 `BuiltinDataPanel.vue` / `AgentUsagePanel.vue` 已归位至 `features/agents/`
  │     ├── terminal/  ── Web 终端悬浮窗工作区（ProjectTerminalModal.vue 全局悬浮弹窗支持多窗口、多 Tab 拖拽缩放与多服务器连接、XtermView.vue xterm.js 核心终端画布交互、ServerDialog.vue 服务器配置弹窗）
  │     ├── tasks/     ── 计划任务管理、执行面板、任务专属对话弹窗（TasksView.vue，空态走 Type 05 `.focused-stage` + `.focused-card--wide` + `.option-card-grid` 三列特性卡）、任务侧边栏（TasksSidebar.vue，Zone A/B 走 `el-button` / `el-input` / `el-select`，状态与类型徽章走 `el-tag` 状态轨）、新建面板（TaskCreatePanel.vue，聚焦单 Agent 自动化任务，Type 04 的 880px `.form-measure` 表单）、任务详情（TaskDetailView.vue，通栏 `.page-header` + `.meta-grid-4` 四栏元数据 + KPI 分隔条 + `.surface-card--flush` 内 `el-table` 执行历史，状态一律 `el-tag`，无 `dark:` / `amber-*` / `slate-*` 硬色），`flow/` 仅保留兼容组件（`FlowMessageItem.vue`、`FlowRoleBadge.vue` 已下沉至 `shared/components/flow/`；独立 `TaskTypeFlow` / `/tasks/:id/roles` 等流程任务接口已退役）
  │     ├── knowledge/ ── 个人与团队 Markdown 知识库工作台（CategoryRail 新增顶级入口「知识库」；KnowledgeSidebar.vue 挂载于 AppShell 二级侧栏槽位展示收集箱与自定义知识库；KnowledgeView.vue 主工作区含通栏 `.page-header` 与 L1 树形目录/文档区：KnowledgeTreePane.vue 树形管理 + KnowledgeDocPane.vue 仅保留预览/源码两态切换（预览复用 shared/components/MarkdownPreview.vue 并剥离 Frontmatter 至 L2 元信息条，源码复用 CodeView.vue）+ 右侧可收折 AI 知识整理侧栏 KnowledgeOrganizerDrawer.vue（固定绑定 `organizerProjectId` 与内置 Agent 后端，复用 `SessionChatPanel` / `ChatComposerFrame` / `ModelSelect`，轮次结束或 `turn_changes` 时自动静默刷新树与计数）+ 3 个 `EntityFormDialog` 弹窗：KnowledgeBaseDialog / KnowledgeNodeDialog / KnowledgeMoveDialog）
  │     ├── prompts/   ── 提示词管理核心组件（PromptManageDialog.vue 支持角色类与流程类单选区分、promptBlock.ts 角色/流程标签构造与解析；会话首条提示词与消息渲染共用该协议）
  │     └── files/     ── 文件查看器（FileViewer.vue，支持普通查看与 Diff 双模式；CodeView.vue 基于 monaco-editor 统一承载只读查看、默认可编辑（无编辑态开关，Ctrl+S 保存、Alt+Z 切换换行）、主题与字号自适应、原生 Ctrl+F/Ctrl+G、右上角只读/未保存 chip 及选区划词批注；monaco/ 子目录封装 Vite Worker 与主题适配）、文件树与侧边栏（FileSidebar.vue / FileTree.vue，样式全面适配系统主题变量，非 Git 项目在工作区变更模式下保留顶部项目路径展示，树行不带任何行内按钮，节点操作全部收敛到右键菜单（shared/components/ContextMenu.vue：目录=展开或折叠/上传到此目录/复制相对与绝对路径/删除目录，文件=打开/下载/复制相对与绝对路径/删除文件），支持大文件上传【1 GiB 请求上限与流式写入】、实时上传进度条【`el-progress`】与滚动文件清单、下载与删除二次确认防误删）、变更展示组件（ChangeGroupList.vue / ChangeTree.vue，支持按文件夹分组（默认）与树形层级展示切换，支持暂存/取消暂存/放弃修改悬浮操作）、本地分支选择器（BranchSelector.vue，支持分支切换与快速新建）、Git 提交操作栏（GitCommitBar.vue，支持 Ctrl+Enter 快捷提交与自动暂存闭环）、Git 提交详情栏（GitCommitDetailBar.vue，展示完整 hash 与格式化日期）、Diff 预览器（DiffViewer.vue，基于 Monaco DiffEditor 与后端 originalContent/modifiedContent 高亮对比，关闭易混淆字符高亮 `unicodeHighlight.ambiguousCharacters: false`，工具栏支持上下差异行导航与一键校验存在性后切换至编辑模式）、Markdown/PlantUML/Mermaid/图片 Artifact 预览（MarkdownArtifactView.vue 预览集成 Mermaid 与 PlantUML 图表渲染和代码高亮、PlantumlArtifactView.vue 为 `.puml` 等源文件的图表预览，默认出图、预览/源码切换）、HTML 源码高亮与“🌐 预览”独立弹窗沙箱预览（HtmlArtifactView.vue、HtmlPreviewModal.vue）
  └── router.ts        ── 路由映射与鉴权守卫（SPA 路由入口）
```

#### 平台标准 UI 组件库与设计系统规范（Data Terminal）
> 详细设计系统规范、色彩 Token、字符对齐律、状态交互法则（The Move）与图标规范详见：👉 [`docs/architecture/design-system.md`](./docs/architecture/design-system.md)

1. **纯中性设计与业务解耦**：
   - 提取的业务无关组件置于 `shared/components/`，与具体业务领域（Chat、Tasks、Projects 等）彻底解耦。
   - 新建/编辑表单统一走共享外壳 `EntityFormDialog.vue`（`el-dialog` + `el-form` 行内校验），列表工具条/空态走 `ListToolbar.vue` / `ListEmptyState.vue`，可搜索下拉走 `SearchableSelect.vue`；全仓已完成 Element Plus 迁移，`Ui*` 引用计数清零（`UI_PRIMITIVE_BASELINE = 0`）。
2. **第二栏与侧边栏列表标准规范（基于 design-taste-frontend 深度重构）**：
   - 全平台第二栏（中间导航与对象索引栏：项目、任务、组织、引擎、设置）统一采用**三段式紧凑架构（Header & Actions / Search & Filter / Entity List）**，样式统一由 `shared/styles/sidebar.css` 标准化承载：
     - **Zone A 紧凑 Header 与标准化操作区**：标题高度收敛（13px，`font-weight: 600`），右侧集成 22px 微型方圆角停靠与展开控制按钮（`var(--radius, 4px)`）；操作按钮统一收敛为 26px 极简扁平微圆角按钮，前置 1.5px 几何矢量 SVG 加号图标（消除纯字符 `+`）；设置页彻底移除内部冗余二级标题，与外壳单头部绝对对齐。
     - **Zone B 紧凑检索与微过滤**：统一 26px 极简工具栏，内嵌 1.5px 细线放大镜矢量图标与一键清空按钮，移除输入框聚焦外发光（glow / ring）与外层大按钮，大幅释放首屏纵向阅读高度。
     - **Zone C 紧凑列表与导航卡片（Dense Pitch）**：
       - **层级导航**：项目树由独立的 `ProjectSidebar.vue` 包装，`ProjectTree` 采用两级树状折叠（1.5px 矢量旋转 SVG 折叠角、等宽计数徽标及悬浮快捷加号微按钮）；组织中心（含 AI 助手、团队与消息渠道）由 `OrgSidebar.vue` + 对应列表页承载；对话记录支持单会话删除与分页按需加载。
       - **实体列表项排版**（覆盖会话项、助手项、群组项、任务项、设置项）：全量采用标准紧凑卡片（徽标/状态/呼吸指示器 + 语义标题单行截断 + 悬停淡入的 18×18px 快捷操作工具条；属性元数据 + 右对齐 `tabular-nums` 等宽时间戳）。
       - **选中与激活法则（The Move）**：所有列表项激活态严格收敛为**左侧边缘 2px accent 科技蓝实线标尺（`border-l-2 border-l-[var(--color-accent,#4a8ad6)]`）** 与阶梯底色（`var(--surface-muted)`），全平台第二栏彻底清除静止投影（`box-shadow`）与毛玻璃模糊。
       - **色彩预算**：彩色严格控制在 3% 以内，任务与终端状态仅在运行/阻断错误时显色，已完成与常规状态保持中性阶梯底色。
   - **折叠/展开交互按钮**：全平台统一采用紧凑方圆角微按钮（`var(--radius, 4px)`），展开与收起按钮双向镜像对称，消除突兀的长胶囊贴边条与文字大块按钮。
   - **会话工作台解耦与右侧工作区布局联动**：彻底物理移除已废弃的会话右侧细导航栏组件（`ChatSideRail.vue`）及其孤儿状态，将原先 2600+ 行的巨石组件 `SessionChatPanel.vue` 按职责解耦拆分，抽离出独立的 `SessionHeader.vue`（承载头部状态与信息），右侧工作区采用 `WorkspaceDockPanel.vue`（已删除冗余 `WorkspacePreviewPane.vue`）+ 独立文件树面板 `WorkspaceFileTreePanel.vue`（默认隐藏，`Ctrl+\` / `Cmd+\` 切换显隐）共置于 `.workbench-right-dock` 内；在页面顶层会话 Tab 栏（SessionTabs）最右侧增设布局控制按钮，统一控制右侧工作区与文件树面板的展开与收起；`WorkspaceDockPanel` 内部采用统一的 Tab 架构排布，工作区文件树独立置于右侧 `WorkspaceFileTreePanel` 内，与文件预览区平行拖拽调宽而不互踩阅读区，关闭或隐藏文件树面板时其区域自动由文件预览区扩充；操作按钮全面纯图标化，去除冗余文字描述，留出最大的代码审阅空间；支持 `hideSideRail` 精简模式，用于任务会话查看弹窗等内嵌场景。
   - **终端操作体验增强**：在线终端（XtermView）原生集成“划选即复制”（Selection Copy）与“右键粘贴”（Contextmenu Paste），提升终端操作流体验。
3. **Data Terminal 极客终端视觉风格与 Token 规范**：
   - 全局遵循 **Data Terminal** 终端工程风格（基于 `design-taste-frontend` 开发者工具标准）：
     - **色彩预算**：视口彩色像素严格在 3% 以内；深石墨灰基调（`--ground: #0f1115`，`--surface: #14171f`），纯平 1px 细线边框（`--border: #222631`），彻底清除静止卡片阴影（`box-shadow`）与毛玻璃模糊（`backdrop-filter: blur`）。
     - **排版与对齐**：全局强制数字等宽（`font-variant-numeric: tabular-nums`），离线内嵌 Google Sans Code 与 Noto Sans SC；严禁全大写宽字距标签（micro-label 禁令）。
     - **圆角收敛**：组件外框与卡片统一收敛为平直微圆角（`--radius: 3px~4px`）。
     - **交互激活（The Move）**：所有 Tab 标签、导航项、范围选择器的激活状态统一使用紧贴底边或侧边的 1px/2px 科技蓝强调线（`--color-accent: #4a8ad6`）。
     - **纯净矢量图标系统**：全站杜绝原生 UI Emoji，统一升级为 1.5px/1.8px 细线条极简几何矢量 SVG 图标。
4. **操作体验规范统一**：
   - 弹窗操作顺序统一规范：取消按钮居左，保存/确认按钮居右；新增/编辑弹窗统一使用 `EntityFormDialog`（`el-dialog`，底栏固定「取消 + 保存」，辅助动作进 `#head-extra`），二次确认统一使用 `ElMessageBox.confirm`（440px，破坏操作配 `danger` 按钮），消除手写遮罩层；全量支持 Esc 关闭与 Tab 焦点陷阱。
   - 状态标识不得混用语义：设置中心 Agent 标签（`AgentSettings.vue`）标题后的状态圆点表示**平台启用状态**（绿=已启用、灰=未启用，取 `agent.enabled`），可执行文件检测结果只在卡片内部以徽标呈现（`agent.available` → 已检测到/未检测到）；共享侧栏卡片 `.sidebar-card-row-bottom` 默认 `align-items: center`，任何把它改成纵向堆叠的变体必须显式声明 `align-items: stretch; justify-content: flex-start; text-align: left` 并让元信息行 `width: 100%`，否则摘要与项目/时间会被水平居中。
   - **禁止在生产代码中调用浏览器原生 `window.confirm` / `window.alert` / `window.prompt`**；确认统一使用 `ElMessageBox.confirm`，操作结果/错误提示统一使用单次 `ElMessage`（持久环境前提提示使用 `el-alert`），并由 `web/src/tests/native-dialog-guard.spec.ts` 扫描源码阻断回归。
   - 破坏性/危险操作一律采用 Danger 红色警示按钮。
   - 异常状态与重试引导统一使用 `el-alert`。
```

---

### 5. 桌面客户端外壳架构（`desktop/`）

桌面端外壳由 Electron 驱动，完全解耦于 Web 端代码库与 Go 核心后端，通过同构网络代理透明桥接：

| 模块文件 | 核心职责与架构说明 |
|---|---|
| **`desktop/src/main/index.ts`** | Electron 主进程入口。负责单实例锁校验（防止重复运行）、生命周期监控（`before-quit` 级联停机）、按需拉起连接（`ensureConnectionReady`）、维护运行态活动计数（`connectionActivities`）与统一 IPC 分发（含连接打开/关闭/快捷默认绑定、顶部 Shell 菜单、目录、快捷键及按来源连接路由独立终端窗口）。 |
| **`desktop/src/main/window-manager.ts`** | 桌面端多视图池、多窗口、系统托盘与全局快捷键管理中心。主窗口加载顶部连接栏（`assets/shell.html`，仅多连接同时打开时显示 36px，单连接打开时隐藏为 0px），下方通过 `Map<connId, WebContentsView>` 管理独立 `persist:conn_<id>` 视图池；终端窗口按连接隔离为 `Map<connId, TerminalWindowEntry>`；快捷助手窗口绑定 `shortcutConnectionId`（变更时自动销毁重建）；全局快捷键与托盘通过回调委托主进程按需静默拉起绑定连接。 |
| **`desktop/src/main/shortcut-store.ts`** | 桌面端全局快捷键配置持久化存储。管理本机 `shortcuts.json`（默认 `Alt+E` 快捷助手、`Alt+T` 终端），支持保存更新与重置默认。 |
| **`desktop/src/main/icon.ts`** | 桌面端图标路径调度器。提供自适应环境感知（兼容未打包开发调试态、纯 Node.js 测试态及 asar 生产打包态），安全解析窗口与任务栏应用图标路径。 |
| **`desktop/src/main/shortcuts.ts`** | 桌面端窗口快捷键调度器。通过 `WebContents`（统一适配 `BrowserWindow` 与 `WebContentsView`）的 `before-input-event` 在输入事件下发前置阶段精确捕获快捷键，稳定支持 `Ctrl+R` / `Cmd+R`（普通重载）、`Ctrl+Shift+R` / `Cmd+Shift+R`（忽略缓存强制重载）、`F5` 刷新及 `Ctrl+Shift+I` / `Cmd+Shift+I`（切换 Electron 开发人员工具）。 |
| **`desktop/src/main/service-manager.ts`** | 本地 Go 服务端（Sidecar）生命周期调度器。在本地连接按需激活时派生 `bin/platform` 子进程，监听回环地址随机端口（`-listen 127.0.0.1:0`），自动从日志中探测绑定端口并做 `/api/health` 可达性校验（端口识别后立即解绑标准输出/标准错误流监听并清空缓冲区，防止日志无限膨胀阻塞主进程事件循环）；应用关闭时发送 SIGTERM 优雅退出，并在 5 秒超时后兜底回收，彻底消除孤儿进程。 |
| **`desktop/src/main/proxy.ts`** | 多连接本地透明反代管理器（`ProxyManager` + `ConnectionProxy`）。按 `connId` 动态分配独立 `127.0.0.1:0` 回环端口，各连接拥有独立长连接追踪与停止生命周期，互不串扰；负责 `/api`、`/proxy`、`/mcp`（携带 Bearer Token 的统一网关请求）与静态资源透明转发（TLS 证书默认严格校验证书链，仅当连接配置显式开启 `allowInsecureTls` 时才允许自签名 HTTPS；客户端提前断开时同步销毁上游请求连接；`stop()` / `closeProxy()` 主动断开该连接活跃 SSE/Keep-Alive 连接避免优雅关闭阻塞）；支持编辑远程连接端点后通过 `restartProxy()` 切断旧长连接而不影响其他连接。 |
| **`desktop/src/main/connection-store.ts`** | 多连接配置与安全凭据管理。持久化存储 `activeId`、`openIds`（已打开连接标签列表）、`shortcutConnectionId`（全局快捷键/托盘默认绑定连接）及连接列表（兼容旧版 `connections.json` 自动迁移），利用 Electron 原生 `safeStorage`（系统 Keychain / DPAPI）对敏感凭据进行操作系统级硬件加密存储。 |
| **`desktop/src/preload/index.ts`** | 业务视图 Preload 安全上下文隔离网桥。向渲染进程暴露 `window.desktopAPI`，包含连接查询/打开/断开/保存/删除/快捷默认设置、连通性探测、原生目录对话框、运行态活动上报（`reportActivity`）、主进程跳转通知（`onNavigate`）、全局快捷键配置及独立窗口/终端 Tab 控制接口。 |
| **`desktop/src/preload/shell.ts`** & **`desktop/assets/shell.html`** | 顶部 36px Host Shell 极简隔离网桥与界面（仅在同时打开多个连接时展示，单连接打开时自动隐藏）。纯原生 HTML/CSS/JS 实现多连接标签状态展示（聚焦/后台运行/待加载灰态/运行中会话与待确认交互徽标/快捷默认标识），并通过原生 `Menu.buildFromTemplate` 弹出 `+` 菜单与标签右键菜单，彻底规避 `WebContentsView` 原生层级遮挡。 |

**发布打包与图标规范**：
- **发布产物**：`./release.sh`（`make release`）一次产出两类产物并统一生成 `SHA256SUMS`：① Web 服务端包（Linux amd64/arm64、Windows amd64，内含二进制 + `web/dist` + 运维指南）；② 桌面安装包（`electron-builder`：Linux AppImage/tar.gz、Windows zip），包内以 extraResources 内嵌同架构 Go sidecar（`resources/bin/platform*`）与 `web/dist`，安装后即可本地自带后端运行。桌面应用版本默认为 `desktop/package.json` 的 `version`；发布标签为语义化版本（如 `./release.sh v0.2.0`）时自动对该版本。`web/dist` 只构建一次、两类产物共用；`--skip-desktop` / `--skip-server` 可只构建其中一类。
- **跨平台应用图标（Desktop）**：打包资源统一收敛于 `desktop/build/`（`icon.png` 对应 Linux，多尺寸 `icon.ico` 对应 Windows，`icon.icns` 对应 macOS），由 `electron-builder` 注入各平台可执行文件与快捷方式；运行时窗口图标位于 `desktop/assets/icon.png`，由 `files` 字段打包进 `app.asar` 并在主进程中加载。Windows 产物针对 Linux 交叉构建环境缺失 Wine 的问题，通过 `afterPack` 钩子（`desktop/scripts/after-pack.js`）利用纯 JavaScript PE 资源库 `resedit` 原生改写 `AI-Dev-Platform.exe` 的 PE 图标资源组（Group ID 1 / 1033），确保生成的可执行文件脱离 Electron 默认图标。
- **浏览器标签页图标（Web Favicon）**：存放在 `web/public/`（`favicon.ico` 与 `favicon.png`），经 Vite 构建自动分发至 `web/dist/`，由 `web/index.html` 声明并在 Go 静态服务与桌面透明代理中直出。

---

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
    - 新建会话联动工作区面板（`features/chat/composer/NewSessionPanel.vue`）：采用与 `SessionChatPanel` 同构布局并联动顶层统一工作区 `WorkspaceDockPanel`；头部支持「单 Agent 会话 / 团队协同会话」模式切换：单 Agent 模式支持配置具体 Agent 后端与模型，协同会话模式支持选择团队群组（实时呈现中控模型与专家成员）；提交协同会话时调用 `POST /api/groups/:id/collab-sessions`，自动创建群组任务与会话索引，并自动触发首次协同运行；重新选择关联项目或工作树时，自动清空已打开的文件预览标签、重置激活项为文件树，并驱动底层文件树自动重新拉取；支持在新建会话阶段直接划选代码生成批注卡片，首条消息创建会话时一并打包传递给 Agent。**关联项目与协同团队默认空值**：`initialProjectId` 只取路由（`props.projectId` / `route.params.projectId`），不回退「上次编辑过草稿的项目」；`watch(projects)` 与 `onMounted` 均不再自动选中 `projects[0]`，`onMounted` 也不再自动选中 `groups[0]`；路由不再指向项目时表单同步清空（KeepAlive 残留值不得留在空白入口上）；空值态**不加任何常驻文案**（placeholder 已表达未选），缺项由 `createBlockReason` 汇进发送按钮 title；`AppShell.onNewTab()`（Tab 栏「+」与 `Ctrl+N`）一律 `router.push({name:'session-new-global'})`，不再回落 `projects[0]`；项目行的「新建会话」（`ProjectTree` → `AppShell.openNewSession`）与新建会话 Tab / 顶栏项目分类回跳（读 `drafts.newSessionDraft.projectId` 拼出带项目的路由）仍照常带入，这是需求侧的显式入口。**关联项目 / 工作树 / 协同团队 / 提示词 四个下拉一律 `el-select` + `el-option`**（`UiSelectMenu` 已在此退位）：下拉项呈现两行「主标题 + 次级说明（项目路径 / 工作树路径 / 团队中枢模型 / 提示词描述）」，收起态的触发器同排两者（`#label` 槽），提示词额外带 角色 / 流程 分类 chip；四个下拉均带 `fit-input-width`（浮层宽度 = 触发器宽度，不得撑宽）与 `popper-class="entity-option-popper"`（两行高度 / 选中软底 / 右缘勾选的 `.el-*` 覆盖只挂在这个认领类下进 `theme/element-tokens.css`，见 `docs/architecture/frontend-ui-system.md` §3.4）；支持输入即过滤（次级说明命中也保留）与命中高亮（`shared/composables/useSearchableOptions.ts` + `shared/textHighlight.ts`，先转义后插标记），键盘 ↑↓ / Enter / Esc 与「第一项默认活动」用 Element Plus 原生能力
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
- **下游消费端过滤**：工作台会话模型选择器（`ModelSelect.vue`）与计划任务创建器（`TaskManageDialog.vue`）自动过滤 `enabled: false` 的模型，只向终端用户展示已启用的模型；若历史选中的模型被停用，选择器平滑回退至首个可用模型。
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
   - 中列折叠/展开由第一栏右边缘的 rail-edge-toggle 把手统一控制（CategoryRail 不再自带折叠按钮；点击已激活的一级菜单项时阻止误导航并直接收缩/浮出中列）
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
   - WindowManager 主窗口顶部加载 36px shell.html，下方通过 Map<connId, WebContentsView> 挂载视图，每个视图使用独立 partition: 'persist:conn_<id>'；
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

## 六、API 传输层与安全规范（ADR-0001）

前端与后端的数据通信拥有严格的安全架构约束：
1. **统一通信契约**：
   前端所有 API 请求必须通过 `web/src/api/client.ts` 暴露的 `get()` 和 `mutate()` 发送：
   - 读操作使用 `get<T>(url)`；
   - 写操作（`POST`/`PUT`/`DELETE`/`PATCH`）统一使用 `mutate<T>(method, url, body)`。
2. **CSRF 双提交令牌防御**：
   - 服务端在 `router.go` 将 `auth.RequireCSRF()` 挂载在 `/api` 业务组（及独立登出路由 `/api/auth/logout`）上，覆盖全部非安全控制台写请求；数据面 `/proxy/*` 与外部 MCP 网关 `/mcp` 保持免 CSRF 直通，避免拦截被反代上游应用的 POST/PUT/DELETE 写请求；
   - 令牌由传输层（`client.ts`）统一从 `auth` store 中拉取并自动轮转，禁止任何业务代码直接 `fetch`、手写 `X-CSRF-Token` 或将 `csrfToken` 作为函数参数传递；
   - 前端守卫测试 `web/src/tests/csrf-coverage.spec.ts` 会在源码静态分析层面拦截违规调用；后端 `csrf_matrix_guard_test.go` 遍历所有非安全路由测试防御有效性；
   - 测试夹具 `router_fixture_test.go` 具备反射断言，确保全平台所有微服务依赖注入完整；`openapi_guard_test.go` 严格核对全量 REST 路由与 `docs/api/openapi.yaml` 契约定义的一致性；
   - 专家角色（Roles）与提示词模板（Prompts）具备级联引用完整性保护：删除前自动校验其是否被群组（group_members）、角色（agent_roles）或对话（chat_groups/chats）引用，被引用时返回 409 Conflict（role_in_use / prompt_in_use）并阻断物理删除。
3. **HTTP 响应压缩**：
   - 中间件链为 `AccessLog → Compress(gzip) → Recovery → (/api 组挂载 RequireCSRF) → ...`；`Compress` 位于 `internal/transport/http/compress.go`，对协商了 gzip 的可压缩响应启用压缩；
   - 压缩成功时设置 `Content-Encoding: gzip`、`Vary: Accept-Encoding`，并删除 `Content-Length` 与 `Accept-Ranges`；已知 `Content-Length < 1KB` 的响应跳过；
   - SSE（`text/event-stream`）、WebSocket Upgrade、Range/206、204/304、已有 `Content-Encoding`、带 ETag 或 `Cache-Control: no-transform` 的响应一律跳过；
   - 包装器实现 `Unwrap()`，保证 SSE handler 的 `http.NewResponseController(c.Writer).SetWriteDeadline` 仍能触达底层连接。
4. **请求体上限与大文件上传**：
   - 通用管理接口应用 `limitRequestBody(1 MiB)` 防御非法大包；
   - 对话与会话接口因支持图片附件（最多 4 张 5 MiB 图片 base64 展开）配置为 32 MiB；
   - 工作区文件上传接口（`POST /api/projects/:id/files/upload`）挂载于独立上传组，放宽至 1 GiB（`maxFileUploadRequestBodyBytes`），满足大型归档、模型权重、二进制包等文件的上传需要；
   - 前端 `client.ts` 的 `mutate()` 支持 `onUploadProgress` 回调，底层通过 `XMLHttpRequest` 监听 `upload.onprogress`，在 `FileSidebar.vue` 中无缝驱动 `el-progress` 进度条、已传大小显示及滚动文件清单，上传错误独立展示不摧毁文件树。

---

## 七、新增 Agent 后端标准步骤

新增一个 Agent 后端无需改动任何前端代码，仅需以下 6 步：
1. 在 `internal/core/agents/contracts.go` 中为 `BackendID` 增加常量定义，并添加到 `BackendID.Valid()` 白名单中。
2. 新建适配器包 `internal/providers/<name>`，实现 `agents.AgentAdapter`（包含显式声明的 `Capabilities()`）。
3. 按需实现可选扩展接口：`PermissionReplier`、`HistoryReader`、`SessionPrewarmer`、`SessionCommandLister`、`MCPAutoInjector`、`Diagnostician`。
4. 在该适配器包导出 `Descriptor`（声明可执行名、色调/品牌色、展示顺序等），并编写 `descriptor_test.go`。
5. 在 `cmd/platform/main.go` 中注册适配器并加入 Catalog；启动时 `checkBackendWiring` 会自动校验注册表与 Catalog 的一致性。
6. 更新 `docs/agent-compatibility.md` 能力兼容矩阵。

---

## 八、测试体系与验证规范

每次代码变更后，必须确保以下质量门禁全部通过：

```bash
# 1. 运行核心集成检验（包含 vet、Go 全量单测、前端 Vitest 单测、前端类型检查、前端生产构建）
make verify

# 2. 运行端到端集成测试（Playwright E2E，全量套件）
make e2e
```

- **E2E 运行环境规范**：
  E2E 测试由 `web/scripts/run-e2e.mjs` 编排，默认使用 `E2E_VITE_PORT=15173` 独立端口，避免与开发者本机 5173 端口冲突；测试桩（`web/e2e/fixtures/bin/`）完整支持各后端的最新协议模式（如 Pi 的 `--mode rpc`）。
- **E2E 模型快照**：`web/e2e/global-setup.ts` 在测试开始前通过真实 API 执行一次平台 Agent 模型刷新，把模型快照写入临时数据库。产品默认只读数据库，因此这一步是测试对“运维员手动刷新”的模拟，不是产品自动刷新。
- **E2E 串行执行**：所有 spec 共享同一个后端、SQLite 数据库与机器级 opencode service，部分 spec 会停止/启动该 service，因此 `playwright.config.ts` 固定 `workers: 1`，避免跨文件竞态。

---

## 九、文档演进与维护约定（重要）

1. **同步更新约束**：
   后续当有新的功能需求、字段变动、安全策略或分层边界调整时，**必须在修改代码的同时同步更新维护本 `PROJECT.md` 文件**，严禁代码与架构文档脱节。
2. **参照源码分析同步**：
   若在开发过程中深入查阅了本机 `/data/projects/opencode`、`/data/projects/pi` 或 `/data/projects/claudian` 源码并获得了重要结论，需同步更新根目录下的 `opencode_source.md`、`pi_source.md` 或 `claudian_source.md`，保证团队沉淀长期有效。
