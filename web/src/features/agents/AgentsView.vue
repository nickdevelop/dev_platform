// AgentsView: the flex slot the shell hands to the routed Agent section. The page
// itself owns the full-bleed .page-header and the L0 .page-scroll-body under it.
<script setup lang="ts">
// AgentsView: canvas wrapper for the top-level Agent configuration center.
import { RouterView } from 'vue-router'
</script>

<template>
  <div class="agents-view-container">
    <RouterView v-slot="{ Component }">
        <transition name="agents-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </RouterView>
  </div>
</template>

<style scoped>
.agents-view-container {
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

.agents-fade-enter-active,
.agents-fade-leave-active {
  transition: opacity 0.12s ease-out, transform 0.12s ease-out;
}

.agents-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
</style>
