<script setup lang="ts">
// ModelsSidebar: second-level navigation for model services.
// Top action row holds "新增服务", and each configured model service is a
// menu item navigating to `/models/:serviceId`.
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Box, Plus } from '@element-plus/icons-vue'
import { useModelsStore } from '../../stores/models'
import ServiceFormDialog from './ServiceFormDialog.vue'

const route = useRoute()
const router = useRouter()
const models = useModelsStore()

const showCreateDialog = ref(false)

onMounted(() => {
  if (models.services.length === 0 && !models.loading) {
    void models.load()
  }
})

const activeIndex = computed(() => route.path)

function openCreate() {
  showCreateDialog.value = true
}

function onServiceSaved(serviceId?: number) {
  showCreateDialog.value = false
  if (serviceId !== undefined) {
    void router.push({ name: 'models-service', params: { serviceId: String(serviceId) } })
  }
}
</script>

<template>
  <nav class="models-nav sidebar-panel" data-test="models-nav" aria-label="模型服务列表">
    <div class="models-sidebar-actions">
      <el-button
        type="primary"
        :icon="Plus"
        class="w-full"
        data-test="btn-create-service"
        @click="openCreate"
      >
        新增服务
      </el-button>
    </div>

    <div class="models-menu-scroll">
      <div v-if="models.services.length === 0 && !models.loading" class="models-empty-hint">
        暂无模型服务，请点击上方新增。
      </div>
      <el-menu
        v-else
        class="models-menu"
        router
        :default-active="activeIndex"
        :default-openeds="[]"
        data-test="models-menu"
      >
        <el-menu-item
          v-for="service in models.services"
          :key="service.id"
          :index="`/models/${service.id}`"
          :data-test="`models-link-${service.id}`"
        >
          <el-icon class="link-icon"><Box /></el-icon>
          <div class="link-body">
            <div class="link-title-row">
              <span class="link-label">{{ service.name }}</span>
              <span
                class="status-dot"
                :class="service.enabled ? 'is-enabled' : 'is-disabled'"
                :title="service.enabled ? '已启用' : '已停用'"
              />
            </div>
            <span class="link-desc font-mono">{{ service.models?.length || 0 }} 个模型 · {{ service.baseUrl }}</span>
          </div>
        </el-menu-item>
      </el-menu>
    </div>

    <ServiceFormDialog
      v-if="showCreateDialog"
      :service="null"
      @cancel="showCreateDialog = false"
      @saved="onServiceSaved"
    />
  </nav>
</template>

<style scoped>
.models-nav {
  display: flex;
  flex-direction: column;
  min-height: 0;
  flex: 1;
  overflow: hidden;
  background: var(--color-surface);
}

.models-sidebar-actions {
  padding: 0 12px 8px;
  flex-shrink: 0;
}

.models-menu-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 4px 6px 12px 6px;
}

.models-menu {
  width: 100%;
}

.models-empty-hint {
  padding: 16px 12px;
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
  text-align: center;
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
