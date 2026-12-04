// EnginesView: the flex slot the shell hands to the routed engine section. The page
// itself owns the full-bleed .page-header and the L0 .page-scroll-body under it.
<script setup lang="ts">
// Engines central wrapper view hosting the active engine sub-section.
import { onMounted } from 'vue'
import { RouterView } from 'vue-router'
import { useEnginesStore } from '../../stores/engines'

const enginesStore = useEnginesStore()

onMounted(() => {
  if (!enginesStore.settings) {
    void enginesStore.loadSettings()
  }
})
</script>

<template>
  <div class="engines-view-container">
    <RouterView v-slot="{ Component }">
        <transition name="engines-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </RouterView>
  </div>
</template>

<style scoped>
.engines-view-container {
  /* Iron law 1: the historical centred canvas is retired. This slot is handed
     straight to the routed page, which owns the full-bleed .page-header and the
     L0 .page-scroll-body sitting on it. */
  min-width: 0;
  flex: 1 1 auto;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: var(--color-bg);
}

.engines-fade-enter-active,
.engines-fade-leave-active {
  transition: opacity 0.12s ease-out, transform 0.12s ease-out;
}

.engines-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
</style>
