<script setup lang="ts">
// OrganizationView: Main container for Organization center.
// Hosts unified .page-header + .page-tabs-bar (6 tabs) above the routed Type 01 list views.
import { computed } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'

const route = useRoute()
const router = useRouter()

const tabs = [
  { name: 'org-prompts', path: '/org/prompts', label: 'AI 提示词' },
  { name: 'org-assistants', path: '/org/assistants', label: 'AI 助手' },
  { name: 'org-employees', path: '/org/employees', label: 'AI 员工' },
  { name: 'org-teams', path: '/org/teams', label: 'AI 团队' },
  { name: 'org-channels', path: '/org/channels', label: '消息渠道' },
  { name: 'org-memories', path: '/org/memories', label: '记忆库' },
] as const

const activeTab = computed(() => {
  const matched = tabs.find((t) => route.path.startsWith(t.path))
  return matched ? matched.name : 'org-prompts'
})

function onTabChange(name: string | number) {
  const target = tabs.find((t) => t.name === String(name))
  if (target && !route.path.startsWith(target.path)) {
    void router.push({ name: target.name })
  }
}
</script>

<template>
  <main class="org-workbench" data-test="org-workbench">
    <header class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">组织与团队</h1>
        </div>
        <p class="page-subtitle">
          统一治理提示词模板、AI 助手、专职数字员工、多专家协同团队、外部消息渠道与长期记忆库
        </p>
      </div>
    </header>

    <div class="page-tabs-bar" data-test="org-subnav">
      <el-tabs :model-value="activeTab" @tab-change="onTabChange">
        <el-tab-pane
          v-for="tab in tabs"
          :key="tab.name"
          :label="tab.label"
          :name="tab.name"
        />
      </el-tabs>
    </div>

    <div class="org-content-slot">
      <RouterView v-slot="{ Component }">
        <component :is="Component" :hide-header="true" />
      </RouterView>
    </div>
  </main>
</template>

<style scoped>
.org-workbench {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.org-content-slot {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
</style>
