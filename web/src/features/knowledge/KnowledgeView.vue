<script setup lang="ts">
// KnowledgeView: route dispatcher for the redesigned Knowledge Base console.
//   - /knowledge          -> KnowledgeOverviewPage (Type 01 overview & management table)
//   - /knowledge/:kbSlug  -> KnowledgeWorkspacePage (spacious 2-column reading/editing workbench)
//   - Shared el-drawer    -> KnowledgeOrganizerDrawer (520px slide-out AI organizer)
import { computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useKnowledgeStore } from '../../stores/knowledge'
import KnowledgeOrganizerDrawer from './KnowledgeOrganizerDrawer.vue'
import KnowledgeOverviewPage from './KnowledgeOverviewPage.vue'
import KnowledgeWorkspacePage from './KnowledgeWorkspacePage.vue'

const route = useRoute()
const store = useKnowledgeStore()

const routeSlug = computed(() =>
  typeof route.params.kbSlug === 'string' && route.params.kbSlug.trim()
    ? route.params.kbSlug.trim()
    : '',
)

async function syncFromRoute() {
  if (!store.basesLoaded) {
    await store.initialize()
  }
  const slug = routeSlug.value
  if (!slug) return
  if (slug !== store.activeKbSlug || !store.trees[slug]) {
    await store.selectBase(slug)
  }
}

onMounted(() => {
  void syncFromRoute().catch(() => {
    // Store records errors; prevent unhandled rejections.
  })
})

watch(routeSlug, () => {
  void syncFromRoute().catch(() => {
    // Store records errors; prevent unhandled rejections.
  })
})
</script>

<template>
  <div class="knowledge-route-host" data-test="knowledge-workbench">
    <KnowledgeWorkspacePage v-if="routeSlug" :key="routeSlug" />
    <KnowledgeOverviewPage v-else />

    <KnowledgeOrganizerDrawer />
  </div>
</template>

<style scoped>
.knowledge-route-host {
  flex: 1;
  min-width: 0;
  min-height: 0;
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
</style>
