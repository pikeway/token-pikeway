import { computed, type Ref } from 'vue'

// openaiRelayHost.ts identifies the relay behind an OpenAI base URL. Settings that
// describe one relay store this host, so they stop applying when the address
// changes.

// customOpenAIHost returns the lowercase host of a third-party HTTP address, or
// an empty string for blank, invalid, and official addresses.
export function customOpenAIHost(baseUrl: string): string {
  if (!URL.canParse(baseUrl.trim())) return ''
  const { protocol, hostname } = new URL(baseUrl.trim())
  if (protocol !== 'https:' && protocol !== 'http:') return ''
  const host = hostname.replace(/^\[|\]$|\.$/g, '')
  return host === 'api.openai.com' ? '' : host
}

// useDefaultTierRelay backs the "ignore default tier" switch. The stored host is
// compared with the current address, so editing the address turns the switch off
// and restoring it turns the switch back on.
export function useDefaultTierRelay(baseUrl: Ref<string>, storedHost: Ref<string>) {
  const relayHost = computed(() => customOpenAIHost(baseUrl.value))
  const ignoreDefaultTier = computed({
    get: () => relayHost.value !== '' && storedHost.value === relayHost.value,
    set: (enabled: boolean) => {
      storedHost.value = enabled ? relayHost.value : ''
    },
  })
  return { relayHost, ignoreDefaultTier }
}
