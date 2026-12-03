<script setup lang="ts">
// AgentsSidebar: second-level navigation for the Agent configuration center.
// Renders "全局设置" plus one menu item per configured Agent backend.
import { computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { Setting } from '@element-plus/icons-vue'
import { useAgentsStore } from '../../stores/agents'
import { useSettingsStore } from '../../stores/settings'
import BackendIcon from '../../shared/components/BackendIcon.vue'

const route = useRoute()
const settings = useSettingsStore()
const agents = useAgentsStore()

onMounted(() => {
  if (settings.agents.length === 0) {
    void settings.loadAgents()
  }
  if (agents.orderedBackends.length === 0) {
    void agents.loadBackends()
  }
})

const activeIndex = computed(() => route.path)

function label(backend: string): string {
  return agents.backendLabel(backend)
}
</script>

<template>
  <nav class="agents-nav sidebar-panel" data-test="agents-nav" aria-label="Agent 配置导航">
    <div class="agents-menu-scroll">
      <el-menu
        class="agents-menu"
        router
        :default-active="activeIndex"
        :default-openeds="[]"
        data-test="agents-menu"
      >
        <el-menu-item index="/agents/general" data-test="agents-link-general">
          <el-icon class="link-icon"><Setting /></el-icon>
          <div class="link-body">
            <span class="link-label">全局设置</span>
            <span class="link-desc">全局系统提示词 AGENTS.md</span>
          </div>
        </el-menu-item>

        <el-menu-item
          v-for="agent in settings.agents"
          :key="agent.backend"
          :index="`/agents/${agent.backend}`"
          :data-test="`agents-link-${agent.backend}`"
        >
          <el-icon class="link-icon">
            <BackendIcon :backend="agent.backend" size="sm" />
          </el-icon>
          <div class="link-body">
            <div class="link-title-row">
              <span class="link-label">{{ label(agent.backend) }}</span>
              <span
                class="status-dot"
                :class="agent.enabled ? 'is-enabled' : 'is-disabled'"
                :title="agent.enabled ? '已启用' : '未启用'"
              />
            </div>
            <span class="link-desc font-mono">{{ agent.backend }}</span>
          </div>
        </el-menu-item>
      </el-menu>
    </div>
  </nav>
</template>

<style scoped>
.agents-nav {
  display: flex;
  flex-direction: column;
  min-height: 0;
  flex: 1;
  overflow: hidden;
  background: var(--color-surface);
}

.agents-menu-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 4px 6px 12px 6px;
}

.agents-menu {
  width: 100%;
}

.link-icon {
  color: var(--color-text-muted);
  font-size: var(--text-size-14);
  transition: color 0.12s ease-out;
}

.link-body {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
  flex: 1;
  line-height: 1.35;
}

.link-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-width: 0;
}

.link-label {
  font-size: var(--text-size-13);
  color: var(--color-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 9999px;
  flex-shrink: 0;
}

.status-dot.is-enabled {
  background: var(--color-success);
}

.status-dot.is-disabled {
  background: var(--color-border-strong);
}

.link-desc {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
