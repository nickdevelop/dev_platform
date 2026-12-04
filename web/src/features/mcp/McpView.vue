<script setup lang="ts">
// McpView: canvas wrapper for the top-level MCP management center.
import { RouterView } from 'vue-router'
</script>

<template>
  <div class="mcp-view-container">
    <div class="mcp-view-canvas">
      <RouterView v-slot="{ Component }">
        <transition name="mcp-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </RouterView>
    </div>
  </div>
</template>

<style scoped>
.mcp-view-container {
  min-width: 0;
  width: 100%;
  min-height: 100%;
  padding: 24px 32px 64px;
  background: var(--color-bg);
}

.mcp-view-canvas {
  max-width: 1080px;
  margin: 0 auto;
  width: 100%;
}

@media (max-width: 768px) {
  .mcp-view-container {
    padding: 16px 16px 40px;
  }
}

.mcp-fade-enter-active,
.mcp-fade-leave-active {
  transition: opacity 0.15s ease, transform 0.15s ease;
}

.mcp-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
</style>
