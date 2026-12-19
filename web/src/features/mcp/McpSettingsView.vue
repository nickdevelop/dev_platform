<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Connection, CopyDocument, Plus, Refresh, RefreshRight, View } from '@element-plus/icons-vue'
import ListEmptyState from '../../shared/components/ListEmptyState.vue'
import McpServerDialog from './McpServerDialog.vue'
import McpToolList from './McpToolList.vue'
import { useMcpStore } from '../../stores/mcp'
import type { McpServer } from '../../api/mcp'

const props = withDefaults(
  defineProps<{
    section?: string
    hideHeader?: boolean
  }>(),
  {
    hideHeader: false,
  },
)

const route = useRoute()
const router = useRouter()
const mcpStore = useMcpStore()

type McpSection = 'gateway' | 'agent-sync' | 'builtin' | 'external'
const activeSection = computed<McpSection>(() => {
  const raw = props.section ?? route?.params?.section
  if (raw === 'agent-sync' || raw === 'builtin' || raw === 'external') return raw
  return 'gateway'
})

const SECTION_META: Record<McpSection, { title: string; desc: string }> = {
  gateway: {
    title: '统一对外 MCP 网关',
    desc: '平台将内置 MCP 能力与已启用的外部 MCP 聚合为单个 Streamable HTTP 网关与 Stdio 桥接入口。',
  },
  'agent-sync': {
    title: '外部编码 Agent 自动配置状态',
    desc: '所有已启用的编码 Agent 会自动挂载平台统一网关（dev_platform）；无原生 MCP 配置文件的后端如实标记为不支持。',
  },
  builtin: {
    title: '平台内置 MCP 能力',
    desc: '平台原生提供的 MCP 工具，默认暴露于内置 Agent 与统一网关，并可在 AI 助手与消息渠道中按需勾选。',
  },
  external: {
    title: '外部 MCP 服务',
    desc: '管理通过 Stdio 或 Streamable HTTP 接入的第三方 MCP 服务；工具名将自动以 Slug 命名空间隔离。',
  },
}

const gatewayEnabled = ref(true)
const autoSyncAgents = ref(true)
const showDialog = ref(false)
const editingServer = ref<McpServer | null>(null)
const testingId = ref(0)
const serversTableRef = ref<any>(null)
const expandedBuiltinSlugs = ref<Record<string, boolean>>({})

watch(
  () => mcpStore.overview,
  (ov) => {
    if (!ov) return
    gatewayEnabled.value = ov.gatewayEnabled
    autoSyncAgents.value = ov.autoSyncAgents
  },
  { immediate: true },
)

onMounted(() => {
  void mcpStore.loadOverview()
})

const overview = computed(() => mcpStore.overview)

const displayedToken = computed(() => {
  if (mcpStore.revealedToken) return mcpStore.revealedToken
  return overview.value?.tokenMasked || '未生成'
})

async function saveGateway() {
  const ok = await mcpStore.saveGatewaySettings(gatewayEnabled.value, autoSyncAgents.value)
  if (ok) {
    ElMessage.success('统一 MCP 网关设置已保存')
  } else {
    ElMessage.error(mcpStore.error || '保存统一 MCP 网关设置失败')
  }
}

async function copyText(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(`已复制${label}`)
  } catch {
    ElMessage.warning('浏览器不支持自动复制，请手动选择复制')
  }
}

async function handleRevealToken() {
  try {
    const token = await mcpStore.revealToken()
    if (token) {
      ElMessage.success('已显示完整网关 Token')
    }
  } catch (err: any) {
    ElMessage.error(err?.message || '获取网关 Token 失败')
  }
}

async function handleCopyToken() {
  try {
    const token = mcpStore.revealedToken || (await mcpStore.revealToken())
    if (token) await copyText(token, '网关 Token')
  } catch (err: any) {
    ElMessage.error(err?.message || '复制网关 Token 失败')
  }
}

async function handleRotateToken() {
  try {
    await ElMessageBox.confirm(
      '轮换后旧 Token 将立即失效。若已开启自动同步，平台会尝试把新配置写入支持 MCP 的外部 Agent；否则需要手动重新同步。',
      '轮换网关 Bearer Token？',
      { type: 'warning', confirmButtonText: '确认轮换', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await mcpStore.rotateToken()
    ElMessage.success('网关 Token 已轮换')
  } catch (err: any) {
    ElMessage.error(err?.message || '轮换网关 Token 失败')
  }
}

async function handleSyncAgent(backend: string, label: string) {
  try {
    const item = await mcpStore.syncAgent(backend)
    if (item?.status?.synced) {
      ElMessage.success(`已将统一网关同步至 ${label}`)
    } else {
      ElMessage.warning(item?.status?.lastError || `同步 ${label} 未完成`)
    }
  } catch (err: any) {
    ElMessage.error(err?.message || `同步 ${label} 失败`)
  }
}

async function handleUnsyncAgent(backend: string, label: string) {
  try {
    await mcpStore.unsyncAgent(backend)
    ElMessage.success(`已从 ${label} 移除 dev_platform MCP 配置`)
  } catch (err: any) {
    ElMessage.error(err?.message || `移除 ${label} 配置失败`)
  }
}

function openCreate() {
  editingServer.value = null
  showDialog.value = true
}

function openEdit(server: McpServer) {
  editingServer.value = server
  showDialog.value = true
}

async function handleReconnect(server: McpServer) {
  try {
    const updated = await mcpStore.reconnectServer(server.id)
    if (updated.status === 'connected') {
      ElMessage.success(`「${server.name}」重连成功（${updated.toolCount} 个工具）`)
    } else {
      ElMessage.warning(updated.lastError || `「${server.name}」状态：${updated.status}`)
    }
  } catch (err: any) {
    ElMessage.error(err?.message || `重连「${server.name}」失败`)
  }
}

async function handleTestExisting(server: McpServer) {
  testingId.value = server.id
  try {
    const res = await mcpStore.testServer({
      serverId: server.id,
      slug: server.slug,
      name: server.name,
      description: server.description,
      transport: server.transport === 'http' ? 'http' : 'stdio',
      enabled: server.enabled,
      command: server.command,
      args: server.args,
      cwd: server.cwd,
      url: server.url,
      timeoutSeconds: server.timeoutSeconds,
    })
    ElMessage.success(`「${server.name}」连通正常，共 ${res.tools?.length ?? 0} 个工具`)
  } catch (err: any) {
    ElMessage.error(err?.message || `测试「${server.name}」失败`)
  } finally {
    testingId.value = 0
  }
}

async function handleDelete(server: McpServer) {
  try {
    await ElMessageBox.confirm(
      `删除后，该外部 MCP 提供的工具将从平台内置 Agent 与统一网关中移除。`,
      `删除 MCP 服务「${server.name}」？`,
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消', confirmButtonType: 'danger' },
    )
  } catch {
    return
  }
  try {
    await mcpStore.removeServer(server.id)
    ElMessage.success(`已删除「${server.name}」`)
  } catch (err: any) {
    ElMessage.error(err?.message || `删除「${server.name}」失败`)
  }
}

function toggleBuiltinTools(slug: string) {
  expandedBuiltinSlugs.value[slug] = !expandedBuiltinSlugs.value[slug]
}

function handleServerExpandChange(row: McpServer, expandedOrRows: McpServer[] | boolean) {
  const isExpanded = Array.isArray(expandedOrRows)
    ? expandedOrRows.some((r) => r.id === row.id)
    : Boolean(expandedOrRows)
  if (isExpanded && row.enabled && row.status === 'disconnected' && mcpStore.reconnectingId !== row.id) {
    void mcpStore.reconnectServer(row.id).catch(() => {})
  }
}

function toggleExternalRow(row: McpServer) {
  serversTableRef.value?.toggleRowExpansion(row)
}

function statusTagType(status: string): 'success' | 'danger' | 'info' | 'warning' {
  switch (status) {
    case 'connected':
      return 'success'
    case 'error':
      return 'danger'
    case 'disabled':
      return 'info'
    default:
      return 'warning'
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case 'connected':
      return '已连接'
    case 'error':
      return '异常'
    case 'disabled':
      return '已停用'
    case 'disconnected':
      return '未连接'
    default:
      return status
  }
}
</script>

<template>
  <div class="mcp-settings-view" data-test="mcp-settings-view">
    <header v-if="!props.hideHeader" class="page-header">
      <div class="page-header-left">
        <div class="page-title-row">
          <h1 class="page-title">{{ SECTION_META[activeSection].title }}</h1>
        </div>
        <p class="page-subtitle">
          {{ SECTION_META[activeSection].desc }}
        </p>
      </div>
      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="mcpStore.loading" @click="mcpStore.loadOverview()">
          刷新状态
        </el-button>
        <el-button
          v-if="activeSection === 'external'"
          type="primary"
          :icon="Plus"
          data-test="btn-add-mcp-server"
          @click="openCreate"
        >
          新增外部 MCP
        </el-button>
      </div>
    </header>

    <div class="page-scroll-body">
      <!-- 1. 统一 MCP 网关 -->
      <section v-if="activeSection === 'gateway'" class="surface-card" data-test="mcp-gateway-panel">
        <div class="surface-card-head">
          <div>
            <h2 class="surface-card-title">统一对外 MCP 网关</h2>
            <p class="surface-card-desc">
              平台将内置 MCP 能力与已启用的外部 MCP 聚合为单个 Streamable HTTP 网关与 Stdio 桥接入口。
            </p>
          </div>
          <el-button
            type="primary"
            size="small"
            :loading="mcpStore.savingGateway"
            data-test="btn-save-mcp-gateway"
            @click="saveGateway"
          >
            保存网关设置
          </el-button>
        </div>
        <div class="form-measure">

          <div class="gateway-grid">
            <div class="inset-switch-row">
              <div>
                <div class="inset-switch-title">启用统一 MCP 网关</div>
                <div class="inset-switch-desc">
                  开启后，外部编码 Agent 与外部 MCP 客户端可通过 Bearer Token 访问平台聚合网关。
                </div>
              </div>
              <el-switch v-model="gatewayEnabled" data-test="switch-gateway-enabled" />
            </div>

            <div class="inset-switch-row">
              <div>
                <div class="inset-switch-title">自动同步配置至外部编码 Agent</div>
                <div class="inset-switch-desc">
                  当 MCP 服务增删改或轮换网关 Token 时，自动更新本机 OpenCode、Pi、Antigravity 的 MCP 配置。
                </div>
              </div>
              <el-switch v-model="autoSyncAgents" data-test="switch-auto-sync-agents" />
            </div>
          </div>

          <div v-if="overview" class="gateway-endpoints">
            <div class="endpoint-row">
              <span class="endpoint-label">HTTP 网关端点</span>
              <code class="endpoint-code font-mono">{{ overview.gatewayUrl }}</code>
              <el-button
                size="small"
                :icon="CopyDocument"
                @click="copyText(overview.gatewayUrl, '网关 URL')"
              >
                复制
              </el-button>
            </div>

            <div class="endpoint-row">
              <span class="endpoint-label">Bearer Token</span>
              <code class="endpoint-code font-mono" data-test="gateway-token-display">{{ displayedToken }}</code>
              <div class="endpoint-actions">
                <el-button size="small" :icon="View" @click="handleRevealToken">查看</el-button>
                <el-button size="small" :icon="CopyDocument" @click="handleCopyToken">复制</el-button>
                <el-button size="small" :icon="RefreshRight" @click="handleRotateToken">轮换</el-button>
              </div>
            </div>

            <div class="endpoint-row">
              <span class="endpoint-label">Stdio 桥接命令</span>
              <code class="endpoint-code font-mono">{{ overview.stdioBridgeCommand }}</code>
              <el-button
                size="small"
                :icon="CopyDocument"
                @click="copyText(overview.stdioBridgeCommand, 'Stdio 桥接命令')"
              >
                复制
              </el-button>
            </div>
          </div>
        </div>
      </section>

      <!-- 2. 外部 Agent 自动挂载同步 -->
      <section v-if="activeSection === 'agent-sync'" class="surface-card" data-test="mcp-agent-sync-panel">
        <div class="surface-card-head">
          <h2 class="surface-card-title">外部编码 Agent 自动配置状态</h2>
          <p class="surface-card-desc">
            所有已启用的编码 Agent 会自动挂载平台统一网关（dev_platform）；无原生 MCP 配置文件的后端如实标记为不支持。
          </p>
        </div>
        <div class="form-measure">

          <div class="agent-sync-grid">
            <div
              v-for="agent in mcpStore.agents"
              :key="agent.backend"
              class="agent-sync-card"
              :data-test="`mcp-agent-card-${agent.backend}`"
            >
              <div class="agent-sync-top">
                <div class="agent-sync-name-wrap">
                  <span class="agent-sync-name">{{ agent.label }}</span>
                  <span class="agent-sync-backend font-mono">{{ agent.backend }}</span>
                </div>
                <el-tag
                  v-if="!agent.supportsMcp"
                  type="info"
                  effect="light"
                  disable-transitions
                >
                  不支持 MCP
                </el-tag>
                <el-tag
                  v-else
                  :type="agent.status.synced ? 'success' : 'warning'"
                  effect="light"
                  disable-transitions
                >
                  {{ agent.status.synced ? '已挂载' : '未同步' }}
                </el-tag>
              </div>

              <p class="agent-sync-detail">
                {{
                  agent.status.lastError ||
                  agent.status.detail ||
                  (agent.status.autoMounted
                    ? '会话创建时自动注入平台统一网关'
                    : agent.supportsMcp
                      ? '准备就绪'
                      : '该后端暂无原生 MCP 配置机制')
                }}
              </p>
              <p v-if="agent.status.configPath" class="agent-sync-path font-mono" :title="agent.status.configPath">
                {{ agent.status.configPath }}
              </p>

              <div v-if="agent.supportsMcp && !agent.status.autoMounted" class="agent-sync-actions">
                <el-button
                  size="small"
                  type="primary"
                  :loading="mcpStore.syncingBackend === agent.backend"
                  :data-test="`btn-sync-agent-${agent.backend}`"
                  @click="handleSyncAgent(agent.backend, agent.label)"
                >
                  {{ agent.status.synced ? '重新同步' : '一键同步' }}
                </el-button>
                <el-button
                  v-if="agent.status.synced"
                  size="small"
                  :loading="mcpStore.syncingBackend === agent.backend"
                  @click="handleUnsyncAgent(agent.backend, agent.label)"
                >
                  移除配置
                </el-button>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- 3. 平台内置 MCP 能力 -->
      <section v-if="activeSection === 'builtin'" class="surface-card" data-test="mcp-builtin-panel">
        <div class="surface-card-head">
          <div>
            <h2 class="surface-card-title">平台内置 MCP 能力</h2>
            <p class="surface-card-desc">
              平台原生提供的 MCP 工具，默认暴露于内置 Agent 与统一网关，并可在 AI 助手与消息渠道中按需勾选。
            </p>
          </div>
          <el-button size="small" @click="router.push('/org/memories')">管理记忆库</el-button>
        </div>
        <div class="form-measure">

          <div class="builtin-list">
            <div
              v-for="srv in mcpStore.internalServers"
              :key="srv.slug"
              class="builtin-card"
              :data-test="`mcp-builtin-${srv.slug}`"
            >
              <div class="builtin-card-head">
                <div class="builtin-title-group">
                  <span class="builtin-title">{{ srv.name }}</span>
                  <el-tag class="entity-chip entity-chip--mcp-internal" effect="light" disable-transitions>
                    内置 · {{ srv.slug }}
                  </el-tag>
                  <el-tag
                    :type="statusTagType(srv.status)"
                    effect="light"
                    disable-transitions
                  >
                    {{ statusLabel(srv.status) }}
                  </el-tag>
                </div>
                <div class="builtin-head-actions">
                  <span class="builtin-count font-mono">
                    {{ srv.enabledToolCount ?? srv.toolCount }} / {{ srv.toolCount }} 个工具
                  </span>
                  <el-button link type="primary" size="small" @click="toggleBuiltinTools(srv.slug)">
                    {{ expandedBuiltinSlugs[srv.slug] ? '收起工具列表' : '管理与查看工具' }}
                  </el-button>
                </div>
              </div>
              <p class="surface-card-desc">{{ srv.description }}</p>
              <McpToolList v-if="expandedBuiltinSlugs[srv.slug]" :server="srv" />
              <div v-else class="builtin-tools">
                <el-tooltip
                  v-for="tool in srv.tools"
                  :key="tool.rawName"
                  :content="tool.description || tool.name"
                  placement="top"
                >
                  <el-tag
                    :type="tool.enabled ? undefined : 'info'"
                    effect="plain"
                    disable-transitions
                  >
                    {{ tool.name }}
                  </el-tag>
                </el-tooltip>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- 4. 外部 MCP 服务 -->
      <section v-if="activeSection === 'external'" class="surface-card" data-test="mcp-external-panel">
        <div class="surface-card-head">
          <div>
            <h2 class="surface-card-title">外部 MCP 服务</h2>
            <p class="surface-card-desc">
              管理通过 Stdio 或 Streamable HTTP 接入的第三方 MCP 服务；工具名将自动以 Slug 命名空间隔离。
            </p>
          </div>
          <el-button
            v-if="props.hideHeader"
            type="primary"
            size="small"
            :icon="Plus"
            data-test="btn-add-mcp-server"
            @click="openCreate"
          >
            新增外部 MCP
          </el-button>
        </div>

        <el-table
          ref="serversTableRef"
          :data="mcpStore.externalServers"
          row-key="id"
          data-test="mcp-servers-table"
          @expand-change="handleServerExpandChange"
        >
          <el-table-column type="expand" width="40">
            <template #default="{ row }">
              <McpToolList :server="row as McpServer" />
            </template>
          </el-table-column>

          <el-table-column label="服务名称" min-width="170">
            <template #default="{ row }">
              <div class="srv-name-cell">
                <span class="srv-name">{{ row.name }}</span>
                <span class="srv-slug font-mono">{{ row.slug }}</span>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="协议" width="80">
            <template #default="{ row }">
              <el-tag
                :class="['entity-chip', row.transport === 'http' ? 'entity-chip--transport-http' : 'entity-chip--transport-stdio']"
                effect="light"
                disable-transitions
              >
                {{ row.transport === 'http' ? 'HTTP' : 'Stdio' }}
              </el-tag>
            </template>
          </el-table-column>

          <el-table-column label="接入目标" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="font-mono text-platform-text-muted">
                {{ row.transport === 'http' ? row.url : `${row.command || ''} ${(row.args || []).join(' ')}`.trim() || '—' }}
              </span>
            </template>
          </el-table-column>

          <el-table-column label="状态" width="84">
            <template #default="{ row }">
              <el-tooltip :disabled="!row.lastError" :content="row.lastError" placement="top">
                <el-tag
                  :type="statusTagType(row.status)"
                  effect="light"
                  disable-transitions
                >
                  {{ statusLabel(row.status) }}
                </el-tag>
              </el-tooltip>
            </template>
          </el-table-column>

          <el-table-column label="工具数" width="86" align="right">
            <template #default="{ row }">
              <el-button link size="small"
                type="primary"
                class="font-mono"
                @click="toggleExternalRow(row as McpServer)"
              >
                {{ row.enabledToolCount ?? row.toolCount ?? 0 }}/{{ row.toolCount ?? 0 }}
              </el-button>
            </template>
          </el-table-column>

          <el-table-column label="操作" width="200" align="right">
            <template #default="{ row }">
              <div class="inline-flex items-center">
                <el-button link size="small"
                  type="primary"
                  :loading="testingId === row.id"
                  @click="handleTestExisting(row as McpServer)"
                >
                  测试
                </el-button>
                <el-button link size="small"
                  type="primary"
                  :loading="mcpStore.reconnectingId === row.id"
                  @click="handleReconnect(row as McpServer)"
                >
                  重连
                </el-button>
                <el-button link size="small" type="primary" @click="openEdit(row as McpServer)">编辑</el-button>
                <el-button link size="small" type="danger" @click="handleDelete(row as McpServer)">删除</el-button>
              </div>
            </template>
          </el-table-column>

          <template #empty>
            <ListEmptyState
              :state="mcpStore.loading ? 'loading' : 'empty'"
              :icon="Connection"
              title="暂未配置外部 MCP 服务"
              hint="可接入 GitHub、文件系统、数据库或自建 MCP 服务，启用后自动聚合到统一网关与智能体工具中。"
              :rows="4"
            >
              <el-button type="primary" :icon="Plus" @click="openCreate">新增外部 MCP</el-button>
            </ListEmptyState>
          </template>
        </el-table>
      </section>

      <McpServerDialog
        v-if="showDialog"
        :server="editingServer"
        @cancel="showDialog = false"
        @saved="showDialog = false"
      />
    </div>
  </div>
</template>

<style scoped>
/* The shell hands this slot over; the page owns the full-bleed header and the
   L0 scrolling canvas underneath it (§2.3). */
.mcp-settings-view {
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.gateway-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.gateway-endpoints {
  margin-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.endpoint-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
}

.endpoint-label {
  flex: none;
  width: 108px;
  font-size: var(--text-size-12);
  font-weight: 500;
  color: var(--color-text-muted);
}

.endpoint-code {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-size-12);
  color: var(--color-text);
}

.endpoint-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.agent-sync-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.agent-sync-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
}

.agent-sync-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.agent-sync-name-wrap {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.agent-sync-name {
  font-size: var(--text-size-13);
  font-weight: 600;
  color: var(--color-text);
}

.agent-sync-backend {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.agent-sync-detail {
  margin: 0;
  font-size: var(--text-size-12);
  line-height: 1.45;
  color: var(--color-text-muted);
}

.agent-sync-path {
  margin: 0;
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.agent-sync-actions {
  margin-top: 4px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.builtin-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.builtin-card {
  padding: 12px 14px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius);
  background: var(--color-surface);
}

.builtin-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.builtin-title-group {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.builtin-title {
  font-size: var(--text-size-13);
  font-weight: 600;
  color: var(--color-text);
}

.builtin-head-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.builtin-count {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

.builtin-tools {
  margin-top: 8px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.srv-name-cell {
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.srv-name {
  font-weight: 500;
  color: var(--color-text);
}

.srv-slug {
  font-size: var(--text-size-11);
  color: var(--color-text-muted);
}

@media (max-width: 900px) {
  .gateway-grid,
  .agent-sync-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
