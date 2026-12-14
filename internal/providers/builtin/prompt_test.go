package builtin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPromptAssemblerTiersAndSkills(t *testing.T) {
	tmpDir := t.TempDir()

	dataDir := filepath.Join(tmpDir, "data")
	userHome := filepath.Join(tmpDir, "user")
	projectDir := filepath.Join(tmpDir, "project")

	for _, p := range []string{
		dataDir,
		filepath.Join(userHome, ".agents"),
		filepath.Join(userHome, ".agents", "skills", "user-skill"),
		projectDir,
		filepath.Join(projectDir, ".skills", "my-skill"),
	} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Write Platform AGENTS.md
	if err := os.WriteFile(filepath.Join(dataDir, "AGENTS.md"), []byte("Platform level rule 1"), 0644); err != nil {
		t.Fatal(err)
	}
	// Write User AGENTS.md (should no longer be loaded)
	if err := os.WriteFile(filepath.Join(userHome, ".agents", "AGENTS.md"), []byte("User level rule 2"), 0644); err != nil {
		t.Fatal(err)
	}
	// Write Project AGENTS.md with UTF-8 BOM
	bomBytes := append([]byte("\xef\xbb\xbf"), []byte("Project level rule 3")...)
	if err := os.WriteFile(filepath.Join(projectDir, "AGENTS.md"), bomBytes, 0644); err != nil {
		t.Fatal(err)
	}

	// Write User Skill
	userSkillContent := `---
name: user-skill
description: A user-level test skill
---
# User skill instructions`
	if err := os.WriteFile(filepath.Join(userHome, ".agents", "skills", "user-skill", "SKILL.md"), []byte(userSkillContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Write Project Skill
	skillContent := `---
name: my-skill
description: A helpful test skill
---
# Skill instructions`
	if err := os.WriteFile(filepath.Join(projectDir, ".skills", "my-skill", "SKILL.md"), []byte(skillContent), 0644); err != nil {
		t.Fatal(err)
	}

	fixedTime := time.Date(2026, 3, 29, 15, 30, 0, 0, time.UTC)
	pa := &promptAssembler{
		dataDir: dataDir,
		userHomeFn: func() (string, error) {
			return userHome, nil
		},
		nowFn: func() time.Time {
			return fixedTime
		},
	}

	prompt := pa.assemble(context.Background(), projectDir)

	// 1. Verify persona and key core prompt sections
	for _, wantSection := range []string{
		"你是 dev_platform 平台的内置智能编码 Agent",
		"## 指令优先级（Instruction Precedence）",
		"## 工作方式（Workflow）",
		"## 安全护栏与工程底线（Safety & Engineering Guardrails）",
		"事实诚实底线（Grounding & Honesty）",
		"最小改动范围（Scoped Diff）",
		"PlantUML",
	} {
		if !strings.Contains(prompt, wantSection) {
			t.Errorf("missing core prompt section %q", wantSection)
		}
	}

	// 2. Verify Platform prompt
	if !strings.Contains(prompt, "Platform level rule 1") {
		t.Errorf("missing platform rule")
	}

	// 3. Verify User AGENTS.md is NOT loaded
	if strings.Contains(prompt, "User level rule 2") {
		t.Errorf("user-level AGENTS.md should not be loaded")
	}

	// 4. Verify Project prompt (and BOM stripped) and tier ordering (Platform before Project)
	if !strings.Contains(prompt, "Project level rule 3") {
		t.Errorf("missing project rule")
	}
	if strings.Contains(prompt, "\xef\xbb\xbf") {
		t.Errorf("BOM was not stripped from project rule")
	}
	platformIdx := strings.Index(prompt, "Platform level rule 1")
	projectIdx := strings.Index(prompt, "Project level rule 3")
	if platformIdx < 0 || projectIdx < 0 || platformIdx >= projectIdx {
		t.Errorf("expected Platform AGENTS.md before Project AGENTS.md, got platformIdx=%d projectIdx=%d", platformIdx, projectIdx)
	}

	// 5. Verify skills XML (including ~/.agents/skills and project .skills)
	if !strings.Contains(prompt, "<available_skills>") ||
		!strings.Contains(prompt, "<name>my-skill</name>") ||
		!strings.Contains(prompt, "<name>user-skill</name>") {
		t.Errorf("missing expected skills XML in prompt:\n%s", prompt)
	}

	// 6. Verify static OS brief (no volatile timestamp in system prompt for prompt cache stability)
	if strings.Contains(prompt, "当前系统时间：") {
		t.Errorf("system prompt should stay static and not include volatile timestamp")
	}
	if !strings.Contains(prompt, "操作系统环境：") {
		t.Errorf("missing OS info in prompt")
	}
	if brief := pa.dynamicBrief(); !strings.Contains(brief, "2026-03-29 15:30:00 (Sunday, UTC)") {
		t.Errorf("missing temporal string in dynamicBrief, got %q", brief)
	}
}

func TestPromptAssemblerPartialFiles(t *testing.T) {
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "project")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Only project AGENTS.md exists
	if err := os.WriteFile(filepath.Join(projectDir, "AGENTS.md"), []byte("Only project rules"), 0644); err != nil {
		t.Fatal(err)
	}

	pa := &promptAssembler{
		dataDir: filepath.Join(tmpDir, "nonexistent-data"),
		userHomeFn: func() (string, error) {
			return filepath.Join(tmpDir, "nonexistent-home"), nil
		},
		nowFn: time.Now,
	}

	prompt := pa.assemble(context.Background(), projectDir)

	if strings.Contains(prompt, "Platform AGENTS.md") {
		t.Errorf("expected no platform prompt")
	}
	if !strings.Contains(prompt, "Project AGENTS.md") || !strings.Contains(prompt, "Only project rules") {
		t.Errorf("expected project prompt to be included")
	}
}
