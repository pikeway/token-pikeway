<template>
  <div role="group" :aria-label="t('admin.providers.openai.imageSizeTiers')" class="flex gap-4">
    <label
      v-for="tier in imageSizeTiers"
      :key="tier"
      class="flex cursor-pointer items-center gap-2 text-sm text-ink-ui"
    >
      <input
        type="checkbox"
        :value="tier"
        :checked="tiers.includes(tier)"
        :data-testid="`image-size-tier-${tier}`"
        class="h-3.5 w-3.5 shrink-0 rounded-compact border-black/8 dark:border-dark-600"
        @change="toggle(tier, ($event.target as HTMLInputElement).checked)"
      />
      {{ tier }}
    </label>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { imageSizeTiers, type ImageSizeTier } from './imageSizeTiers'

// ImageSizeTiersField.vue edits the image size tiers one provider accepts. The
// parent dialog owns the list and supplies the row label and explanation.

// tiers is empty when the provider accepts every size.
const tiers = defineModel<ImageSizeTier[]>({ required: true })
// t resolves the group's accessible name.
const { t } = useI18n()

// toggle replaces the list in size order, so equal choices store equal values.
function toggle(tier: ImageSizeTier, accepted: boolean) {
  tiers.value = imageSizeTiers.filter((item) =>
    item === tier ? accepted : tiers.value.includes(item),
  )
}
</script>
