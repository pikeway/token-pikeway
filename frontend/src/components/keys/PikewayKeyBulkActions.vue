<template>
  <div class="flex flex-wrap items-center gap-2">
    <button
      v-if="keys.length"
      class="btn btn-secondary"
      data-test="pikeway-bulk-edit-keys"
      @click="show = true"
      >{{ t('pikewayBulk.editKeys', { count: keys.length }) }}</button
    >
    <button v-if="keys.length" class="btn btn-secondary" @click="$emit('clear')">{{
      t('pikewayBulk.clear')
    }}</button>
    <PikewayBulkEditKeysModal
      v-if="show"
      :show="show"
      :keys="keys"
      :scope="scope"
      @close="show = false"
      @completed="$emit('completed', $event)"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ApiKey } from '@/api/keys.types'
import PikewayBulkEditKeysModal from './PikewayBulkEditKeysModal.vue'

// PikewayKeyBulkActions.vue owns the bulk-key dialog visibility while the list retains selection and scope.

const props = defineProps<{ keys: ApiKey[]; scope: 'personal' | 'team' }>()
defineEmits<{ clear: []; completed: [ids: number[]] }>()
const { t } = useI18n()
const show = ref(false)
watch(
  () => props.scope,
  () => {
    show.value = false
  },
)
</script>
