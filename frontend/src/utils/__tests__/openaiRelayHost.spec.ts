import { ref } from 'vue'
import { describe, expect, it } from 'vitest'

import { customOpenAIHost, useDefaultTierRelay } from '../openaiRelayHost'

// openaiRelayHost.spec.ts checks which addresses can opt in and that the choice
// belongs to one relay.

describe('customOpenAIHost', () => {
  it.each([
    ['https://Relay.example.com:8443/v1', 'relay.example.com'],
    [' http://10.0.0.2 ', '10.0.0.2'],
    ['https://api.openai.com/v1', ''],
    ['https://api.openai.com./v1', ''],
    ['ftp://relay.example.com', ''],
    ['relay.example.com', ''],
    ['', ''],
  ])('%s', (baseUrl, host) => {
    expect(customOpenAIHost(baseUrl)).toBe(host)
  })
})

describe('useDefaultTierRelay', () => {
  it('turns off when the address changes', () => {
    const baseUrl = ref('https://relay.example.com/v1')
    const stored = ref('')
    const { ignoreDefaultTier } = useDefaultTierRelay(baseUrl, stored)
    ignoreDefaultTier.value = true
    expect(stored.value).toBe('relay.example.com')
    baseUrl.value = 'https://other.example.com'
    expect(ignoreDefaultTier.value).toBe(false)
    baseUrl.value = 'https://relay.example.com/v2'
    expect(ignoreDefaultTier.value).toBe(true)
  })
})
