<template>
  <AppLayout>
    <article class="card mx-auto max-w-3xl p-5 sm:p-8">
      <PersonalMenuPanel :item-id="Number(route.params.id)" />
    </article>
  </AppLayout>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import PersonalMenuPanel from '@/components/common/PersonalMenuPanel.vue'

const route = useRoute()
</script>
