<script setup lang="ts">
// McpView: top-level container for MCP management center.
// Hosts unified .page-header + .page-tabs-bar (4 tabs) above McpSettingsView.
import { computed } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { Refresh } from '@element-plus/icons-vue'
import { useMcpStore } from '../../stores/mcp'

const route = useRoute()
const router = useRouter()
const mcpStore = useMcpStore()

const tabs = [
  { name: 'mcp-gateway', path: '/mcp/gateway', label: '统一网关' },
  { name: 'mcp-agent-sync', path: '/mcp/agent-sync', label: 'Agent 同步' },
  { name: 'mcp-builtin', path: '/mcp/builtin', label: '内置能力' },
  { name: 'mcp-external', path: '/mcp/external', label: '外部服务' },
] as const

const activeTab = computed(() => {
  const matched = tabs.find((t) => route.path.startsWith(t.path))
  return matched ? matched.name : 'mcp-gateway'
})

function onTabChange(name: string | number) {
  const target = tabs.find((t) => t.name === String(name))
  if (target && !route.path.startsWith(target.path)) {
    void router.push({ name: target.name })
  }
}
</script>

<template>
  <div class="mcp-view-container" data-test="mcp-workbench">
    <header class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">MCP 与技能</h1>
        </div>
        <p class="page-subtitle">
          统一聚合平台内置 MCP 工具与第三方 Stdio / HTTP 服务，对外提供网关入口与 Agent 自动同步
        </p>
      </div>
      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="mcpStore.loading" @click="mcpStore.loadOverview()">
          刷新状态
        </el-button>
      </div>
    </header>

    <div class="page-tabs-bar" data-test="mcp-subnav">
      <el-tabs :model-value="activeTab" @tab-change="onTabChange">
        <el-tab-pane
          v-for="tab in tabs"
          :key="tab.name"
          :label="tab.label"
          :name="tab.name"
        />
      </el-tabs>
    </div>

    <div class="mcp-content-slot">
      <RouterView v-slot="{ Component }">
        <component :is="Component" :hide-header="true" />
      </RouterView>
    </div>
  </div>
</template>

<style scoped>
.mcp-view-container {
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.mcp-content-slot {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
</style>
