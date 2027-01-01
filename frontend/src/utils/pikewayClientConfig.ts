// pikewayClientConfig.ts enables live search in exported Codex settings while
// leaving request authorization and model capabilities to the gateway.

export const pikewayCodexSearchConfig = 'web_search = "live"\n'

// The custom-provider actor marker enables client-local extensions; Bearer auth remains separate.
export function pikewayCodexProviderAuth(apiKey: string): string {
  return `requires_openai_auth = false\nexperimental_bearer_token = ${JSON.stringify(apiKey)}\nhttp_headers = { "x-openai-actor-authorization" = "local-image-extension" }`
}

export function pikewayCodexFeatures(directAuth: boolean, websocket: boolean): string {
  const features = [
    ...(directAuth ? ['image_generation = true'] : []),
    ...(websocket ? ['responses_websockets_v2 = true'] : []),
  ]
  return features.length ? `\n\n[features]\n${features.join('\n')}` : ''
}

// CCSwitch appends Codex paths itself, so the configured address stays as it is. Only the
// Gemini version is replaced, because Codex never calls it.
export function pikewayCcSwitchEndpoint(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, '').replace(/\/v1beta$/, '/v1')
}
