<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ArrowDown, ArrowUp, FolderOpened, Plus } from '@element-plus/icons-vue'
import { useProjectsStore } from '../../stores/projects'
import { unregisterProject, type Project } from '../../api/projects'
import { describeApiError } from '../../api/client'
import ListEmptyState from '../../shared/components/ListEmptyState.vue'
import ProjectManageDialog from './ProjectManageDialog.vue'

const props = defineProps<{
  visible: boolean
}>()

const emit = defineEmits<{
  'update:visible': [val: boolean]
  'open-settings': [projectId: number]
}>()

const projectsStore = useProjectsStore()
const submitting = ref(false)
const manageDialogKind = ref<'create' | 'register' | null>(null)

async function onProjectManageSubmitted() {
  manageDialogKind.value = null
  await projectsStore.load()
}

const projects = computed(() => projectsStore.orderedProjects)
const totalCount = computed(() => projects.value.length)
const visibleCount = computed(() => projectsStore.orderedVisibleProjects.length)

function isHidden(id: number): boolean {
  return projectsStore.isHidden(id)
}

// A hidden row stays in the table (it must remain reachable to un-hide) but
// reads as inactive.
function rowClassName({ row }: { row: Project }): string {
  return isHidden(row.id) ? 'is-hidden-row' : ''
}

function toggleVisibility(id: number) {
  projectsStore.toggleProjectVisibility(id)
}

function moveUp(id: number) {
  projectsStore.moveProjectUp(id)
}

function moveDown(id: number) {
  projectsStore.moveProjectDown(id)
}

function handleOpenSettings(projectId: number) {
  emit('open-settings', projectId)
}

async function handleUnregister(project: Project) {
  try {
    await ElMessageBox.confirm(
      `确定将项目「${project.name}」从平台中解除登记吗？磁盘上的完整目录（${project.path}）会完全保留，不会被修改或删除。`,
      '解除项目登记',
      {
        confirmButtonText: '解除登记',
        cancelButtonText: '取消',
        confirmButtonClass: 'el-button--danger',
        type: 'warning',
      },
    )
  } catch {
    return
  }

  submitting.value = true
  try {
    await unregisterProject(project.id)
    projectsStore.projects = projectsStore.projects.filter((p) => p.id !== project.id)
    ElMessage.success(`已解除项目「${project.name}」登记`)
  } catch (err) {
    ElMessage.error(describeApiError(err))
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <el-dialog
    :model-value="props.visible"
    title="项目列表与显示设置"
    width="720px"
    destroy-on-close
    data-test="projects-management-dialog"
    @update:model-value="emit('update:visible', $event)"
  >
    <!--
      The dialog body owns the only scroller (`flex: 1` + `overflow-y: auto` in
      the token layer, capped at `calc(100vh - 48px)`). This block is a plain
      flow container: giving it `display: flex` + `max-height` while the table
      card carried `overflow: hidden` made the card's automatic minimum size
      resolve to 0, so it shrank to the cap and silently clipped every row past
      the twelfth with no scrollbar to reach them.
    -->
    <div class="projects-dialog-body">
      <div class="dialog-desc-bar">
        <span class="dialog-desc-text">
          自定义项目在左侧栏中的显示与排列顺序；被隐藏的项目仍保留在平台中。
        </span>
        <div class="dialog-desc-actions">
          <el-tag type="info" data-test="projects-visible-count">
            {{ visibleCount }} / {{ totalCount }} 已显示
          </el-tag>
          <el-button
            size="small"
            data-test="btn-register-project"
            @click="manageDialogKind = 'register'"
          >
            打开目录
          </el-button>
          <el-button
            type="primary"
            size="small"
            :icon="Plus"
            data-test="btn-create-project"
            @click="manageDialogKind = 'create'"
          >
            新建项目
          </el-button>
        </div>
      </div>

      <ListEmptyState
        v-if="projects.length === 0"
        state="empty"
        :icon="FolderOpened"
        title="当前暂未登记任何项目"
        hint="请点击右上角「新建项目」或「打开目录」创建或登记项目。"
      />

      <el-table
        v-else
        :data="projects"
        row-key="id"
        :row-class-name="rowClassName"
        class="project-table"
        data-test="project-table"
      >
        <el-table-column label="顺序" width="108">
          <template #default="{ $index }">
            <div class="order-cell">
              <el-button
                link
                size="small"
                :icon="ArrowUp"
                :disabled="$index === 0"
                title="上移此项目"
                aria-label="上移此项目"
                data-test="btn-move-up"
                @click="moveUp(projects[$index].id)"
              />
              <el-button
                link
                size="small"
                :icon="ArrowDown"
                :disabled="$index === projects.length - 1"
                title="下移此项目"
                aria-label="下移此项目"
                data-test="btn-move-down"
                @click="moveDown(projects[$index].id)"
              />
              <span class="order-num">{{ $index + 1 }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="项目名称" min-width="132" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="name-text" data-test="project-manage-row" :data-project-id="(row as Project).id">{{ row.name }}</span>
          </template>
        </el-table-column>

        <el-table-column label="工作区路径" min-width="160" show-overflow-tooltip>
          <template #default="{ row }">
            <code class="path-code">{{ row.path }}</code>
          </template>
        </el-table-column>

        <el-table-column label="侧边栏显示" width="116">
          <template #default="{ row }">
            <div class="visible-cell">
              <el-switch
                :model-value="!isHidden((row as Project).id)"
                size="small"
                @update:model-value="toggleVisibility((row as Project).id)"
              />
              <span class="switch-state-text">
                {{ isHidden((row as Project).id) ? '已隐藏' : '显示中' }}
              </span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="100" align="right">
          <template #default="{ row }">
            <div class="actions-cell">
              <el-button
                type="primary"
                link
                size="small"
                data-test="open-project-settings"
                @click="handleOpenSettings((row as Project).id)"
              >
                设置
              </el-button>
              <el-button
                type="danger"
                link
                size="small"
                :disabled="submitting"
                @click="handleUnregister(row as Project)"
              >
                解除
              </el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <template #footer>
      <el-button @click="emit('update:visible', false)">关闭</el-button>
    </template>
  </el-dialog>

  <ProjectManageDialog
    v-if="manageDialogKind"
    :kind="manageDialogKind"
    @close="manageDialogKind = null"
    @submitted="onProjectManageSubmitted"
  />
</template>

<style scoped>
.projects-dialog-body {
  display: block;
}

.dialog-desc-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.dialog-desc-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.dialog-desc-text {
  font-size: var(--text-size-12);
  color: var(--color-text-muted);
}

.order-cell {
  display: flex;
  align-items: center;
  gap: 4px;
}

.order-num {
  font-family: var(--font-mono);
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  margin-left: 4px;
}

.name-text {
  font-weight: 500;
}

.path-code {
  font-family: var(--font-mono);
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.visible-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.switch-state-text {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.actions-cell {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

:deep(.is-hidden-row) {
  opacity: 0.6;
}
</style>
