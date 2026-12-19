<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Delete, Edit, FolderOpened, MessageBox, Plus, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { describeApiError } from '../../api/client'
import type { KnowledgeBase } from '../../api/knowledge'
import { useKnowledgeStore } from '../../stores/knowledge'
import KnowledgeBaseDialog from './KnowledgeBaseDialog.vue'

const router = useRouter()
const store = useKnowledgeStore()

const dialogOpen = ref(false)
const editingBase = ref<KnowledgeBase | null>(null)

onMounted(() => {
  void store.initialize().catch(() => {
    // Store records error state; prevent unhandled rejection in headless mounts.
  })
})

const filteredInbox = computed(() => {
  const inbox = store.bases.find((b) => b.isInbox)
  if (!inbox) return null
  const q = store.kbSearch.trim().toLowerCase()
  if (!q) return inbox
  if (inbox.name.toLowerCase().includes(q) || inbox.slug.toLowerCase().includes(q)) {
    return inbox
  }
  return null
})

const filteredCustomBases = computed(() => {
  const q = store.kbSearch.trim().toLowerCase()
  return store.bases.filter((b) => {
    if (b.isInbox) return false
    if (!q) return true
    return (
      b.name.toLowerCase().includes(q) ||
      b.slug.toLowerCase().includes(q) ||
      (b.description || '').toLowerCase().includes(q)
    )
  })
})

async function confirmDiscardIfDirty(): Promise<boolean> {
  if (!store.isDirty) return true
  try {
    await ElMessageBox.confirm(
      `文档「${store.activeDoc?.name ?? ''}」有未保存的修改，切换知识库将丢失这些更改，确定继续吗？`,
      '放弃未保存修改',
      {
        confirmButtonText: '放弃并切换',
        cancelButtonText: '取消',
        type: 'warning',
      },
    )
    return true
  } catch {
    return false
  }
}

async function selectBase(slug: string) {
  if (slug === store.activeKbSlug) return
  const ok = await confirmDiscardIfDirty()
  if (!ok) return
  void router.push({ name: 'knowledge-base', params: { kbSlug: slug } })
}

function openCreateDialog() {
  editingBase.value = null
  dialogOpen.value = true
}

function openEditDialog(base: KnowledgeBase) {
  editingBase.value = base
  dialogOpen.value = true
}

async function handleCreatedOrUpdated(base: KnowledgeBase) {
  if (!editingBase.value) {
    const ok = await confirmDiscardIfDirty()
    if (ok) {
      void router.push({ name: 'knowledge-base', params: { kbSlug: base.slug } })
    }
  }
}

async function handleDeleteBase(base: KnowledgeBase) {
  if (base.isInbox) return
  try {
    await ElMessageBox.confirm(
      `确定删除知识库「${base.name}」（<dataDir>/knowledge/${base.slug}/）及其下 ${base.docCount} 篇文档吗？此操作不可撤销。`,
      '删除知识库',
      {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        confirmButtonType: 'danger',
        type: 'warning',
      },
    )
  } catch {
    return
  }

  try {
    const wasActive = store.activeKbSlug === base.slug
    await store.deleteBase(base.slug)
    ElMessage.success(`已删除知识库「${base.name}」`)
    if (wasActive) {
      void router.push({ name: 'knowledge-base', params: { kbSlug: 'inbox' } })
    }
  } catch (err) {
    ElMessage.error(describeApiError(err, '删除知识库失败'))
  }
}
</script>

<template>
  <div class="knowledge-sidebar sidebar-panel" aria-label="知识库列表" data-test="knowledge-sidebar">
    <!-- Zone A: Primary Action -->
    <div class="sidebar-actions">
      <el-button
        type="primary"
        size="small"
        class="action-btn"
        :icon="Plus"
        data-test="kb-create-btn"
        @click="openCreateDialog"
      >
        新建知识库
      </el-button>
    </div>

    <!-- Zone B: Search Filter -->
    <div class="sidebar-search-bar">
      <el-input
        v-model="store.kbSearch"
        size="small"
        class="search"
        :prefix-icon="Search"
        clearable
        placeholder="筛选知识库..."
        data-test="kb-search-input"
      />
    </div>

    <!-- Zone C: Inbox + Custom Knowledge Bases -->
    <div class="sidebar-list-container">
      <template v-if="filteredInbox">
        <div class="kb-section-label">
          <span>默认入口 (GTD)</span>
        </div>
        <div
          class="sidebar-card"
          :class="{ active: store.activeKbSlug === filteredInbox.slug }"
          role="button"
          tabindex="0"
          data-test="kb-card-inbox"
          @click="selectBase(filteredInbox.slug)"
          @keydown.enter="selectBase(filteredInbox.slug)"
        >
          <div class="sidebar-card-row-top">
            <div class="kb-card-name-wrap">
              <el-icon class="kb-card-icon"><MessageBox /></el-icon>
              <span class="sidebar-card-title">{{ filteredInbox.name }}</span>
            </div>
            <el-tag
              :type="filteredInbox.docCount > 0 ? 'warning' : 'info'"
              title="待整理文档数"
            >
              {{ filteredInbox.docCount }}
            </el-tag>
          </div>
          <div class="sidebar-card-row-bottom">
            <span class="sidebar-card-meta">MCP 默认写入 · 待整理碎片</span>
          </div>
        </div>
      </template>

      <div class="kb-section-label">
        <span>我的知识库</span>
        <span class="kb-section-count">{{ filteredCustomBases.length }}</span>
      </div>

      <div v-if="filteredCustomBases.length === 0" class="kb-empty-tip">
        {{ store.kbSearch.trim() ? '暂无匹配的知识库' : '暂无自定义知识库' }}
      </div>

      <div
        v-for="kb in filteredCustomBases"
        :key="kb.slug"
        class="sidebar-card"
        :class="{ active: store.activeKbSlug === kb.slug }"
        role="button"
        tabindex="0"
        :data-test="`kb-card-${kb.slug}`"
        @click="selectBase(kb.slug)"
        @keydown.enter="selectBase(kb.slug)"
      >
        <div class="sidebar-card-row-top">
          <div class="kb-card-name-wrap">
            <el-icon class="kb-card-icon"><FolderOpened /></el-icon>
            <span class="sidebar-card-title">{{ kb.name }}</span>
          </div>
          <div class="kb-card-right">
            <el-tag type="info" class="kb-count-tag">{{ kb.docCount }}</el-tag>
            <div class="sidebar-card-actions" @click.stop>
              <el-button
                link
                size="small"
                :icon="Edit"
                title="编辑知识库"
                @click="openEditDialog(kb)"
              />
              <el-button
                link
                size="small"
                type="danger"
                :icon="Delete"
                title="删除知识库"
                @click="handleDeleteBase(kb)"
              />
            </div>
          </div>
        </div>
        <div class="sidebar-card-row-bottom">
          <span class="sidebar-card-meta">{{ kb.description || kb.slug }}</span>
        </div>
      </div>
    </div>

    <KnowledgeBaseDialog
      v-if="dialogOpen"
      :editing-base="editingBase"
      @close="dialogOpen = false"
      @saved="handleCreatedOrUpdated"
    />
  </div>
</template>

<style scoped>
.kb-section-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 6px 4px;
  font-size: var(--text-size-11);
  font-weight: 600;
  color: var(--color-text-muted);
}

.kb-section-count {
  font-variant-numeric: tabular-nums;
}

.kb-card-name-wrap {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  flex: 1;
}

.kb-card-icon {
  color: var(--color-text-muted);
  flex-shrink: 0;
}

.kb-card-right {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.sidebar-card:hover .sidebar-card-actions {
  opacity: 1;
}

.sidebar-card:hover .kb-count-tag {
  display: none;
}

.kb-empty-tip {
  padding: 16px 8px;
  text-align: center;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
}
</style>
