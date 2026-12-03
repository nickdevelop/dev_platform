<script setup lang="ts">
// AgentsView: canvas wrapper for the top-level Agent configuration center.
import { RouterView } from 'vue-router'
</script>

<template>
  <div class="agents-view-container">
    <div class="agents-view-canvas">
      <RouterView v-slot="{ Component }">
        <transition name="agents-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </RouterView>
    </div>
  </div>
</template>

<style scoped>
.agents-view-container {
  min-width: 0;
  width: 100%;
  min-height: 100%;
  padding: 24px 32px 64px;
  background: var(--color-bg);
}

.agents-view-canvas {
  max-width: 1080px;
  margin: 0 auto;
  width: 100%;
}

@media (max-width: 768px) {
  .agents-view-container {
    padding: 16px 16px 40px;
  }
}

.agents-fade-enter-active,
.agents-fade-leave-active {
  transition: opacity 0.15s ease, transform 0.15s ease;
}

.agents-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
</style>
