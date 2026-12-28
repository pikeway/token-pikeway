<template>
  <div class="space-y-2">
    <div v-for="(p, i) in parts" :key="i">
      <p v-if="p.kind !== 'text'" class="mb-1 text-xs text-gray-500 dark:text-gray-400">
        {{ t(`conversations.${p.kind}`) }}<template v-if="p.title"> · {{ p.title }}</template>
      </p>
      <pre
        class="whitespace-pre-wrap break-words"
        :class="
          p.kind === 'text'
            ? 'font-sans text-sm text-gray-900 dark:text-gray-100'
            : 'rounded-control bg-surface-subtle p-3 font-mono text-xs text-gray-700 dark:text-gray-300'
        "
        >{{ opened.has(i) ? p.text : p.text.slice(0, LIMIT) }}</pre>
      <button
        v-if="p.text.length > LIMIT && !opened.has(i)"
        type="button"
        class="mt-1 text-xs text-primary-600 hover:underline dark:text-primary-400"
        @click="opened.add(i)"
      >
        {{ t('conversations.showAll', { n: p.text.length }) }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MessagePart } from '@/utils/pikewayConversationView'

// ConversationParts.vue is a Pikeway addition: the pieces of one logged message. Long
// pieces are cut until opened, which keeps agent sessions fast to show.

defineProps<{ parts: MessagePart[] }>()
const { t } = useI18n()
const LIMIT = 2000
const opened = reactive(new Set<number>())
</script>
