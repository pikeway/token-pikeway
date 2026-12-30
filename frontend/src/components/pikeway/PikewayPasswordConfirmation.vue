<template>
  <div>
    <label for="confirmPassword" class="input-label">{{ t('auth.confirmPassword') }}</label>
    <div class="input-icon-wrap input-icon-lg">
      <div class="input-icon">
        <Icon name="lock" size="md" class="text-gray-400 dark:text-dark-500" />
      </div>
      <input
        id="confirmPassword"
        v-model="value"
        :type="visible ? 'text' : 'password'"
        required
        autocomplete="new-password"
        :disabled="disabled"
        class="input input-has-icon input-has-icon-right"
        :class="{ 'input-error': error }"
        :placeholder="t('auth.confirmPassword')"
      />
      <button
        type="button"
        :disabled="disabled"
        :aria-label="t('auth.confirmPassword')"
        :aria-pressed="visible"
        class="input-icon-right text-gray-400 transition-colors hover:text-gray-600 dark:hover:text-dark-300"
        @click="visible = !visible"
      >
        <Icon :name="visible ? 'eyeOff' : 'eye'" size="sm" />
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

// PikewayPasswordConfirmation.vue confirms registration passwords without adding
// the confirmation value to API requests or persisted registration drafts.

defineProps<{ disabled: boolean; error: string }>()
const value = defineModel<string>({ required: true })
const visible = ref(false)
const { t } = useI18n()
</script>
