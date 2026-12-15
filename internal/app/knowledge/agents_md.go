package knowledge

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SyncAgentsMD regenerates <dataDir>/knowledge/AGENTS.md with the latest
// knowledge base registry, organization guidelines, safety constraints, and
// memory suppression instructions.
func (s *Service) SyncAgentsMD() error {
	bases, err := s.repo.List()
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# 知识库工作区整理规范（AGENTS.md）\n\n")
	b.WriteString("> 本文件由平台根据当前已登记的知识库自动生成并同步维护，请勿手动删除。\n\n")
	b.WriteString("## 1. 当前知识库清单\n\n")
	b.WriteString("| slug（目录名） | 名称 | 类型 | 收录范围与简介 |\n")
	b.WriteString("|---|---|---|---|\n")
	for _, kb := range bases {
		kind := "自定义知识库"
		if kb.IsInbox {
			kind = "默认收集箱（Inbox）"
		}
		desc := strings.ReplaceAll(strings.TrimSpace(kb.Description), "\n", " ")
		desc = strings.ReplaceAll(desc, "|", "\\|")
		if desc == "" {
			desc = "-"
		}
		name := strings.ReplaceAll(strings.TrimSpace(kb.Name), "|", "\\|")
		b.WriteString(fmt.Sprintf("| `%s` | %s | %s | %s |\n", kb.Slug, name, kind, desc))
	}

	b.WriteString("\n## 2. 收集箱整理与归档流程\n\n")
	b.WriteString("1. 先读取 `inbox/` 目录下的 `.md` 文档，查看顶部的 YAML Frontmatter（`title`、`created_at`、`source_session`、`tags`）与正文核心结论。\n")
	b.WriteString("2. 对照上表各目标知识库的「收录范围与简介」，决定最匹配的 `<slug>/` 及子目录。\n")
	b.WriteString("3. 若需调整文件名、合并重复文档或归档至子目录，优先给出清晰的归档方案并按权限模式执行移动或编辑。\n")

	b.WriteString("\n## 3. 安全边界与目录约束\n\n")
	b.WriteString("- 严禁删除或重命名 `inbox/` 目录。\n")
	b.WriteString("- 严禁私自在根目录创建未在清单中登记的顶层知识库目录。\n")
	b.WriteString("- 仅操作 `.md` 文档及知识库内部子目录；不要修改根目录的 `AGENTS.md`。\n")
	b.WriteString("- 整理、重命名或合并文档时，尽量保留原文档 Frontmatter 中的 `source_session` 与 `created_at` 来源信息。\n")

	b.WriteString("\n## 4. 记忆抑制规则（重要）\n\n")
	b.WriteString("- 在本工作区执行文档扫描、重命名、归档、目录调整等操作属于知识库维护行为，**禁止**将整理过程或文档搬运记录调用 `memory_save` / `memory_update` 写入平台长期记忆库。\n")

	target := filepath.Join(s.rootDir, AgentsMDFilename)
	return writeFileAtomic(target, []byte(b.String()))
}
