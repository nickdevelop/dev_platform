# dev_platform 前端 UI 规范 v3：Element Plus 基座与全站一致性契约

> **本文件是前端 UI 的唯一权威规范**，按**「一、整体规范 → 二、页面规范 → 三、组件规范」**三层结构组织。
> - **可交互模板中心（视觉、结构与骨架权威参照）**：[`docs/style-guide/frontend_style_guide_template.html`](../style-guide/frontend_style_guide_template.html)（顶栏含「统一规范铁律」与 `1·表格列表` ~ `5·独立聚焦` 5 套交互模板，内置规范标注开关、Vue 源码查看与 `light / warm / midnight` 三档主题实测）。**凡模板中心能覆盖的页面（Type 01~05），布局结构、表面层级与组件用法一律以该模板为准**。
> - **视觉附录**：[`docs/architecture/design-system.md`](./design-system.md)（v1 · Data Terminal，色彩预算、字阶、零 Emoji 纯矢量图标与动效预算继续有效；布局、页头、表面层级与弹层规范以本文与模板中心为准）。
> - **治理契约边界**：引入方式、Token 唯一覆盖点、源码守卫与组件 props 契约以本文仓库文件为准（静态 HTML 演示层的兼容写法不构成代码级契约）。
> - **文档同步义务**：本文任何契约变化，必须同步更新 [`AGENTS.md`](../../AGENTS.md)、[`PROJECT.md`](../../PROJECT.md) 与模板中心 HTML。

---

# 一、整体规范

## 1.1 平台整体视觉风格：Data Terminal

`dev_platform` 是面向工程师的长会话、高强度多 Agent 协同工作台，而非普通 SaaS 后台。核心原则：**组件来自 Element Plus，皮肤只来自平台 Token，骨架只来自五条铁律。**

| 风格维度 | 强制契约 |
|---|---|
| **平面化（Rules over Shadows）** | 静止状态零 `box-shadow`、全站禁用 `backdrop-filter: blur`。仅脱离文档流的浮层（`el-dialog` / `el-drawer` / `el-dropdown` / `el-popover` / `ElMessage` / `ElMessageBox`）允许「1px 边线 + 短距边界阴影」 |
| **发丝线分隔** | 1px `--color-border` 为主要分隔线；表头列间与输入框强边线用 `--color-border-strong`；激活标尺用 2px `--color-accent` |
| **微圆角** | 全站统一 `--radius: 3px`（`el-segmented` 因库内缩公式作为唯一例外，见 §1.5 与 §3.10） |
| **色彩预算（< 3%）** | 高饱和色彩面积严格低于视口 3%，仅用于主按钮、激活态、链接、状态/分类 chip 与 Diff；界面主要依靠**字重、留白与发丝线**分层 |
| **纯净矢量图标** | `@element-plus/icons-vue` 为首选，业务补充使用 1.5–1.8px 极简几何 SVG；**全站零 Emoji**（模板 HTML 演示空态字符 `✎` 不构成代码契约） |
| **字符网格与时间格式** | 表格、分页、下拉选项、页头与数值指标强制 `font-variant-numeric: tabular-nums`；时间列统一走 `shared/format.ts` 的 `formatListTime()` 手工拼接 `YYYY-MM-DD HH:mm`，**禁用 `toLocaleString('zh-CN')`** |
| **动效预算** | 过渡上限 `0.12s ease-out`，必须显式列出属性名（**严禁 `transition: all`**）；实心按钮 hover 轻微响应并在 `prefers-reduced-motion: reduce` 下关闭；`link` / `text` 按钮零位移；禁用 `animate-ping` 等夺取注意力的脉冲动画 |

## 1.2 整体布局架构（v4 统一左侧导航 + 主内容区 + 按需工作空间 + 居中设置弹窗）

平台工作台采用**「统一左侧导航 + 主内容区 + 右侧工作空间（仅会话态）」**的 v4 极简三栏外壳（由 `features/workspace/AppShell.vue`、`UnifiedLeftNav.vue` 与 `WorkspaceDockPanel.vue` 承载）；系统与 AI 能力设置通过居中模态弹窗 `SettingsModal.vue` 打开而不离开当前上下文；脱离外壳的独立页面（登录 / 工作台空态）走居中单卡（Type 05）。

```
┌──────────────┬───────────────────────────────────────────┬─────────────────────┐
│ ①            │ ② 主内容区 (center-stage)                 │ ③ 右侧工作空间 (按需)│
│ UnifiedLeft  │ ┌───────────────────────────────────────┐ │ 仅会话 / 新建会话   │
│ Nav (248px)  │ │ .page-header（通栏白底，1px 底边线）   │ │ 路由挂载：           │
│              │ │   [标题 20px/600] [徽章?]     .actions │ │ WorkspaceDockPanel  │
│ [主入口 6项]  │ │   .page-subtitle 12px 一句话职责      │ │                     │
│  新建会话     │ ╞═══════════════════════════════════════╡ │ · FileSidebar (full)│
│  对话         │ │ .page-tabs-bar?（Org 6项 / MCP 4项）   │ │ · 文件/Diff/Artifact │
│  知识库       │ ├───────────────────────────────────────┤ │ · + Quick Open      │
│  组织与团队   │ │ L0 画布（--color-bg 灰底，100% 铺满）  │ │ · 最大化 / 收起      │
│  MCP 与技能   │ │  ┌─ L1 .surface-card / Master-Detail ┐│ │                     │
│ ──────────── │ │  │ (Tasks/Knowledge 内嵌 270px 侧栏) ││ │  (全局 Setting 由   │
│ [最近会话]    │ │  └──────────────────────────────────┘│ │   居中 SettingsModal │
│ [手风琴项目]  │ │       ↑ 统一 24px 左对齐基准线       │ │   1040×760 承载)     │
│ [设][连][退]  │ └───────────────────────────────────────┘ │                     │
└──────────────┴───────────────────────────────────────────┴─────────────────────┘
```

### 区域职责与菜单结构

| 层级 | 组成与实现 | 菜单组织与契约 |
|---|---|---|
| **① 统一左侧导航（UnifiedLeftNav）** | `UnifiedLeftNav.vue`（默认 `248px`，支持 `200~320px` 拖拽、双击复位与 `Alt+1` 收折），L2 `--color-surface-muted` 底纹 + 1px 右边线 | 分四个固定纵向区段：<br>• **顶部主入口（6 项）**：`新建会话`、`对话`（左助手清单 / 中对话界面 / 右会话清单三列布局，对话区对齐会话对话紧凑边距）、`任务`、`知识库`、`组织与团队`、`MCP 与技能`<br>• **最近会话（跨项目）**：调用 `GET /api/sessions/recent` 优先置顶运行时与待审批会话<br>• **项目树（单展开手风琴）**：`ProjectTree.vue` 同一时间仅展开 1 个项目，头部含「显示任务会话」`el-switch size="small"` 与「管理」按钮（整合新建/打开目录到 `ProjectsManagementDialog`）<br>• **底栏（3 键）**：`设置`（呼出 `SettingsModal`）、`连接`（桌面端 `el-popover` 切换连接；Web 端禁用）、`退出` |
| **② 主内容区（Center Stage）** | `.page-header` + 可选 `.page-tabs-bar` + 主体区（`.page-list-body` 或 `.page-scroll-body`） | • **组织与 MCP**：顶部通栏 `.page-header` + `.page-tabs-bar`（组织 6 Tab / MCP 4 Tab）<br>• **任务中心**：`TasksView` 按路由分发 Type 01 全宽总览表（`TaskListPage`）、Type 02 双 Tab 详情（`TaskDetailView`）、统一新建/编辑双栏表单（`TaskFormPage`）及标准抽屉（`TaskRunDrawer`）<br>• **知识库**：`KnowledgeView` 按路由分发 Type 01 全宽总览台（`KnowledgeOverviewPage`，4 指标条 + `ListToolbar` + 表格）、专注双栏阅读编辑工作台（`KnowledgeWorkspacePage`，页头快速切换器 + 可折叠目录树 + 全宽 Markdown 预览/源码编辑）及 Type 03 滑出抽屉（`KnowledgeOrganizerDrawer`，520px `el-drawer`）<br>• **工作区首页 `/`**：渲染 `EmptyWorkspace` 居中空态卡（快捷新建会话与终端入口） |
| **③ 右侧工作空间与设置弹窗** | `WorkspaceDockPanel.vue`（仅会话/新建会话路由挂载，支持 `Alt+2`）与 `SettingsModal.vue`（1040×760 居中模态） | • `WorkspaceDockPanel` 内部通过 `FileSidebar view-mode="full"` 集成全量文件树与 Git 变更（不再拆出独立第 5 栏，移除工作区锁定按钮），支持 `+` 快速打开（`Ctrl+P`）与最大化切换<br>• `SettingsModal` 左侧固定 `204px` 导航（3 大组 9 个一级入口：偏好与交互 / 环境与连接 / AI 能力与引擎，含关键词搜索，移除左栏二级展开树与调试路由提示）：外观与显示、文档与写作（PlantUML + 提示词润色）、快捷键（桌面端）、服务连接、服务代理、终端与 SSH（内分 3 Tab）、模型服务（顶栏横向快切条）、Agent 配置（顶栏横排 + 内分 4 Tab）、引擎与插件（顶栏 3 Tab + 只读说明默认折叠） |

## 1.3 三层表面层级与全站一致性五条铁律

> 参见模板中心 Tab 0「[`统一规范铁律`](../style-guide/frontend_style_guide_template.html#L2069)」——5 个核心约束指标：**`100% 铺满`** · **`0px 抖动`** · **`L0→L1→L2`** · **`880px`** · **`480/640/720`**。

### 三层表面层级（绝不反转）

| 层级 | Token / 类名 | 职责与出现位置 | 禁止行为 |
|---|---|---|---|
| **L0 画布底座** | `--color-bg`（`.page-list-body` / `.page-scroll-body` / `.focused-stage`） | 工作区页面最底层背景 | 禁止直接当白卡容器或内部再放裸白行 |
| **L1 一级容器** | `--color-surface`（`.surface-card` / `.surface-card--flush` / `.page-header` / `.focused-card`） | 页头、表格三段式主卡、配置分区卡、元数据卡、独立聚焦单卡；**必须直接坐在 L0 灰底上**（1px `--color-border`、3px 圆角、0 阴影） | 禁止把 L1 卡片底色改为浅灰、禁止在 L1 卡上加静止阴影 |
| **L2 内嵌衬底** | `--color-surface-muted`（`.inset-switch-row` / 表头 `thead th` / `.list-band-footer` / `.el-dialog__footer` / `.option-card-item`） | **只能出现在 L1 白卡内部**，用于区分开关行、表头、分页底栏、弹窗底栏、代码/预览块 | 禁止「浅灰卡包白行」的层级反转 |

### 全站一致性五条铁律

| # | 一致性维度 | 统一收口铁律（所有页面严格对齐） |
|---|---|---|
| **1** | **容器宽度与基准线** | 工作区内**全站 100% 铺满 + 统一 24px 左对齐基准线**（`--page-pad-x`）；表单内容在 L1 卡内走 `.form-measure`（`max-width: 880px` 左对齐限宽，超宽屏不拉扁），表格吃满可用宽度。**已废除历史 1080px / 1040px 居中画布例外** |
| **2** | **唯一通栏页头** | 全站唯一 `.page-header`：**白底 `--color-surface` + 1px 底边线 + `padding: 14px 24px`**；`.page-title-row` 允许分类/状态徽章同行右置；右侧 `.page-header-actions` 统一动作槽（标准单列表留空，配置/任务/主从变体放页面级动作）；任意页面切换页头坐标 **0px 抖动** |
| **3** | **三层表面不反转** | 严格遵守 **L0 画布 → L1 白卡 → L2 浅灰内嵌块**，全站绝不反转 |
| **4** | **侧栏与控件密度** | 纯导航用 `el-menu`，业务侧栏顶部统一 `el-button / el-input size="small"`（24px），激活态统一左缘 `2px` accent |
| **5** | **弹层与校验口径** | 弹窗宽度固化 **480 / 640 / 720px** 三档（`ElMessageBox` 440px、`el-drawer` 520px），底栏固定在 L2 衬底上且**仅留「取消 + 保存」**，辅助动作强制入 `#head-extra`；字段校验走 `el-form rules` 行内 `prop` 红字，结果提示统一走单次 `ElMessage` |

## 1.4 主题与 Token 体系

### 主题预设与切换机制

- **预设声明**：`web/src/theme/presets.ts` 声明 **12 款预设主题**，由 `web/src/theme/apply.ts` 在运行时将语义 Token 投影至 `:root`（模板中心顶栏提供 `浅色 light`、`暖阳 warm`、`极光 midnight` 三档即时实测）。
- **深浅色切换契约**：`applyAppearance` 只写 `root.style.colorScheme`（`'light' | 'dark'`）。深色主题只是将 `--color-*` 调色板替换为暗色值，**严禁在 `<html>` 添加 `dark` class**（会唤醒 Tailwind 历史 `dark:` 工具类），**严禁引入 `theme-chalk/dark/css-vars.css`**。

### 核心语义 Token 清单

| 类别 | Token 名称 | 规范取值与用途说明 |
|---|---|---|
| **表面与边线** | `--color-bg` / `--color-surface` / `--color-surface-muted` | L0 画布灰底 / L1 纯白卡片底 / L2 浅灰内嵌底 |
| **文本与边框** | `--color-text` / `--color-text-muted` / `--color-border` / `--color-border-strong` | 主文本 / 次级说明与表头 / 1px 基础发丝线 / 强边线与列分隔线 |
| **主色与强调** | `--color-primary(-hover/-soft)` / `--color-on-primary` / `--color-accent(-soft)` | 主按钮与选中软底 / 主按钮文字 / 全局激活标尺（2px 线条与聚焦边框） |
| **语义状态色** | `--color-success` / `--color-warning` / `--color-danger` / `--color-info`（均含 `-soft / -border`） | 状态型 `el-tag`、提示条、确认危险按钮与表单校验红字 |
| **一级 Rail** | `--rail-bg` / `--rail-text` / `--rail-active` | 顶级窄轨独立深色基调与激活态 |
| **字体栈** | `--font-family` / `--font-mono` / `--font-size-base` | 离线内置 `'Google Sans Code', 'Noto Sans SC'`（零外网依赖）；支持 `12 / 14 / 16px` 三档基准字号 |
| **字阶梯** | `--text-size-10/11/12/13/14/20/22` | 基于 `rem` + `max()` 保底可读：页头 `20px`、小卡/侧栏标题 `13px`、弹窗标题 `14px`、正文/表格单元格/控件 `12px`、表头/行内动作/chip/hint `11px`、编号 `10px` |
| **尺度与栅格** | `--space-unit: 4px` / `--control-height: 28px` / `--radius: 3px` / `--page-pad-x: 24px` | 4px 布局栅格；控件高度档位锁定 `small 24 / default 28 / large 32`；全站水平内边距 `24px` |
| **分类色轴** | `--cat-hue-1…6` | 靛蓝/青绿/琥珀/玫红/紫/橄榄——与皮肤无关的固定色相，供 `entity-chip` 分类轨使用，在 token 层按主题向 `--color-bg` / `--color-surface` 混合 |

## 1.5 依赖引入与 Token 唯一覆盖契约

### Element Plus 引入与全局配置

| 契约项 | 强制配置 | 落点文件 |
|---|---|---|
| **模板按需解析** | `unplugin-vue-components` + `ElementPlusResolver({ noStyles: true })`，模板写 `<el-xxx>` 自动引入 JS，**不得手写 import**；`dirs: []` 禁用本地组件隐式全局注册 | `web/vite.config.ts` |
| **类型声明提交** | 自动生成的 `web/src/types/components.d.ts` **必须提交仓库**，供 `vue-tsc` 识别 `<el-*>` | `web/src/types/components.d.ts` |
| **函数式 API** | `ElMessage` / `ElMessageBox` / `ElLoading` 才从 `'element-plus'` 显式 import | 各调用处 |
| **全量单文件样式** | 引入全量 `element-plus/dist/index.css`（确保函数式 API 与动态弹层样式完整、层叠顺序确定） | `web/src/main.ts` |
| **固定层叠顺序** | 严格三段：`element-plus/dist/index.css` → `./style.css`（Tailwind + 平台 Token）→ `./theme/element-tokens.css`（覆盖层最后） | `web/src/main.ts` |
| **全局中文与弹窗居中** | `<el-config-provider :locale="zhCn" :dialog="{ alignCenter: true }">` 包住 `RouterView`——**页面不再单独写 `locale`、`align-center` 或 `top`** | `web/src/App.vue` |
| **测试环境桩** | `test.server.deps.inline: ['element-plus']` + `src/tests/setup/element-plus.ts` 提供 `ResizeObserver` 桩 | `web/vite.config.ts` |

### 唯一样式覆盖点（`web/src/theme/element-tokens.css`）

- **唯一性原则**：对 Element Plus 的任何样式干预（`--el-*` 变量、`.el-*` 选择器、密度桥接）**只允许写在 `web/src/theme/element-tokens.css`**。业务组件（`features/**` 与 `shared/**`）出现 `--el-*` / `.el-*` / 硬编码 hex 色值 / 硬编码 px 字号均由源码守卫直接阻断。
- **三种正确选择器形状**：
  1. 重指向 `:root` 变量：`html:root { --el-color-primary: ... }`（`(0,1,1)` 压过库 `(0,1,0)`）；
  2. 重指向作用域在组件自身的变量（如 `--el-segmented-*`、`--el-messagebox-*`）：`html .el-segmented { --el-...: ... }`；
  3. 覆盖库组件样式规则：`html .el-button { height: ... }`。
- **派生色阶与已知坑位**：
  - `light-3/5/7/8/9` 混向 `--color-bg`（而非白色），保证深浅色预设均成立；`dark-2` 优先映射 `--color-primary-hover`；`light-9/8` 直接映射 `*-soft / *-border`。
  - 禁止用 `!important` 救层叠；禁止把 `--el-*` 当布局工具；模板 HTML 中的 CSS 拷贝仅作演示快照，生效规则永远以仓库文件为准。
  - 库级已验证坑位：`--el-border-color-strong` 不存在（库中只有 `-dark/-darker`）；`el-button`、`el-select__wrapper`（默认 32px / 14px）、`el-form-item__label`（40px）均为硬编码，必须由 `element-tokens.css` 密度桥接统一收口；`el-segmented` 滑块是兄弟节点且使用 `base - 2px` 内缩圆角公式（故外框设为 `calc(var(--radius) + 1px)`）；`el-input` 的 `prefix/suffix` **只有插槽没有 prop**。

## 1.6 共享样式表归位

平台骨架类只允许沉淀在以下 `web/src/shared/styles/` 文件中（**均严禁出现 `.el-*` 或 `--el-*`**）：

| 文件 | 承载骨架类 | 备注与过渡约束 |
|---|---|---|
| `shared/styles/list-page.css` | 页面骨架：`.page-header(-left/-title-row/-title/-subtitle/-actions)` / `.page-list-body` / `.page-scroll-body` / `.surface-card(--flush/-head/-head-split/-title/-desc)` / `.list-band-toolbar` / `.list-band-table` / `.list-band-footer` / `.form-measure`（880px）/ `.page-tabs-bar` / `.focused-stage` / `.focused-card(--wide/-head/-body)` / `.list-page-filter` / `.inset-switch-row(-title/-desc)` / `.field-hint` / `.meta-grid-4` + `.meta-label` / `.meta-val` / `.option-card-grid` / `.option-card-item(.is-selected)` / `.status-dot-sm` / `.step-gauge-track/-fill` / `.code-pre` | v2 过渡别名 `.list-page-panel` / `.list-panel-*` 与 `settings-page.css` 的 `.settings-*` **已删除**；新增骨架类只允许加在本文件，数值一律走 `--text-size-*` / `--radius` / `--page-pad-x` token |
| `shared/styles/entity-editor.css` | 弹窗表单骨架：`.entity-dialog-head/-title/-subtitle` / `.entity-id-chip` / `.entity-dialog-foot/-actions` / `.entity-form-section` / `.entity-section-head(-split)/-title/-num/-desc` / `.entity-grid-2/3` / `.entity-col-span-2` / `.entity-switch-row/-list/-item` / `.entity-swatches/-swatch` / `.entity-mono-input` / `.path-affix` / `.entity-prompt-preview*`；浮层 `Teleport` 选项类 `.entity-option-main/-title/-sub/-tag/-hit` | 因 `el-select` 浮层 `Teleport` 到 `body`，scoped 够不到，`.entity-option-*` 必须置于此全局表 |
| `shared/styles/entity-chip.css` | 分类 chip 档位映射 `.entity-chip--<值>` → `--cat-hue-N` | 唯一声明点；新增枚举值只在此加一行 |
| `shared/styles/sidebar.css` | 业务侧栏三段式：`.sidebar-panel` / `.sidebar-actions` / `.sidebar-search-bar` / `.sidebar-filter-bar` / `.sidebar-list-container` / `.sidebar-card(+row-top/row-bottom/title/badge/meta/actions)` / `.sidebar-icon-btn` / `.sidebar-empty` | Zone A 按钮与 Zone B 搜索均由 `el-button / el-input size="small"`（24px）承担，本文件**不再自绘控件盒模型** |
| `shared/styles/workbench-tabs.css` | 工作区多 Tab 卡条（顶部 2px accent 指示条、悬浮滚轮条） | 供 `WorkspaceDockPanel` 使用 |
| `theme/element-tokens.css` | 全站唯一的 Element Plus 覆盖与密度桥接层 | 承载全部 `--el-*` 与 `.el-*` 规则 |

## 1.7 质量门禁与浏览器验收

```bash
cd web && npm run typecheck   # vue-tsc，校验全部 <el-*> 模板与组件类型
cd web && npx vitest run      # 单测 + 全部源码级边界守卫
cd web && npm run build       # 产物体积基线（入口 JS ~629 kB / CSS ~128 kB gzip）
```

| 守卫测试 | 拦截与保障范围 |
|---|---|
| `theme-tokens.spec.ts` | 消费的 `var(--x)` 必有定义；禁止组件内硬编码 px 字号与 Tailwind `text-[Npx]`；冻结 `--space-unit: 4px / --control-height: 28px / --radius: 3px` |
| `ui-element-boundary.spec.ts` | 严禁 `features/**` 与 `shared/**` 出现 `--el-*` / `.el-*`；`Ui*` 存量引用计数棘轮只准降不准升（当前基线 `94`） |
| `settings-table-budget.spec.ts` | 设置弹窗内嵌表格列宽预算：按 `SettingsModal` 弹窗主体计算 1040 − 224（左导航）− 2×20（主体内边距）− 2×18（`.surface-card`）− 2（边框）= **716px**（原 v3 满幅画布为 `947px`） |
| `native-dialog-guard.spec.ts` | 严禁生产代码调用原生 `window.confirm` / `window.alert` / `window.prompt` |
| `template-attribute-guard.spec.ts` | 校验模板属性名与字符集合法性 |
| `csrf-coverage.spec.ts` | 强制前端请求仅经 `api/client.ts` 的 `get()` / `mutate()` |

**浏览器目视验收**：每模块改动后必须在真实浏览器中验证 **浅色（light）/ 暖阳（warm）/ 极光（midnight）** 三档主题显示正常，并在 Type 01 与 Type 02/04 页面间来回切换实测 `.page-header` **0px 抖动**。该走查已沉淀为可执行守卫：`web/e2e/ui-v3-theme.spec.ts`（`npm run test:e2e -- e2e/ui-v3-theme.spec.ts`）在真实 Chromium 中逐主题断言 `.surface-card` 静止态 `box-shadow: none`、`.inset-switch-row` 圆角 `3px` + `1px` 发丝线、`document` 不在外壳背后滚动，并跨 Type 01 / 02 / 04 三类页面实测 `.page-header` 落在同一 x/y。

---

# 二、页面规范

## 2.1 平台页面归纳总览

全平台界面归纳为 **7 类标准页面模型（Type 01~07）**。其中 **Type 01~05 已由 [`docs/style-guide/frontend_style_guide_template.html`](../style-guide/frontend_style_guide_template.html) 完整覆盖（共 45 个视图与弹层），开发与改造必须以该模板为准**；Type 06（对话工作台）与 Type 07（终端与文件渲染器）暂未在模板中心建 Tab，遵循本文结构与治理约束。**严禁在 7 类之外自造第 8 类页面骨架。**

### 整体归纳 ASCII 布局总览图

```
====================================================================================================
【工作区外壳内（AppShell = UnifiedLeftNav + 主内容区 + 按需右侧工作空间，100% 铺满 + 24px 左对齐基准线）】
====================================================================================================

  [Type 01 · 表格列表页]                  [Type 02 · 配置画布页]              [Type 04 · 任务工作流页]
  ┌─────────────────────────┐             ┌─────────────────────────┐        ┌────────┬────────────────┐
  │ .page-header (白底通栏)  │             │ .page-header [保存配置] │        │业务侧栏 │ .page-header   │
  ├─────────────────────────┤             ├─────────────────────────┤        │(Zone A │ [标题][分类][态]│
  │ .page-list-body (L0 灰) │             │ .page-tabs-bar (可选)   │        │ Zone B │ [立即执行][新建]│
  │ ┌─.surface-card--flush─┐│             ├─────────────────────────┤        │ Zone C ├────────────────┤
  │ │ .list-band-toolbar   ││             │ .page-scroll-body (L0)  │        │  卡片) │ .page-scroll-  │
  │ ├──────────────────────┤│             │ ┌─.surface-card (L1 白)┐│        │        │  body (L0 灰)  │
  │ │ el-table height=100% ││             │ │ .form-measure(880px) ││        │        │ [.meta-grid-4] │
  │ │ (L2 表头 + #empty)   ││             │ │  .inset-switch-row(L2)││       │        │ ┌─执行历史表──┐ │
  │ ├──────────────────────┤│             │ └──────────────────────┘│        │        │ │ el-table铺满│ │
  │ │ .list-band-footer(L2)││             │ ┌─.surface-card (L1 白)┐│        │        │ └─────────────┘ │
  │ └──────────────────────┘│             │ │ 内嵌表格(铺满不限880)││        │        │                │
  └─────────────────────────┘             └─────────────────────────┘        └────────┴────────────────┘

  [Type 06 · 对话与工作区页]              [Type 07 · 终端与文件渲染器]
  ┌───────────┬──────────────┬───────────┐ ┌─────────────────────────┐
  │UnifiedLeft│ SessionHeader│ 右侧坞    │ │ 宿主：Dock Tab / Drawer │
  │Nav (248px)├──────────────┤ Workspace │ │  / 独立终端页面         │
  │ 5主入口   │ 消息流       │ DockPanel │ ├─────────────────────────┤
  │ 最近会话  │ (rendering/) │ FileSideb │ │ Monaco / Diff / Xterm / │
  │ 手风琴项目├──────────────┤ ar(full)  │ │ Markdown / PlantUML画布 │
  │ 底栏3键   │ Composer     │ + Preview │ └─────────────────────────┘

====================================================================================================
【脱离主文档流 / 脱离工作区外壳】
====================================================================================================

  [Type 03 · 弹窗 / 表单 / 抽屉 / 确认框]                [Type 05 · 独立聚焦页（唯一居中场景）]
  ┌─────────────────────────┐  ┌─────────────┐           ┌───────────────────────────────┐
  │ el-dialog (480/640/720) │  │ el-drawer   │           │ .focused-stage (L0 灰底居中)  │
  │  Head + [#head-extra]   │  │ (520px单列) │           │  ┌─ .focused-card (400/512) ─┐ │
  │  Body (独立滚动)        │  ├─────────────┤           │  │ .focused-card-head (L2灰) │ │
  │  Foot (L2: 取消 + 保存) │  │ ElMessageBox│           │  │ .focused-card-body (L1白) │ │
  └─────────────────────────┘  │ (440px)     │           │  └───────────────────────────┘ │
                               └─────────────┘           └───────────────────────────────┘
```

### 页面分类索引表

| 类型编号 | 页面类型 | 覆盖范围 | 模板中心权威链接（以模板为准） |
|---|---|---|---|
| **Type 01** | 表格列表页（含主从变体） | 组织中心 6 页（提示词/助手/员工/团队/渠道/记忆库）+ `ModelServiceView`（7 页） | [`1·表格列表`](../style-guide/frontend_style_guide_template.html#L2142) |
| **Type 02** | 配置画布与多标签设置页 | 设置 4 页（外观/代理/连接/终端）+ MCP + Agent（多签）+ 引擎 3 页（9 页） | [`2·配置画布`](../style-guide/frontend_style_guide_template.html#L2230) |
| **Type 03** | 弹窗、表单与抽屉 | `EntityFormDialog`（12+ 个）+ 只读/工具 `el-dialog` + `el-drawer` + `ElMessageBox`（24 个） | [`3·弹窗与表单`](../style-guide/frontend_style_guide_template.html#L2357) |
| **Type 04** | 任务详情与工作流页 | 模板参考（**任务模块已升级为 Type 01/02/03 控制台**：`TaskListPage` / `TaskDetailView` / `TaskFormPage` / `TaskRunDrawer`） | [`4·任务工作流`](../style-guide/frontend_style_guide_template.html#L2472) |
| **Type 05** | 独立聚焦页 | `LoginView` / `EmptyWorkspace`（2 页） | [`5·独立聚焦`](../style-guide/frontend_style_guide_template.html#L2497) |
| **Type 06** | 会话与工作区对话页 | `SessionChatPanel` / `NewSessionPanel` / `CollabSessionChatView` / `QuickAssistantPanel` | 模板待补（按 §2.7 与 §3 规范执行） |
| **Type 07** | 终端与文件渲染页 | `ProjectTerminalModal` / `XtermView` / `CodeView` / `DiffViewer` / Artifact 预览 | 模板待补（按 §2.8 与 §3 规范执行） |

---

## 2.2 Type 01 · 表格列表页（含主从变体）

- **模板中心权威链接**：[`docs/style-guide/frontend_style_guide_template.html` → 顶栏「1·表格列表」](../style-guide/frontend_style_guide_template.html#L2142)（含「标准单列表 / 主从实体列表」侧栏切换、数据态/加载/筛选空态/无数据态四态切换与 Vue 源码片段）。
- **覆盖页面**：组织中心 6 页（`OrgPromptsView`、`AssistantListView`、`EmployeeListView`、`TeamListView`、`ChannelListView`、`MemoryListView`）+ 模型服务主从子列表 `ModelServiceView`。

```
┌──────────────────────────────────────────────────────────────────────┐
│ .page-header  白底 · 1px 底边线 · padding: 14px 24px                 │
│   [标题 20px/600] [状态徽章?(主从变体)]     .page-header-actions(留空?) │
│   .page-subtitle 12px 一句话职责                                      │
╞══════════════════════════════════════════════════════════════════════╡
│ .page-list-body  L0 灰底（--color-bg） · padding: 12px 24px           │
│  ┌─ .surface-card--flush  L1 白卡（1px 边框 · 3px 圆角 · 0 阴影）────┐ │
│  │ .list-band-toolbar  10px 14px · 1px 底边线                       │ │
│  │   [+ 新建(主按钮)] [其他动作?]       [枚举▾120px][关键词150px][搜索][重置]│
│  ├──────────────────────────────────────────────────────────────────┤ │
│  │ .list-band-table   el-table height="100%" 接管中间自适应高度       │ │
│  │   表头：L2 浅灰 · 11px/600 · 列间 border-strong（末列不画）        │ │
│  │   数据行：12px · 行间 1px border · 单元格不画竖线 · chip 16px高     │ │
│  │   #empty → ListEmptyState（loading骨架 / filtered / empty 三态）   │ │
│  ├──────────────────────────────────────────────────────────────────┤ │
│  │ .list-band-footer  L2 浅灰衬底 · 8px 14px · 1px 顶发丝线          │ │
│  │   el-pagination size="small" background (total,sizes,prev,pager,next)│
│  └──────────────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────┘
```

**页面规范说明**：
1. **高度链与滚动锁定**：`main` → `.page-list-body` → `.surface-card--flush` → `.list-band-table` 每层必须 `flex: 1 1 auto; min-height: 0;`，由 `<el-table height="100%">` 接管滚动。工具条与底部分页永远固定在视口内。
2. **页头差异契约**：标准单列表（组织中心 6 页）`.page-header-actions` **右侧留空**，计数放进枚举下拉「`全部 (N)`」中、不放页头徽章；**主从变体**（`ModelServiceView`）允许在 `.page-title-row` 右置状态徽章，并在 `.page-header-actions` 放父级服务操作（如「测试连接」「编辑服务」）。
3. **工具条布局与紧凑度**：由 `ListToolbar.vue` 承载。左侧 `#actions` 放全局动作（`+ 新建` 为 `el-button type="primary"`）；右侧 `#filters` 为 `<form>` 表单，顺序固定为「枚举 `el-select`（`.list-page-filter` 宽 120px）→ 关键词 `el-input`（宽 150px）→ 搜索（primary）→ 重置」，控件间距 `4px`，全部使用 default `28px`（不写 `size`）。
4. **过滤生效与分页复位**：枚举下拉变更即时过滤；关键词输入为草稿态，点击搜索 / 按 Enter 提交生效；点击 ✕ 清空视作提交空关键词；点击重置回全量。**任意筛选条件变化必须将页码重置为第 1 页**，总数变小时钳制当前页。
5. **三态空态与行内交互**：`#empty` 插槽统一用 `ListEmptyState`（`loading` 贴顶 34px 行形骨架 / `filtered` 复述条件并提供重置 / `empty` 展示与导航同枚矢量图标 + 一句话 + 主动新建钮）。行内操作使用 `el-button link size="small"`，状态开关使用 `el-switch`，删除确认走 `ElMessageBox.confirm`（danger），失败提示走单次 `ElMessage`（不挂错误横幅）。

---

## 2.3 Type 02 · 配置画布与多标签设置页

- **模板中心权威链接**：[`docs/style-guide/frontend_style_guide_template.html` → 顶栏「2·配置画布」](../style-guide/frontend_style_guide_template.html#L2230)（含贴边 `el-tabs`、L1 分区卡、L2 开关行、`.form-measure` 880px 表单、全宽内嵌表格、配额条与诊断 `<pre>` 块演示）。
- **覆盖页面**：设置 4 页（外观/代理/连接/终端）+ MCP 4 页（网关/同步/内置/外部）+ Agent 配置（多标签）+ 引擎 3 页（助手/会话/协同）。

```
┌──────────────────────────────────────────────────────────────────────┐
│ .page-header  白底通栏 · padding: 14px 24px（与 Type 01 坐标 0px 抖动）│
│   [标题 20px/600]                    .page-header-actions [保存全部配置]│
├──────────────────────────────────────────────────────────────────────┤
│ .page-tabs-bar（多标签时贴边白底 · padding: 0 24px · 1px 底边线）      │
│   [● 外观与通用配置]  [● Agent 后端与诊断]    激活态 = 2px accent 下划线 │
╞══════════════════════════════════════════════════════════════════════╡
│ .page-scroll-body  L0 灰底滚动画布 · padding: 16px 24px 48px · gap 16px│
│  ┌─ .surface-card  L1 白卡（padding: 16px 18px）─────────────────────┐ │
│  │ .surface-card-head：标题 13px/600 + desc 11px      [分区动作钮?]  │ │
│  │  ┌─ .form-measure（max-width: 880px 左对齐）───────────────────┐  │ │
│  │  │ .option-card-grid（主题/字号/渲染引擎等互斥卡片）           │  │ │
│  │  │ .inset-switch-row（L2 浅灰衬底，左说明右 el-switch）       │  │ │
│  │  │ .entity-grid-2（el-form label=top，#prefix .path-affix）   │  │ │
│  │  └────────────────────────────────────────────────────────────┘  │ │
│  └──────────────────────────────────────────────────────────────────┘ │
│  ┌─ .surface-card  内嵌表格分区（★ 不套 .form-measure！）─────────────┐ │
│  │ .surface-card-head：标题 + 说明                   [新增代理]       │ │
│  │ el-table 自然高度（不写 height="100%"、不分页，直接铺满可用宽度）   │ │
│  └──────────────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────┘
```

**页面规范说明**：
1. **彻底废止居中画布例外**：配置页直接铺满工作区主区，与 Type 01 共用同一个 `.page-header` 与 `24px` 左对齐基准线（`SettingsView.vue` / `EnginesView.vue` / `AgentsView.vue` / `McpView.vue` 四张壳层已由 `1080px` 居中画布改为 100% 铺满 flex 槽，路由页自持 `.page-header` + `.page-scroll-body`，`settings-page.css` 已退役）。
2. **表单限宽、表格铺满**：表单/开关/选项卡区域在 `.surface-card` 内包裹 `.form-measure`（`max-width: 880px`，左对齐）；内嵌 `el-table` 分区**不套 `.form-measure`**，也不分页、不写 `height="100%"`，以自然高度铺满卡片宽度，确保长路径与地址完整展示。
3. **L1/L2 嵌套规范**：分区卡固定为 L1 纯白 `.surface-card`，内部开关行（`.inset-switch-row`）、互斥选项卡片（`.option-card-item`）、诊断代码框（`.code-pre`）退为 L2 浅灰（`--color-surface-muted`），绝不反转为灰卡包白行。
4. **多标签、提示与诊断**：多标签统一用贴边 `.page-tabs-bar`（可配 6px `.status-dot-sm`）；全局保存动作放在 `.page-header-actions`；仅持久阅读的前置环境提示可用 `el-alert`，操作错误仍走 `ElMessage`；配额展示使用 `.step-gauge-track / .step-gauge-fill`，诊断输出使用等宽 `<pre>` 块（`BackendDiagnostics`）。

---

## 2.4 Type 03 · 弹窗、表单与抽屉

- **模板中心权威链接**：[`docs/style-guide/frontend_style_guide_template.html` → 顶栏「3·弹窗与表单」](../style-guide/frontend_style_guide_template.html#L2357)（含 4 种弹层实时可点击演示 + 表单排版校验演示 + `EntityFormDialog` Vue 源码）。
- **覆盖范围**：12+ `EntityFormDialog` 实体编辑弹窗 + 只读/工具弹窗（Schema 查看、扫码登录、目录选择器）+ `el-drawer` 侧滑面板（如 `ChannelChatDrawer`）+ `ElMessageBox.confirm` 确认框（共 24 个弹层）。

```
 居中模态弹窗 .el-dialog（全局 alignCenter）            侧滑抽屉 .el-drawer（520px）
┌──────────────────────────────────────────┐        ┌──────────────────────────┐
│ .el-dialog__header (14px 18px)           │        │ 头部：标题+副题   [关闭]  │
│  .entity-dialog-head                     │        ├──────────────────────────┤
│   标题14/600 + [.entity-id-chip #101]    │        │ body 独立滚动            │
│   subtitle 11px           [#head-extra]  │        │  入站 L2 块 / 回复 L1 卡 │
╞══════════════════════════════════════════╡        ├──────────────────────────┤
│ .el-dialog__body (flex: 1 自滚)           │        │ 底栏：L2 固定工具条      │
│  .entity-grid-2（两列等宽 · 窄屏折一列）   │        └──────────────────────────┘
│   el-form label-position="top" + rules   │
│   SearchableSelect / el-segmented        │        破坏确认 ElMessageBox.confirm
│  .entity-form-section（01/02/03 hairline）│        ┌──────────────────────────┐
│   .inset-switch-row / .entity-switch-list│        │ 440px · 标题 + 确认正文  │
│   .entity-swatches / 可折叠预览           │        │ [取消]  [确认删除](danger)│
╞══════════════════════════════════════════╡        └──────────────────────────┘
│ .el-dialog__footer (L2 浅灰 · 12px 18px)  │  弹窗宽度只许三档：480 / 640 / 720
│                      [取消]  [保存](主)   │  max-height: calc(100vh - 48px)
└──────────────────────────────────────────┘  头部与底栏永远固定不随内容滚出视口
```

**页面规范说明**：
1. **宽度三档与溢出锁定**：`el-dialog` 宽度严格限定 **`480`（窄单字段） / `640`（标准实体表单默认） / `720`（复杂多分区如团队编排）** 三档；`ElMessageBox` 固定 `440px`、`el-drawer` 固定 `520px` 单列（注：模板演示中工具弹窗曾写 `560px`，正式代码一律归入 480/640/720 三档）。所有弹窗垂直居中由 `App.vue` 全局注入，最大高度 `calc(100vh - 48px)`，仅 body 内部滚动。
2. **底栏与头部职责分离**：新建/编辑实体弹窗统一使用 `EntityFormDialog.vue`，底栏固定在 L2 浅灰衬底上且**仅放「取消」和「保存」两个纯文字按钮**（不带图标，间距由库 `margin-left: 12px` 控制，`.entity-dialog-actions` 不额外叠加 `gap`）。「测试连接」「浏览目录」等辅助动作**强制放 `#head-extra` 槽**。只读/工具型弹窗走裸 `el-dialog`（底栏单「关闭」按钮）。
3. **表单排版与行内校验**：统一走 `entity-editor.css` 骨架（`.entity-grid-2` 两列栅格 + `.entity-col-span-2` 通栏字段 + `.entity-form-section` 带 `01/02/03` 编号与 hairline 分隔）。校验走 `el-form + rules` 行内 `prop` 红字，禁止在顶部堆砌错误字符串；提交结果只报一次 `ElMessage`。

---

## 2.5 Type 04 · 任务详情与工作流页

- **模板中心权威链接**：[`docs/style-guide/frontend_style_guide_template.html` → 顶栏「4·任务工作流」](../style-guide/frontend_style_guide_template.html#L2472)（支持侧栏选任务看详情、点击「+ 新建任务」切创建态，含 Vue 源码片段）。
- **覆盖页面**：`TasksView`、`TaskDetailView`、`TaskCreatePanel`（含 `TasksSidebar`）。

```
┌────┬──────────────┬──────────────────────────────────────────────────┐
│rail│ .sidebar-    │ .page-header  白底通栏（与 Type 01/02 完全同位）  │
│    │  panel       │  [任务标题 20px/600][分类chip·flow][状态chip·type] │
│    │ ┌──────────┐ │               .page-header-actions [立即执行][新建]│
│    │ │+ 新建任务 │ │  .page-subtitle 一句话职责                        │
│    │ ├──────────┤ ╞══════════════════════════════════════════════════╡
│    │ │筛选任务…  │ │ .page-scroll-body  L0 灰底全宽滚动                │
│    │ ├──────────┤ │  .meta-grid-4：4 枚 L1 .surface-card 元数据卡     │
│    │ │▌任务卡 1  │ │   (目标项目 / 执行引擎 / Cron 调度 / 最近运行·耗时) │
│    │ │ 标题+状态 │ │  ┌─ .surface-card  执行历史记录 ───────────────┐ │
│    │ │ meta mono│ │  │ el-table 自然高度铺满 · 等宽批次/时间/耗时列 │ │
│    │ │  ←2px    │ │  └─────────────────────────────────────────────┘ │
│    │ │  accent  │ │  （新建任务态：单张 .surface-card + .form-measure）│
└────┴──────────────┴──────────────────────────────────────────────────┘
```

**页面规范说明**：
1. **业务侧栏统一密度**：`TasksSidebar` 采用 `sidebar.css` 三段式：Zone A `+ 新建任务`（`el-button size="small" type="primary"`）、Zone B 搜索框（`el-input size="small"`）、Zone C `.sidebar-card` 双行卡片（标题 + 右侧状态 `el-tag`、底部 `project · cron` 等宽 meta），激活态左缘 `2px` accent。
2. **共享 `.page-header`（废除旧独立标题卡）**：任务标题不再放进正文卡片内、徽章不再压在标题上方；标题、分类 chip（`.entity-chip--flow`）与状态 chip（`el-tag :type`）同行置于 `.page-title-row`，主动作（「立即执行」「新建任务」或创建态的「返回详情」）放 `.page-header-actions`。
3. **详情态与创建态结构**：详情态在 `.page-scroll-body` 中先排 `.meta-grid-4`（4 枚 L1 卡片，`meta-label 11px` + `meta-val 13px/500 font-mono`），下方 L1 卡片承载全宽执行历史 `el-table`；创建态在单张 L1 `.surface-card` 内使用 `.form-measure`（880px）+ `.entity-grid-2` 排布标题、`CronBuilder`、`SearchableSelect`（关联项目/执行模型），右下方放「取消 / 创建任务」。

---

## 2.6 Type 05 · 独立聚焦页（登录 / 工作台空态）

- **模板中心权威链接**：[`docs/style-guide/frontend_style_guide_template.html` → 顶栏「5·独立聚焦」](../style-guide/frontend_style_guide_template.html#L2497)（支持切换登录认证页 / 工作台空态两种演示及 Vue 源码）。
- **覆盖页面**：`LoginView`、`EmptyWorkspace`（全站仅有的两个居中场景）。

```
           .focused-stage  L0 灰底（--color-bg）全屏垂直水平居中
    ┌────────────────────────────────────────────────────────────┐
    │ .focused-card（登录 400px）/ .focused-card--wide（空态 512px）│
    │ ┌────────────────────────────────────────────────────────┐ │
    │ │ .focused-card-head  L2 浅灰衬底 · 1px 底边线            │ │
    │ │  登录：34px 矢量图标块 + 标题 14/600 + 副题 12px        │ │
    │ │  空态：工程工作台标题 12/500 + [就绪 el-tag--success]    │ │
    │ ├────────────────────────────────────────────────────────┤ │
    │ │ .focused-card-body  L1 白底 · padding: 20px 24px 22px  │ │
    │ │  登录：el-form label=top + size="large"(32px) 输入与按钮 │ │
    │ │  空态：标题 20/600 + 副题 + 主/次导航按钮组              │ │
    │ └────────────────────────────────────────────────────────┘ │
    └────────────────────────────────────────────────────────────┘
```

**页面规范说明**：仅脱离工作台外壳（或工作台尚未打开任何对象）的这两个页面允许单卡居中；卡片维持 **3px 微圆角、1px 边框、零静止阴影**；`LoginView` 是全平台唯一允许使用 `size="large"`（32px）输入控件与通栏主按钮的表单；工作区内的任何业务页不得套用居中单卡。

---

## 2.7 Type 06 · 对话与工作区协同页（模板待补 · 按现行架构约束）

- **覆盖页面**：`SessionChatPanel`（单 Agent 会话）、`NewSessionPanel`（新建会话）、`CollabSessionChatView`（团队协同会话）、`QuickAssistantPanel`（480×600 快捷助手悬浮弹窗）。

```
┌────────────┬─────────────────────────────┬──────────────────────────┐
│UnifiedLeft │ SessionHeader               │ WorkspaceDockPanel       │
│Nav (248px) │ [BackendTag][标题][删除][工作空间]│ [工作区文件][文件Preview][+][⛶][▸]
│            ├─────────────────────────────┼──────────────────────────┤
│ 5个主入口  │  主对话流 (rendering/)       │ FileSidebar (view=full)  │
│ 跨项目最近 │  · 用户气泡（≤10行折叠）      │ （变更/提交 + 全量树）     │
│ 单展开项目 │  · 助手无边框 Markdown 答复   │ / FileViewer / CodeView  │
│ 树 (手风琴)│  · 折叠 .step-group 步骤组    │ / DiffViewer / Artifact  │
│            │  · 问答/权限交互卡片         │                          │
│            ├─────────────────────────────┤                          │
│            │ Composer 输入区（固定底部）   │                          │
│ [设][连][退]│  模型/权限/提示词/批注/发送  │                          │
└────────────┴─────────────────────────────┴──────────────────────────┘
```

**页面规范说明**：
1. **极简三栏与工作空间联动**：已移除顶栏多会话 `SessionTabs` 与最右侧第 5 栏 `WorkspaceFileTreePanel`（后台活跃流式会话通过 `openTabs` 的无头 SSE 保活池维持状态，切换依赖 `UnifiedLeftNav` 最近会话与项目树）。`SessionHeader` 仅保留 `BackendTag` + 标题 + 删除 + 最右侧工作空间纯图标切换按钮；右侧工作空间仅在会话 / 新建会话路由出现，与预览 Tab 共用 `WorkbenchTabStrip`（`shared/styles/workbench-tabs.css`，顶部 2px accent 激活线）。
2. **对话流与输入区约束**：主对话流由 `features/chat/rendering/` 自治，仅呈现用户气泡、助手 Markdown、默认折叠的思考/工具步骤组（`.step-group`）与交互确认卡片；`NewSessionPanel` 将上下文选择区置于 `ChatComposerFrame` 下方并靠左对齐，顺序固定为 `Agent`（团队协同模式下为 `协同团队`）→ `项目` → `工作树`（仅当所选项目为 Git 项目时显示），统一使用 `ContextLabelPicker.vue`（label 触发器 + 带搜索框的下拉面板，静止态零阴影、未选项目虚线占位、选中项左缘 2px accent 标尺）；其中**关联项目与协同团队默认为空且必须手选**（不自动选中第一项、不回退上次草稿的项目，新建会话只认显式入口带入的项目），空值态**不得写常驻解说文案**（placeholder 已表达未选，重复解说既挤占行宽又把实现策略讲给用户听）：发送按钮置灰并用 title 说明缺哪一项，不得用弹窗打断；快捷助手收敛为 480×600 可拖拽浮窗，不设独立一级菜单。
3. **跨层一致性**：页头、侧栏、弹层（项目设置/项目管理/快速搜索 `QuickFileSearchDialog`）与 `ContextMenu` 仍必须遵守 §1 整体规范与 §3 组件规范，不得引入第二套按钮或阴影样式。
4. **右侧工作区面板（`WorkspaceDockPanel` + `FileSidebar`）对齐 v4**：`FileSidebar` 切换至 `view-mode="full"` 同时承载全量文件树与 Git 变更（不再保留锁定 `isLocked` 按钮），头部保留 `+`（Quick Open）、最大化/还原与收起；`WorkbenchTabStrip` 条高与 `FileSidebar` 头部统一 **`36px`（4px 栅格）**、Tab 圆角与关闭钮一律 `var(--radius)`、`gap` 归 4px 档位；`外部 / 跨工作区 / Diff` 标记全部走 **`el-tag` 单一 chip 档位（16px 含 1px 描边 / `0 4px`）**，未保存脏点复用 `.status-dot-sm--warning`；空态统一走 `ListEmptyState.vue`；拖拽热区 `4px` 且 hover 高亮收敛至语义 `--color-accent-soft`。
5. **「项目列表与显示设置」弹窗（Type 03 只读/工具型）**：宽度由越界的 `820px` 归入 **`720px` 三档**，自绘 `<ul>/<li>` 表格换为 `el-table`（`show-overflow-tooltip` 兜住长名与长路径），计数标记走 `el-tag`、空态走 `ListEmptyState`；**滚动契约**：`.el-dialog__body` 为唯一滚动容器（`flex: 1` + `overflow-y: auto` + `max-height: calc(100vh - 48px)`），内部块**禁止**再叠加 `display: flex` + `max-height` —— 一旦与带 `overflow: hidden` 的 flex 子卡并存，子卡自动最小尺寸会解析为 `0` 并被压缩到上限，导致 `overflow: hidden` 静默裁切后续行且父容器 `scrollHeight == clientHeight` 不产生滚动条（历史缺陷：30 个项目仅 12 项可达）。
6. **输入区收敛为单一组件（`ChatComposerFrame.vue`）**：会话面板 / 新建会话 / 纯聊天与快捷助手四处此前各自实现的输入外壳、拖拽改高与发送快捷键菜单已全部收敛，页面侧只保留插槽内容。文本域高度是**两态状态机**（`useComposerAutosize`）：默认在 `minLines~maxLines` 之间跟随内容（会话面板 `3~10`、新建会话 `5~10`、快捷助手 `2~6`），顶部手柄一旦拖拽即转手动态并解除上限，**双击手柄恢复自适应**；行高在元素就绪后实测（外观层缩放根字号时「N 行」不失真），容器宽度变化由 `ResizeObserver` 重测（侧边栏拖宽会改变换行数），KeepAlive detach 态 `clientHeight === 0` 时跳过写入以免输入框被压扁。选择器契约：textarea 的 `id`（`#message-text` / `#first-message`）与 `data-test`（`composer-resizer` / `composer-send-btn` / `send-shortcut-toggle`）保持不变，跨界面同构。

---

## 2.8 Type 07 · 终端与文件渲染页（模板待补 · 按现行架构约束）

- **覆盖页面/视图**：`ProjectTerminalModal` + `XtermView`（Web 终端多标签悬浮窗）、`CodeView`（Monaco 编辑与批注）、`DiffViewer`（Monaco Diff）、`MarkdownArtifactView` / `PlantumlArtifactView` / `HtmlArtifactView` / `ArtifactImageView`。

```
┌─────────────────────────────────────────────────────────────────────────┐
│ 外壳容器：WorkspaceDockPanel Tab / el-dialog / el-drawer / 悬浮窗         │
│  [文件名 / 路径 / 分支 / 外部只读徽标 / 未保存 chip]       [切换/下载/关闭]│
╞═════════════════════════════════════════════════════════════════════════╡
│ 渲染器核心画布（flex: 1 1 auto; min-height: 0）                          │
│  · CodeView / DiffViewer：主题跟随 presets，Ctrl+S 保存 / Ctrl+F / Ctrl+G│
│  · XtermView：深色终端画布，划选即复制 / 右键粘贴，Alt+` 显隐            │
│  · Markdown / PlantUML / Mermaid：.markdown-body + 独立卡片容器隔离      │
└─────────────────────────────────────────────────────────────────────────┘
```

**页面规范说明**：外壳统一遵循 Type 03 或工作区面板的边框、L1/L2 表面、按钮密度与 `ContextMenu` 契约；核心代码/终端画布由渲染引擎（Monaco / xterm.js）接管并跟随主题变量切换明暗配色（禁止在视图模板中写死 `#121316` 类硬编码黑底）。

---

# 三、组件规范

> 总原则：**控件一律来自 Element Plus**（模板 `<el-*>` 由解析器自动引入、不手写 import；函数式 API 显式 import）；**同一行内禁止混用不同高度档位**；**皮肤只来自平台 Token**，业务组件 `<style>` 严禁写 `--el-*` / `.el-*` / hex 色值。

## 3.1 布局与容器骨架组件

| 组件 / 类名 | 适用场景 | 怎么使用 | 大小与间距定档 |
|---|---|---|---|
| `.page-header` | 所有工作区页面顶部（Type 01/02/04/06） | 白底通栏置于 `main` 首行，左 `.page-header-left`（`.page-title-row` + `.page-subtitle`），右 `.page-header-actions` | `padding: 14px 24px`；标题 `--text-size-20` / 600，副题 `--text-size-12`；动作按钮 gap `8px` |
| `.page-tabs-bar` | 多标签配置页紧贴页头下方（Type 02） | 包裹 `el-tabs`（可带 6px `.status-dot-sm` 状态点），激活项底部 2px accent 线 | `padding: 0 24px`，白底 + 1px 底边线 |
| `.page-list-body` / `.surface-card--flush` | Type 01 表格列表主体 | L0 灰底包裹无内边距白卡，内部严格分 `.list-band-toolbar` / `.list-band-table` / `.list-band-footer` | `.page-list-body` `padding: 12px 24px`；工具条 `10px 14px`；底栏 `8px 14px` |
| `.page-scroll-body` / `.surface-card` | Type 02/04 滚动画布与分区卡 | L0 灰底纵向滚动容器，内置多张 L1 白卡；卡片头部用 `.surface-card-head`（标题 13/600 + desc 11px + 可选右侧动作） | 画布 `padding: 16px 24px 48px`，`gap: 16px`；白卡 `padding: 16px 18px`，圆角 `3px` |
| `.form-measure` | 全宽 L1 白卡内的表单与开关区 | 包裹表单防止超宽屏拉扁；**禁止包裹内嵌 `el-table`** | `max-width: 880px; width: 100%`，左对齐 |
| `.inset-switch-row` | L1 白卡或弹窗内的独立开关行 | 浅灰 L2 衬底，左放 `.inset-switch-title` + `.inset-switch-desc`，右放 `el-switch` | `padding: 10px 14px`，title 12/500，desc 11px muted |
| `.meta-grid-4` / `.option-card-grid` | Type 04 元数据卡行 / Type 02 选项卡片组 | CSS Grid 均分多张小卡；960px 以下折为 2 列 | `gap: 12px`（4 列）或 `10px`（3 列）；元数据卡内边距 `12px 14px` |

## 3.2 导航与侧栏组件

| 组件 / 类名 | 适用场景 | 怎么使用 | 大小与激活定档 |
|---|---|---|---|
| `UnifiedLeftNav.vue` | 全局统一左侧导航栏 | 顶部 5 主入口 + 跨项目最近会话 + 单展开手风琴项目树 + 底部 3 键（设置/连接/退出） | 宽 `248px`（`200~320px` 可调）；L2 表面；激活态左缘 `2px` accent |
| `SettingsModal.vue` | 全局系统与 AI 能力设置居中弹窗 | `1040×760` 居中模态（`.settings-modal-dialog`），左侧 `224px` 含搜索与可展开二级菜单（模型/Agent/引擎），内嵌设置视图通过 `hideHeader` 隐藏重复页头 | 弹窗主体列宽预算 `716px`；子项启用圆点走 `.status-dot-sm` |
| `.page-tabs-bar` | 组织中心 / MCP 中心子路由切换 | `OrganizationView`（6 Tab）与 `McpView`（4 Tab）使用统一通栏 `.page-header` + `el-tabs` 子路由条 | 白底 + 底边线 + `2px` accent 下划线 |
| `sidebar.css`（`.sidebar-panel`） | 嵌入式 Master-Detail 业务侧栏（任务/知识库） | `TasksView` / `KnowledgeView` 内嵌 `270px` 左栏：Zone A（`.sidebar-actions`）+ Zone B（`.sidebar-search-bar`）+ Zone C（`.sidebar-list-container` + `.sidebar-card`） | Zone A/B 控件目标 `size="small"`（24px）；卡片激活左缘 `2px` accent |
| `WorkbenchTabStrip` | 右侧工作区文件与 Diff 预览 Tab | 共享 `workbench-tabs.css`，支持滚轮横滑与 `+`/最大化/收起动作 | 卡片 Tab 顶部 `2px` accent 激活指示条 |

## 3.3 按钮与交互动作组件

| 组件 | 适用场景 | 怎么使用 | 大小定档 |
|---|---|---|---|
| `el-button`（实心/常规） | 全局新建、页面保存、表单提交、重置 | 主动作 `type="primary"`；破坏动作 `type="danger"`；图标走 `:icon`（`@element-plus/icons-vue`）；弹窗底栏按钮不带图标 | **工具条与弹窗表单用 default `28px`（不写 `size`）**；侧栏顶栏用 `size="small"`（24px）；Type 05 登录用 `size="large"`（32px） |
| `el-button`（`link` / `text`） | 表格行内操作（编辑/删除/查看）、折叠展开链接 | 必须显式写 `link` + `size="small"`，相邻按钮间距由 token 层清零后由容器控制 | 高度 `24px` 命中区、字号 `11px`、零 hover 位移 |
| `EngineStepControl` | 引擎步数上限配置 | 封装 `el-input-number` + `el-segmented`（`10 / 25 / 50 / -1`）+ `.step-gauge-track` 进度量规 | 控件统一 default `28px`；量规轨道高 `6px` 全圆角 |

## 3.4 表单、输入与选择器组件

| 组件 | 适用场景 | 怎么使用 | 大小定档 |
|---|---|---|---|
| `el-form` + `el-form-item` | 所有表单（弹窗与配置画布） | `label-position="top"` + `:rules` + `prop` 行内红字校验；提交失败只提示行内错误或单次 `ElMessage` | label 高度由 token 层桥接为 `28px` / `12px` / `500` |
| `el-input` / `el-input-number` | 单行文本、密码、数字、多行文本（`type="textarea"`） | **禁止自绘 `<input>`**；前缀（如 `/proxy/`）走 `#prefix` / `#suffix` 槽 + `.path-affix`（**禁写 `prefix` prop**）；标识符输入加 `.entity-mono-input` | 工具条关键词框 `.toolbar-keyword` 宽 `150px`、高 `28px`；侧栏检索 `size="small"` `24px`；登录页 `size="large"` `32px` |
| `.entity-bare-input` / `.entity-fill-textarea` | 文档标题式输入 / 铺满正文文本域 | 平台钩子类，外框覆盖留在 token 层；`bare` 仅 hover/focus 显边框 | 继承对应表单尺寸档 |
| `el-select` | 短枚举单选（无副文本，如列表分类筛选） | 保持库单行选项；列表工具条枚举框加 `.list-page-filter`；**随数据增长的选项禁止用 `el-segmented`** | 工具条筛选 `.list-page-filter` 宽 `120px`；独立短下拉 `180px`；表单列内 `w-full`；高 `28px`、字号 `12px` |
| **`SearchableSelect.vue`** | 需展示「主标题 + 次级说明」或命中高亮的单选下拉（模型/项目/工作树/团队/提示词） | **唯一合规实现（禁页面手搭 `:filter-method` + `#label`）**：传入 `options: SelectOption[]`（`{value,label,sub?,tag?,kind?}`），支持 `monoLabel` / `monoSub` / `labelOnly`，其余属性透传 `el-select`。空值占位词必须与语义空项一字不差。模型目录统一调用 `shared/utils/modelOptions.ts`（`modelOptionsById` / `modelOptionsByModelId` / `modelSelectOption`），**禁止预填目录第一条** | 触发器高 `28px`（支持 `size` 透传）；内置 `fit-input-width`（浮层严格等于触发器宽）；`popper-class="entity-option-popper"` 展开两行选项 |
| `el-segmented` | 弹窗或配置区 2~4 项固定互斥切换（如提示词来源、步数档位） | **禁止用于动态列表筛选**；外框与滑块圆角走 token 层同心公式 | default `28px`（`12px` 字），small `24px`（`11px` 字） |
| `el-radio-group` + `.option-card` | 成块互斥配置项（主题、字号、本地 Shell、渲染引擎） | `el-radio` 挂 `.option-card` 由 token 层桥接描边与选中态，页面禁写 `.el-radio__label` | 卡片内边距 `10px 12px`、圆角 `3px` |
| `el-switch` | 布尔启用/停用（行内表列、`.inset-switch-row`、`.entity-switch-list`） | 与服务端切换绑定时配合防抖/loading 或乐观反馈 | 库标准紧凑比例（约 30×16px 视觉档） |
| `el-checkbox-group` / `McpServerChecklist` | 多选勾选（团队成员编制 / MCP 服务勾选） | 团队成员用 `el-checkbox` 卡片网格勾选并回显主面板；MCP 开关清单复用 `McpServerChecklist.vue` | 随栅格列宽自适应 |
| `CronBuilder.vue` / `.entity-swatches` / `el-date-picker` | Cron 调度 / 6 色标识点 / 日期时间 | Cron 统一复用 `CronBuilder`；6 色标识点走 `.entity-swatches`；日期时间直接用 `el-date-picker / el-time-picker` | 表单栅格内 `w-full`、高 `28px` |
| **`ChatComposerFrame.vue`** | **对话输入区唯一外壳（Type 06）**：会话面板、新建会话、纯聊天与快捷助手共用，禁止再在任何界面自绘 `.composer-box` / 手搭发送按钮 | 内部拥有：边框外壳与聚焦态、弹性文本域（`useComposerAutosize` 状态机：自适应 ↔ 拖拽手动态，双击手柄复位）、顶部拖拽手柄、发送/停止主按钮与提交快捷键菜单（含点击外部关闭）。业务侧经插槽注入：`#overlay`（`@` / 斜杠补全浮层，经 `@ready` 取 textarea）、`#tags`（提示词与引用会话胶囊、代码批注卡）、`#attachments`（图片托盘）、`#bar-left` / `#bar-right`（附件按钮、模型选择、上下文量规、润色按钮）。快捷键状态仍由调用方 `useComposerKeyboard` 持有并作为 props 传入（占位文案要读它） | 文本域 `14px / 1.5`；**弹性高度按行换算**：会话面板与纯聊天 `3~10` 行、新建会话 `5~10` 行、快捷助手 `compact` `2~6` 行，上下限由 CSS `min/max-height` 夹住（= `实测行高 × 行数`），超限内部滚动；拖拽手动态解除上限，绝对边界 `36~600px`；控件与按钮 `28px` / `var(--radius)` |

## 3.5 数据表格、工具条、分页与空态/骨架组件

| 组件 | 适用场景 | 怎么使用 | 大小与排版定档 |
|---|---|---|---|
| `el-table` | Type 01 主体列表；Type 02/04 内嵌表格 | Type 01 必写 `height="100%"`；Type 02/04 用自然高度不分页；操作列 `fixed="right"`；长文本列开启 `show-overflow-tooltip`；数字/ID/时间列加 `font-mono` | 行高约 `33px`（cell `5px/7px` padding）；表头 L2 浅灰 `11px/600` + 列间 `border-strong`（末列无右线）；数据行 `12px` 仅画横线 |
| `ListToolbar.vue` | Type 01 列表页顶部工具条 | `#actions` 放左动作，`#filters` 放右筛选框（枚举在前），组件内置搜索/重置按钮与 `<form>` 回车提交 | 内边距 `10px 14px`；筛选控件间距 `4px`；全部控件 `28px` |
| `el-pagination` | Type 01 列表底栏 `.list-band-footer` | **必写 `size="small"` + `background`**，`layout="total, sizes, prev, pager, next"`，`:page-sizes="[10, 20, 50]"`（不配 jumper） | 页码方块 `24px`、整条统一 `12px` 等宽数字、当前页实心主色 |
| `ListEmptyState.vue` | 表格 `#empty` 插槽三态展示 | 通过 `:state="'loading' \| 'filtered' \| 'empty'"` 驱动：loading 贴顶 34px 行形骨架、filtered 给重置退路、empty 给同源矢量图标与新建钮 | 行骨架每行高 `34px`（与表格行高一致）；空态矢量框 `34×34px` |
| `el-empty` / `el-skeleton` | 非表格域大空态或局部骨架 | 常规空态用 `el-empty`；工作台主空态用 Type 05；骨架使用 `--el-fill-color-light` 无炫光脉冲 | 按所属容器居中或撑满 |

## 3.6 状态标签与图标组件

| 组件 / 规范 | 适用场景 | 怎么使用 | 大小定档 |
|---|---|---|---|
| `el-tag` **分类轨** | 同一列中无好坏之分的互斥枚举（角色/流程、目录/反代、local/remote、key/password、cap-text/image/tools、LLM/Embedding、scope/category、stdio/http、wechat/assistant/agent） | `class="entity-chip entity-chip--<值>"`，**严禁同时传 `type`**；新枚举值只在 `shared/styles/entity-chip.css` 加一行 `--chip-hue: var(--cat-hue-N)` | **全平台唯一一档**：高 `16px`（含 1px 描边）、字号 `11px`、内边距 `0 4px`、行高 `14px`（与 12px 正文行盒对齐）；下拉浮层内的 chip 挂 `.entity-option-tag` |
| `el-tag` **状态轨** | 表达好坏/生命周期状态（启用/成功/执行中/警告/异常/失败） | 使用 `:type="'success' \| 'warning' \| 'danger' \| 'info' \| 'primary'"`，跟随主题语义色 | 同上（高 `16px` / `11px` / `0 4px`） |
| **图标系统** | 所有按钮、菜单、空态、工具条与状态指示 | 优先 `@element-plus/icons-vue`；缺失业务符号使用 1.5–1.8px 细线矢量 SVG；空态图标必须与所属一级/二级菜单图标同枚；**严禁 Emoji** | 按钮内图标跟随按钮字号；Rail 图标 `18px`；侧栏微按钮 `18×18px` |

## 3.7 弹层、抽屉、反馈与右键菜单组件

| 组件 | 适用场景 | 怎么使用 | 大小与位置定档 |
|---|---|---|---|
| `EntityFormDialog.vue` | 一切「新增 / 编辑实体」弹窗 | 传 `:title`、`:subtitle`、`:identifier`（编辑态 `#id` chip）、`:width`、`:saving`、`@save`；辅助动作（测试连接/浏览目录）放 `#head-extra`；支持 `Esc` / `Ctrl+S` | 宽度只许 **`480` / `640`（默认） / `720`px**；垂直居中（全局配置）；`max-height: calc(100vh - 48px)`；底栏 L2 衬底固定双按钮「取消 + 保存」 |
| `el-dialog`（裸组件） | 只读或工具型弹窗（Schema 预览、扫码登录、目录选择 `ServerDirectoryPicker`） | 自行拼装 `.entity-dialog-head` 与 `.entity-dialog-foot`（底栏仅「关闭」） | 宽度同样遵循 **`480 / 640 / 720`px** 三档 |
| `el-drawer` | 右侧滑出流式/调试面板（如 `ChannelChatDrawer`） | 头部标题状态 + body 独立滚动 + 底部固定操作条 | 固定宽 **`520px`** 单列 |
| `ElMessageBox.confirm` | 全站所有删除、放弃修改、重置等破坏性二次确认 | 显式 import；破坏性确认设置 `confirmButtonType: 'danger'`；**严禁原生 `confirm()` / `alert()`** | 固定宽 **`440px`** |
| `ElMessage` / `el-alert` | 操作结果反馈 / 持久阅读的前提条件 | 提交成功或接口报错**只调用一次 `ElMessage`**（列表页禁挂报错横幅）；仅需持久阅读的环境前提才用 `el-alert` | 顶部居中轻提示 / 内容区自适应宽 |
| `el-dropdown / popover / tooltip` | 下拉菜单、悬浮气泡与文字提示 | 禁用 `backdrop-filter: blur`；`is-dark` 已由 token 层映射平台浮层表面 | `el-tooltip` `max-width: 720px` |
| `ContextMenu.vue` | 文件树、会话列表、变更树等右键菜单 | **一个宿主仅挂载一份实例**，子行只上报 `{ target, x, y }`；使用受控图标枚举与 `danger + divider`；禁逐行写 `el-dropdown trigger="contextmenu"` | 随内容自适应（受最小/最大宽约束） |

## 3.8 代码、终端与图表渲染组件

| 组件 | 适用场景 | 怎么使用 | 大小与约束 |
|---|---|---|---|
| `CodeView` / `DiffViewer` | 工作区文件查看/编辑与 Git Diff 对比 | 基于 Monaco；`CodeView` 打开即默认可编辑（外部文件强制只读）、支持 `Ctrl+S / Ctrl+F / Ctrl+G / Alt+Z` 与选区划词批注；主题随 `presets` 自动切换 | 撑满工作区预览容器（`flex: 1; min-height: 0`） |
| `XtermView` | `ProjectTerminalModal` 内嵌交互终端 | 集成划选即复制、右键粘贴；支持多 Tab 与窗口拖拽缩放 | 自适应容器 `FitAddon`，随主题切换终端色板 |
| `PlantumlBlock` / `MermaidBlock` | 会话消息与文件预览中的架构图/流程图 | `.markdown-body` 统一排版（`markdown-body.css` + `markdown-code.css`），图表块在 `.markdown-seg` 独立 BFC 卡片内渲染，支持放大查看器 | 卡片全宽铺满内容流，最大高度防撑爆排版 |

## 3.9 Element Plus 密度与尺寸桥接总表（`theme/element-tokens.css` 职责）

> 以下覆盖全部集中在 `web/src/theme/element-tokens.css`，**业务页面禁止自行微调控件像素高度或圆角**。

| Element Plus 组件 | 库默认 | 平台桥接后规格 |
|---|---|---|
| `el-button` | `40 / 32 / 24px`（硬编码） | **large `32px` / default `28px` / small `24px`**（具名 transition，padding `0 15 / 12 / 8`） |
| `el-select__wrapper` | `min-height: 32px` / `14px` 字 | `min-height: 28px / 24px` + 统一 **`12px` 字号**（含分页条内下拉） |
| `el-form-item__label` | `40px` 行高 | **`28px` / `1.5` / `12px` / `500`** |
| `el-table` cell | ~41px 行高 | **~33px 行高**（`5px / 7px` padding + `22px` 行高）；表头 `11px / 600` L2 衬底 |
| `el-tag` | `20px` 高 / `0 7px` / `12px` | **全平台一档 `16px` 高（含描边）/ `0 4px` / `11px`** |
| `el-pagination` | 常规浮动控件 | `24px` 方块、整条统一 `12px` 等宽数字、当前页实心主色 |
| `el-segmented` | `32/24/40px` + `14px` + `1px` 直角滑块 | **`28 / 24 / 32px` + `12/11px`** + **同心圆角（外框 `radius+1px` / 滑块 `2px`）**，选中呈细线白卡 |
| `el-menu` | `56px` + hover 染主色 | **`46px / 34px`** + hover 中性灰 + 激活左缘 `2px` accent |
| `el-dialog` / `ElMessageBox` | 顶部 `15vh` / 不限高 | 全局垂直居中 + flex column `max-height: calc(100vh - 48px)` + body 自滚 + 头底固定（底栏 L2） |
| `el-popper.is-dark` | 深色反相底 | 映射平台浮层表面与强描边；tooltip `max-width: 720px` |
| 滚动条 | 宽槽默认样式 | `6px` 细条 + `opacity: 0.55` |

---

## 附：当前存量迁移待办（按序推进，每项独立 PR 并同步本文与模板）

> 1~4 已随 v3 全量换装 PR 落地并同步本文与模板中心；剩余为未开工项。

1. ~~**过渡类名换装**~~ ✅ 已完成：`list-page.css` 的 `.list-page-*` / `.list-panel-*` 别名与 `settings-page.css` 的 `.settings-*` 一并删除，映射表随之退役；`EntityFormDialog :width` 类型已收窄为 `480 | 640 | 720` 字面量联合（越界值在 `vue-tsc` 阶段即报错），全部调用点改为绑定值。
2. ~~**设置中心画布废止（Type 02）**~~ ✅ 已完成：`SettingsView.vue` / `EnginesView.vue` / `AgentsView.vue` / `McpView.vue` 四张壳层从 `max-width: 1080px` 居中画布改为 100% 铺满 flex 槽，由路由页自持 `.page-header` + `.page-scroll-body` + `.surface-card` + `.form-measure`（880px，内嵌表格不套）；`settings-page.css` 已退役，`settings-table-budget.spec.ts` 的列宽预算按满幅画布重算为 **947px**（1365 − 48 − 272 − 2×24 − 2×18 − 15）。
3. ~~**业务侧栏密度归队（铁律 4）**~~ ✅ 已完成：`sidebar.css` Zone A 的自绘 26px `.action-btn` 与 Zone B 的自绘 `<input>` + 自绘清空按钮全部删除，改由 `el-button size="small"` / `el-input size="small" :prefix-icon` + `clearable` 承担（24px）；`sidebar-consistency.spec.ts` 改为断言 Zone B 的 `el-input` 契约。
4. ~~**Type 04 对齐**~~ ✅ 已完成：`TasksView` / `TaskDetailView` / `TaskCreatePanel` 标题、状态 `el-tag` 与操作钮迁入通栏 `.page-header`，元数据走 `.meta-grid-4`、执行历史走 `.surface-card--flush` + `el-table`、提示词预览走 `.code-pre`；`TasksSidebar` 的 `UiSelectMenu` 换为 `el-select`，手写 `badge-*` / `type-pill` 全面换为 `el-tag` 状态轨，`formatDateTime` 委托 `shared/format.ts` 的 `formatListTime()`。
5. **排除面补模板**：为 Type 06（对话工作台）与 Type 07（终端/Monaco 渲染器）补充交互模板 Tab 至 `frontend_style_guide_template.html`。
6. **模板中心局部勘误**（改 HTML 对齐契约）：Type 03 工具弹窗演示宽度 `560px` 归入 `480/640/720` 三档；空态演示字符 `✎` 替换为细线 SVG；顶部拷贝的 `sidebar.css` `26px` 与本文 `24px` 对齐。
7. **存量治理完成**：`Ui*` 存量引用计数已由 `159` → `78` → **`0`**（七类页面换装 + 任务编辑弹窗迁 `EntityFormDialog` + 工作区文件面板 `FileSidebar` + 收尾迁移 `ChatComposer`、`CollabSessionChatView`、`SessionChatPanel`、`ProjectTree`、`ProjectManageDialog`、`CronBuilder` 全部迁至 `el-button` / `el-input` / `el-select` / `el-alert` / `el-dialog` 并彻底删除 `web/src/shared/ui/`，边界守护 `UI_PRIMITIVE_BASELINE = 0`）；助手头像预设 emoji 换矢量 SVG；`ProxySettings.vue` 跨特性导入下沉 `shared/`；`ProxyEditDialog` 接入 `SearchableSelect`；清理 `ProjectSettingsDialog` 残留裸 `<select>`。
8. ~~**v4 极简三栏壳层与居中设置弹窗收敛**~~ ✅ 已完成：合并 `CategoryRail` + `ProjectSidebar` 为统一左侧导航 `UnifiedLeftNav.vue`（248px，5 主入口 + `GET /api/sessions/recent` 跨项目最近会话 + 单展开手风琴 `ProjectTree` + `设置/连接/退出` 底栏）；移除顶部多会话 `SessionTabs`（保留 `openTabs` 无头 SSE 保活池）与第 5 栏 `WorkspaceFileTreePanel`；`WorkspaceDockPanel` 改用 `FileSidebar view-mode="full"`；`SettingsModal.vue`（1040×760 居中弹窗）统一收纳 `/settings/*`、`/models/*`、`/agents/*`、`/engines/*` 并配备可展开二级菜单，内嵌表格预算由 `947px` 更新为 **`716px`**（已收窄 `ProxySettings`、`TerminalSettingsView`、`ConnectionSettings` 列宽）；`/org/*` 与 `/mcp/*` 改用通栏页头 + `.page-tabs-bar`，`/tasks` 与 `/knowledge` 改为 Master-Detail 270px 嵌入侧栏。
