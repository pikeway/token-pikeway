<template>
  <SettingsCard
    :title="t('admin.settings.features.siteBillingMode.title')"
    :description="t('admin.settings.features.siteBillingMode.description')"
  >
    <SettingsSection>
      <SettingRow
        id="pikeway-site-billing-mode"
        :label="t('admin.settings.features.siteBillingMode.label')"
        :hint="t(`admin.settings.features.siteBillingMode.hints.${siteBillingMode}`)"
      >
        <SettingsSegmented
          v-model="siteBillingMode"
          :options="siteBillingModeOptions"
          :ariaLabel="t('admin.settings.features.siteBillingMode.label')"
        />
      </SettingRow>
    </SettingsSection>
  </SettingsCard>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import SettingsCard from '@/components/common/settings/SettingsCard.vue'
import SettingsSection from '@/components/common/settings/SettingsSection.vue'
import SettingRow from '@/components/common/settings/SettingRow.vue'
import SettingsSegmented from '@/components/common/settings/SettingsSegmented.vue'
import {
  SITE_BILLING_MODES,
  resolveSiteBillingMode,
  billingModeToSettings,
  type SiteBillingMode,
  type BillingModeSettings,
} from '@/utils/pikewaySiteBillingMode'

// PikewaySiteBillingMode.vue edits the two persisted switches as one site-mode choice.
const props = defineProps<{ form: BillingModeSettings /* Shared administrator draft. */ }>()
const { form } = props
const { t } = useI18n()
// Both switches share the bulk draft so saving publishes one atomic site mode change.
const siteBillingMode = computed({
  get: () => resolveSiteBillingMode(form),
  set: (mode: SiteBillingMode | null) => {
    if (mode) Object.assign(form, billingModeToSettings(mode))
  },
})
const siteBillingModeOptions = computed(() =>
  SITE_BILLING_MODES.map((value) => ({
    value,
    label: t(`admin.settings.features.siteBillingMode.options.${value}`),
  })),
)
</script>
