<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ChatDotRound } from '@element-plus/icons-vue'
import type { KnowledgeTreeNode } from '../../api/knowledge'
import { useKnowledgeStore } from '../../stores/knowledge'
import KnowledgeBaseDialog from './KnowledgeBaseDialog.vue'
import KnowledgeDocPane from './KnowledgeDocPane.vue'
import KnowledgeMoveDialog from './KnowledgeMoveDialog.vue'
import KnowledgeNodeDialog, { type NodeDialogContext } from './KnowledgeNodeDialog.vue'
import KnowledgeOrganizerDrawer from './KnowledgeOrganizerDrawer.vue'
import KnowledgeSidebar from './KnowledgeSidebar.vue'
import KnowledgeTreePane from './KnowledgeTreePane.vue'

const route = useRoute()
const router = useRouter()
const store = useKnowledgeStore()

const editBaseDialogOpen = ref(false)
const nodeDialogContext = ref<NodeDialogContext | null>(null)
const movingNode = ref<KnowledgeTreeNode | null>(null)

const activeBase = computed(() => store.activeBase)
const headerDesc = computed(() => {
  if (!activeBase.value) return '个人与团队 Markdown 知识沉淀空间'
  return activeBase.value.description || `存储路径：<dataDir>/knowledge/${activeBase.value.slug}/`
})

async function syncFromRoute() {
  if (!store.basesLoaded) {
    await store.initialize()
  }
  const routeSlug = typeof route.params.kbSlug === 'string' ? route.params.kbSlug : ''
  const targetSlug = routeSlug || store.bases[0]?.slug || 'inbox'
  if (route.name === 'knowledge' && !routeSlug) {
    void router.replace({ name: 'knowledge-base', params: { kbSlug: targetSlug } })
    return
  }
  if (targetSlug !== store.activeKbSlug || !store.trees[targetSlug]) {
    await store.selectBase(targetSlug)
  }
}

onMounted(() => {
  void syncFromRoute().catch(() => {
    // Errors are reflected in store state.
  })
})

watch(
  () => route.params.kbSlug,
  () => {
    void syncFromRoute().catch(() => {
      // Errors are reflected in store state.
    })
  },
)
</script>

<template>
  <div class="knowledge-workbench" data-test="knowledge-workbench">
    <aside class="kb-master-col" aria-label="知识库列表栏">
      <KnowledgeSidebar />
    </aside>

    <main class="kb-main-column">
      <!-- Unified Full-Width White Page Header (Iron Law 2) -->
      <header class="page-header">
        <div class="page-header-left">
          <div class="page-title-row">
            <h1 class="page-title" data-test="kb-active-title">
              {{ activeBase?.name ?? '收集箱' }}
            </h1>
            <el-tag class="font-mono" type="info" data-test="kb-active-slug">
              {{ activeBase?.slug ?? 'inbox' }}
            </el-tag>
            <el-tag v-if="activeBase?.isInbox" type="warning">默认 GTD 入口</el-tag>
          </div>
          <p class="page-subtitle">{{ headerDesc }}</p>
        </div>

        <div class="page-header-actions">
          <el-button
            v-if="activeBase && !activeBase.isInbox"
            data-test="kb-edit-active-btn"
            @click="editBaseDialogOpen = true"
          >
            编辑知识库
          </el-button>
          <el-button
            :type="store.aiDrawerOpen ? 'primary' : 'default'"
            :icon="ChatDotRound"
            data-test="kb-toggle-ai-btn"
            @click="store.toggleAiDrawer()"
          >
            {{ store.aiDrawerOpen ? '收起 AI 整理' : '展开 AI 整理' }}
          </el-button>
        </div>
      </header>

      <!-- L0 Canvas -> L1 Flush Surface Card (Tree + Markdown Doc Pane) -->
      <div class="page-list-body">
        <div class="surface-card surface-card--flush kb-surface-split">
          <KnowledgeTreePane
            @new-doc="nodeDialogContext = { mode: 'new-doc', parentDir: $event }"
            @new-folder="nodeDialogContext = { mode: 'new-folder', parentDir: $event }"
            @rename-node="nodeDialogContext = { mode: 'rename', node: $event }"
            @move-node="movingNode = $event"
          />
          <KnowledgeDocPane @move-doc="movingNode = $event" />
        </div>
      </div>
    </main>

    <KnowledgeOrganizerDrawer v-show="store.aiDrawerOpen" />

    <KnowledgeBaseDialog
      v-if="editBaseDialogOpen && activeBase"
      :editing-base="activeBase"
      @close="editBaseDialogOpen = false"
    />

    <KnowledgeNodeDialog
      v-if="nodeDialogContext"
      :kb-slug="store.activeKbSlug"
      :context="nodeDialogContext"
      @close="nodeDialogContext = null"
    />

    <KnowledgeMoveDialog
      v-if="movingNode"
      :source-kb-slug="store.activeKbSlug"
      :node="movingNode"
      @close="movingNode = null"
    />
  </div>
</template>

<style scoped>
.knowledge-workbench {
  flex: 1;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: row;
  overflow: hidden;
}

.kb-master-col {
  width: 270px;
  flex: 0 0 270px;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding-top: 10px;
  background: var(--color-surface);
  border-right: 1px solid var(--color-border);
  overflow: hidden;
}

.kb-main-column {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.kb-surface-split {
  flex-direction: row;
}
</style>
