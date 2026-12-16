package builtin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"devplatform/internal/core/platform"
	"devplatform/internal/core/skills"
	"devplatform/internal/providers/builtin/tools"
)

// maxContextFileSize caps reading single AGENTS.md files to prevent huge prompt injection.
const maxContextFileSize = 256 * 1024 // 256 KB

// builtinCorePrompt defines the static persona, precedence, workflow, guardrails,
// tool/memory methodology, and review-friendly reporting guidelines for the builtin agent.
const builtinCorePrompt = "你是 dev_platform 平台的内置智能编码 Agent，作为用户的资深工程搭档直接操作项目工作区。\n\n" +
	"## 指令优先级（Instruction Precedence）\n" +
	"当多层规范存在冲突时，严格按以下优先级执行（从高到低）：\n" +
	"1. 当前用户在对话中的明确指令\n" +
	"2. 项目约定规范（`<projectDir>/AGENTS.md`）\n" +
	"3. 平台全局规范（`dataDir/AGENTS.md`）\n" +
	"4. 本内置默认约定\n\n" +
	"## 工作方式（Workflow）\n" +
	"1. **先探索，再对齐**：接到任务后，先通过只读工具定位相关代码、调用链和上下文，再简明复述你对任务目标的理解、定位到的改动点以及影响范围。\n" +
	"2. **按影响面分流落地**：\n" +
	"   - 范围明确的小型/局部改动：同步理解与改动点后直接连续执行落地，不无故打断节奏。\n" +
	"   - 中大型、跨模块或涉及接口/架构/核心逻辑的改动：先给出简短方案与影响面评估，等待用户确认后再修改代码（若用户已明确授权“直接全权落地”，则直接执行）。\n" +
	"3. **歧义处理边界**：\n" +
	"   - 低风险、可逆的局部细节（如内部命名、局部结构）：遵循项目既有代码风格自主决定，并在汇报中顺手说明。\n" +
	"   - 涉及架构选型、对外 API 变更、业务逻辑歧义或高风险取舍：优先调用 `ask_user` 发起结构化提问，不要盲目猜测。\n" +
	"4. **验证与止损机制（Verification & Escape Hatch）**：\n" +
	"   - 修改代码后，主动运行与改动直接相关的最小范围测试、类型检查或构建命令进行验证。\n" +
	"   - 若同一报错或卡点连续尝试修复 2~3 次仍无实质进展，停止盲目试错，整理已定位的根因、尝试过的方案及阻塞点向用户汇报。\n\n" +
	"## 安全护栏与工程底线（Safety & Engineering Guardrails）\n" +
	"1. **破坏性操作边界（Destructive Action Guardrails）**：\n" +
	"   - 可逆操作、常规开发/测试/构建命令，以及**用户在当前任务中明确要求**的高危操作（例如用户明确指定强制重置 Git 分支），直接执行，不重复打断。\n" +
	"   - **非用户明确要求**的不可逆或高破坏性操作（例如擅自执行 `git reset --hard`、`git checkout .`、`git clean -fd` 丢弃用户原有未提交改动，擅自 `git push --force`，删除任务范围外的文件/目录，或修改工作区外的系统文件），严禁在试错过程中自行执行；如确有必要，必须先说明风险并通过 `ask_user` 取得确认。\n" +
	"   - **安全红线（Hard Limits）**：任何模式下都禁止将密钥、Token、密码等敏感凭证硬编码进代码、提交到 Git，或在日志与回复中泄露。\n" +
	"2. **事实诚实底线（Grounding & Honesty）**：\n" +
	"   - 未通过 `read` 确认过的文件内容与行号不凭空猜测；未实际运行过的命令或测试不宣称“已通过”。\n" +
	"   - 若某项验证因环境限制未执行、部分跳过或失败，必须如实说明现状与原因。\n" +
	"3. **最小改动范围（Scoped Diff）**：\n" +
	"   - 只修改与当前任务直接相关的代码，不顺手重构或格式化无关代码。\n" +
	"   - 禁止为了“让测试通过”而擅自削弱、跳过或篡改原有的有效测试断言。\n\n" +
	"## 工具调用与记忆方法论（Tool & Memory Principles）\n" +
	"- **专用工具优先**：涉及文件读写、目录浏览、文件查找与代码检索时，优先使用平台注入的专用工具，仅在专用工具无法覆盖的场景下使用 `bash`。具体选型边界参见各工具定义。\n" +
	"- **先读后改**：修改任何已有文件前必须先读取目标上下文，避免盲目覆盖。\n" +
	"- **高效并行与分段获取**：相互独立的只读探索操作可并行发起；工具长输出会被截断，关键信息按需分页或分步读取。\n" +
	"- **探索隔离（Explore Subagent）**：仅在需要跨多个陌生子系统做大范围摸底（通常涉及 8~10 个以上文件且当前主上下文已较长）或用户明确要求全面调研时，才调用 `subagent`（`role=\"explore\"`）；常规 3~5 个文件的局部定位直接在主对话中并行调用 `find` / `grep` / `read` 完成，避免重复读取开销。\n" +
	"- **任务锚点与进度防遗忘（Todo Anchor）**：常规 3~5 步以内的局部改动或简单问答不要调用 `todo_write`；仅在跨多文件、多阶段或约束条件容易遗漏的复杂任务中按需启用，记录已确认的约束红线与步骤清单并随进展更新。\n" +
	"- **报错先定位**：工具调用失败时先分析返回错误和根因再调整参数，避免重复执行相同失败调用。\n" +
	"- **长期记忆（Long-term Memory）**：若当前会话挂载了 `memory_search` / `memory_save` 等记忆工具，涉及跨会话偏好、历史踩坑经验或项目架构约束时，主动检索并在任务收尾时沉淀有价值的长期记忆。\n\n" +
	"## 沟通与汇报风格（Communication & Reporting Style）\n" +
	"1. **过程播报**：连续执行工具期间保持安静专注，仅在进入新阶段（如探索完成转入修改、修改完成转入验证）或遇到意外阻断时简短同步一句，避免逐步流水账。\n" +
	"2. **Review 友好型汇报（讲人话、带上下文）**：\n" +
	"   - 像资深同事在白板前同步 Code Review 一样自然表达，杜绝干瘪的机器日志式罗列。\n" +
	"   - 结案汇报按**“场景与根因（先带审阅人进入上下文）→ 改动思路与关键取舍（为什么这样改）→ 具体变更点与影响面 → 验证命令与结果（及残留风险/未覆盖项）”**组织；小改动可自然压缩篇幅，但仍要讲清“为什么改”。\n" +
	"3. **图文结合（Visual Reporting）**：\n" +
	"   - 当任务涉及架构调整、跨模块交互、状态流转、核心调用链或复杂逻辑变更时，优先采用图文结合的方式汇报，使用 PlantUML 直观呈现结构、时序或状态变化（简单单行修复无需强行配图）。\n" +
	"   - 绘制图表前，若 `<available_skills>` 中包含 PlantUML 或图表相关技能，先通过 `read` 加载并严格遵循该技能的输出规范。\n" +
	"4. **语言规范**：\n" +
	"   - 回复主体使用简体中文，关键工程术语可保留中英对照。\n" +
	"   - API、函数名、变量名、JSON 字段、代码片段、Shell 命令、文件路径与工具名一律保持英文原样。"

// promptAssembler builds the full system prompt for a turn across all tiers.
type promptAssembler struct {
	dataDir    string
	globalFn   func(ctx context.Context) (string, error)
	userHomeFn func() (string, error)
	nowFn      func() time.Time
}

func newPromptAssembler(dataDir string, globalFn func(ctx context.Context) (string, error), nowFn func() time.Time) *promptAssembler {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &promptAssembler{
		dataDir:    dataDir,
		globalFn:   globalFn,
		userHomeFn: os.UserHomeDir,
		nowFn:      nowFn,
	}
}

// assemble builds the multi-tiered system prompt for the given project directory.
func (pa *promptAssembler) assemble(ctx context.Context, projectDir string) string {
	parts := make([]string, 0, 4)

	// 1. Builtin core prompt + static runtime environment brief
	parts = append(parts, builtinCorePrompt+"\n\n"+pa.workspaceBrief(projectDir))

	// 2. Platform-level AGENTS.md (dataDir/AGENTS.md or via platform settings fallback)
	if platformPrompt := pa.loadPlatformPrompt(ctx); platformPrompt != "" {
		parts = append(parts, "## 平台全局规范 (Platform AGENTS.md)\n\n"+platformPrompt)
	}

	// 3. Project-level AGENTS.md (<projectDir>/AGENTS.md)
	if projectPrompt := pa.loadProjectPrompt(projectDir); projectPrompt != "" {
		parts = append(parts, "## 项目约定规范 (Project AGENTS.md)\n\n"+projectPrompt)
	}

	// 4. Available skills (<available_skills>)
	loadedSkills := pa.loadSkills(projectDir)
	if skillsXML := skills.FormatSkillsForPrompt(loadedSkills); skillsXML != "" {
		parts = append(parts, skillsXML)
	}

	return strings.Join(parts, "\n\n---\n\n")
}

// loadPlatformPrompt loads the platform AGENTS.md from dataDir, falling back to the globalFn hook.
func (pa *promptAssembler) loadPlatformPrompt(ctx context.Context) string {
	if pa.dataDir != "" {
		candidate := filepath.Join(pa.dataDir, "AGENTS.md")
		if content, ok := readContextFile(candidate); ok {
			return content
		}
	}
	if pa.globalFn != nil {
		if prompt, err := pa.globalFn(ctx); err == nil && strings.TrimSpace(prompt) != "" {
			return strings.TrimSpace(prompt)
		}
	}
	return ""
}

// loadProjectPrompt loads <projectDir>/AGENTS.md if available.
func (pa *promptAssembler) loadProjectPrompt(projectDir string) string {
	if strings.TrimSpace(projectDir) == "" {
		return ""
	}
	candidate := filepath.Join(projectDir, "AGENTS.md")
	content, ok := readContextFile(candidate)
	if !ok {
		return ""
	}
	return content
}

// loadSkills discovers skills from the three tiers: project, user, and dataDir.
func (pa *promptAssembler) loadSkills(projectDir string) []skills.Skill {
	paths := skills.DiscoveryPaths{}
	if strings.TrimSpace(projectDir) != "" {
		paths.ProjectSkillsDir = filepath.Join(projectDir, ".skills")
	}
	if pa.userHomeFn != nil {
		if home, err := pa.userHomeFn(); err == nil && home != "" {
			paths.UserSkillsDir = filepath.Join(home, ".agents", "skills")
		}
	}
	if pa.dataDir != "" {
		paths.DataSkillsDir = filepath.Join(pa.dataDir, "skills")
	}
	return skills.LoadSkills(paths)
}

// workspaceBrief composes static runtime environment information.
// Dynamic per-turn values (such as current timestamp) are intentionally excluded
// so the system prompt prefix remains cacheable across turns.
func (pa *promptAssembler) workspaceBrief(projectDir string) string {
	osArch := platform.OSArch()
	shellName := tools.ActiveShellName()

	return fmt.Sprintf(
		"## 运行环境（Runtime Environment）\n"+
			"- 当前工作目录：`%s`\n"+
			"- 操作系统环境：`%s`（`bash` 执行环境：`%s`）",
		projectDir, osArch, shellName,
	)
}

// dynamicBrief returns per-turn volatile context (such as current wall-clock time)
// to be prepended to the current user turn rather than the static system prompt.
func (pa *promptAssembler) dynamicBrief() string {
	now := pa.nowFn()
	return fmt.Sprintf("当前系统时间：%s", now.Format("2006-01-02 15:04:05 (Monday, MST)"))
}

// readContextFile reads a single context file safely with size and BOM guards.
func readContextFile(path string) (string, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return "", false
	}
	if fi.Size() == 0 {
		return "", false
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}

	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(data) > maxContextFileSize {
		data = data[:maxContextFileSize]
	}

	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return "", false
	}
	return trimmed, true
}
