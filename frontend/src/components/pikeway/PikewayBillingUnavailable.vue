<template>
  <div class="card empty-state" data-testid="billing-unavailable">
    <Icon name="creditCard" size="lg" class="empty-state-icon" />
    <p class="empty-state-title">{{ t('payment.billingUnavailable') }}</p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

// PikewayBillingUnavailable.vue presents a closed purchase catalog without an unusable form.
const { t } = useI18n()
</script>
