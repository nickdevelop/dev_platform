// SettingsView: the flex slot the shell hands to the routed settings section. The page
// itself owns the full-bleed .page-header and the L0 .page-scroll-body under it
// (docs/architecture/frontend-ui-system.md §2.3) — no centred canvas, no extra pad.
<script setup lang="ts">
// Settings center pane wrapper: with category links living in the shell's
// middle column (SettingsNav.vue), this component hosts the active section
// inside a framed canvas following the app-screens guidelines (framed-sheet style,
// compact rhythm, 24px pad, clean section rhythm, zero resting shadows).
import { RouterView } from 'vue-router'
</script>

<template>
  <div class="settings-view-container">
    <RouterView v-slot="{ Component }">
        <transition name="settings-fade" mode="out-in">
          <component :is="Component" />
        </transition>
      </RouterView>
  </div>
</template>

<style scoped>
.settings-view-container {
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

.settings-fade-enter-active,
.settings-fade-leave-active {
  transition: opacity 0.12s ease-out, transform 0.12s ease-out;
}

.settings-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}

.settings-fade-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
</style>
