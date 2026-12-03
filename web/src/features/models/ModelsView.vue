<script setup lang="ts">
// ModelsView: container for the model management center.
// Loads services on mount and keeps `/models` aligned with an active service route.
import { onMounted, watch } from 'vue'
import { RouterView, useRoute, useRouter } from 'vue-router'
import { useModelsStore } from '../../stores/models'

const route = useRoute()
const router = useRouter()
const models = useModelsStore()

function ensureServiceRoute() {
  if (models.services.length === 0) return
  const rawId = route.params.serviceId
  const id = rawId !== undefined ? Number(rawId) : NaN
  const exists = !Number.isNaN(id) && models.services.some((s) => s.id === id)
  if (!exists && route.path.startsWith('/models')) {
    void router.replace({
      name: 'models-service',
      params: { serviceId: String(models.services[0].id) },
    })
  }
}

onMounted(async () => {
  await models.load()
  ensureServiceRoute()
})

watch(
  () => [route.params.serviceId, models.services.length],
  () => {
    ensureServiceRoute()
  },
)
</script>

<template>
  <main class="flex-1 min-w-0 h-full flex flex-col overflow-hidden bg-[var(--color-bg)]" data-test="models-workbench">
    <RouterView />
  </main>
</template>
