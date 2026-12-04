<script setup lang="ts">
// OrganizationView: Main container for Organization center.
// Hosts pure object governance for AI Assistants, AI Employees, and AI Teams.
import { RouterView } from 'vue-router'
</script>

<template>
  <main class="org-workbench" data-test="org-workbench">
    <RouterView />
  </main>
</template>
