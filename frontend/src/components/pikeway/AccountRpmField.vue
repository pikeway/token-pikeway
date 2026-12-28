<template>
  <div>
    <label class="input-label" for="pikeway-account-rpm">{{ t('pikewayAccountRpm.label') }}</label>
    <input
      id="pikeway-account-rpm"
      type="number"
      min="1"
      max="10000"
      step="1"
      class="input"
      data-testid="pikeway-account-rpm"
      :value="modelValue ?? ''"
      :placeholder="t('pikewayAccountRpm.placeholder')"
      @input="
        emit('update:modelValue', normalizeAccountRpm(($event.target as HTMLInputElement).value))
      "
    />
    <p class="input-hint">{{ t('pikewayAccountRpm.hint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { normalizeAccountRpm } from '@/utils/pikewayAccountRpm'

// AccountRpmField.vue is a Pikeway addition: the RPM limit field of the provider edit form.
defineProps<{ modelValue: number | null }>()
const emit = defineEmits<{ 'update:modelValue': [value: number | null] }>()
const { t } = useI18n()
</script>
