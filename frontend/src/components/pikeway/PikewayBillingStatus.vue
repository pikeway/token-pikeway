<template>
  <SubscriptionProgressMini v-if="enabled" variant="status"><slot /></SubscriptionProgressMini>
  <div v-else class="flex h-9 items-center gap-1 px-3 text-sm"><slot /></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useAppStore } from '@/stores/app'
import SubscriptionProgressMini from '@/components/common/SubscriptionProgressMini.vue'

// PikewayBillingStatus.vue preserves the wallet while avoiding a hidden subscription mount.
const appStore = useAppStore()
const enabled = computed(() => appStore.cachedPublicSettings?.subscription_enabled !== false)
</script>
