<script setup lang="ts">
// McpSidebar: second-level navigation for the MCP management center.
// Each configuration block in MCP management is a dedicated menu item.
import { computed, type Component } from 'vue'
import { useRoute } from 'vue-router'
import { Box, Connection, Link, Refresh } from '@element-plus/icons-vue'

interface McpLink {
  name: string
  path: string
  label: string
  desc: string
  icon: Component
}

const links: McpLink[] = [
  {
    name: 'mcp-gateway',
    path: '/mcp/gateway',
    label: '统一网关',
    desc: 'Streamable HTTP 与 Stdio 聚合入口',
    icon: Connection,
  },
  {
    name: 'mcp-agent-sync',
    path: '/mcp/agent-sync',
    label: 'Agent 同步',
    desc: '外部编码 Agent 自动配置状态',
    icon: Refresh,
  },
  {
    name: 'mcp-builtin',
    path: '/mcp/builtin',
    label: '内置能力',
    desc: '平台原生 MCP 工具与记忆能力',
    icon: Box,
  },
  {
    name: 'mcp-external',
    path: '/mcp/external',
    label: '外部服务',
    desc: '第三方 Stdio / HTTP MCP 服务',
    icon: Link,
  },
]

const route = useRoute()
const activeIndex = computed(() => route.path)
</script>

<template>
  <nav class="mcp-nav sidebar-panel" data-test="mcp-nav" aria-label="MCP 管理导航">
    <div class="mcp-menu-scroll">
      <el-menu
        class="mcp-menu"
        router
        :default-active="activeIndex"
        :default-openeds="[]"
        data-test="mcp-menu"
      >
        <el-menu-item
          v-for="link in links"
          :key="link.path"
          :index="link.path"
          :data-test="`mcp-link-${link.name}`"
        >
          <el-icon class="link-icon"><component :is="link.icon" /></el-icon>
          <div class="link-body">
            <span class="link-label">{{ link.label }}</span>
            <span class="link-desc">{{ link.desc }}</span>
          </div>
        </el-menu-item>
      </el-menu>
    </div>
  </nav>
</template>

<style scoped>
.mcp-nav {
  display: flex;
  flex-direction: column;
  min-height: 0;
  flex: 1;
  overflow: hidden;
  background: var(--color-surface);
}

.mcp-menu-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 4px 6px 12px 6px;
}

.mcp-menu {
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
  line-height: 1.35;
}

.link-label {
  font-size: var(--text-size-13);
  color: var(--color-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.link-desc {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
