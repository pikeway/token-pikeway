<template>
  <a
    ref="link"
    :href="href"
    target="_blank"
    rel="noopener noreferrer"
    class="btn btn-secondary btn-sm absolute z-10 shadow-sm backdrop-blur"
    :style="{ left: `${position.x}px`, top: `${position.y}px`, touchAction: 'none' }"
    @pointerdown="start"
    @pointermove="move"
    @pointerup="finish"
    @pointercancel="finish"
    @click="click"
  >
    <Icon name="externalLink" size="sm" class="mr-1.5" :stroke-width="2" />
    {{ t('customPage.openInNewTab') }}
  </a>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

// PikewayCustomPageLink.vue moves the embedded-page link inside its container
// while preserving ordinary keyboard activation and suppressing drag clicks.

defineProps<{ href: string }>()
const { t } = useI18n()
const link = ref<HTMLAnchorElement>()
const position = reactive({ x: 12, y: 12 })
let drag: { id: number; x: number; y: number; left: number; top: number } | undefined
let dragged = false
let observer: ResizeObserver | undefined

function clamp() {
  const element = link.value
  const parent = element?.parentElement
  if (!element || !parent) return
  position.x = Math.min(
    Math.max(0, position.x),
    Math.max(0, parent.clientWidth - element.offsetWidth),
  )
  position.y = Math.min(
    Math.max(0, position.y),
    Math.max(0, parent.clientHeight - element.offsetHeight),
  )
}
function start(event: PointerEvent) {
  if (!event.isPrimary || (event.pointerType === 'mouse' && event.button !== 0)) return
  dragged = false
  drag = {
    id: event.pointerId,
    x: event.clientX,
    y: event.clientY,
    left: position.x,
    top: position.y,
  }
  link.value?.setPointerCapture?.(event.pointerId)
}
function move(event: PointerEvent) {
  if (!drag || drag.id !== event.pointerId) return
  const dx = event.clientX - drag.x
  const dy = event.clientY - drag.y
  if (Math.hypot(dx, dy) > 5) dragged = true
  if (!dragged) return
  position.x = drag.left + dx
  position.y = drag.top + dy
  clamp()
}
function finish(event: PointerEvent) {
  if (!drag || event.pointerId !== drag.id) return
  if (link.value?.hasPointerCapture?.(event.pointerId))
    link.value.releasePointerCapture(event.pointerId)
  drag = undefined
}
function click(event: MouseEvent) {
  if (dragged && event.detail !== 0) {
    event.preventDefault()
    event.stopPropagation()
  }
  dragged = false
}
onMounted(() => {
  const element = link.value
  if (element?.parentElement)
    position.x = element.parentElement.clientWidth - element.offsetWidth - 12
  clamp()
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(clamp)
    if (element?.parentElement) observer.observe(element.parentElement)
  }
  window.addEventListener('resize', clamp)
})
onBeforeUnmount(() => {
  observer?.disconnect()
  window.removeEventListener('resize', clamp)
})
</script>
