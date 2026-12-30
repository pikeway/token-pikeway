// pikewayClientConfig.ts enables live search in exported Codex settings while
// leaving request authorization and model capabilities to the gateway.

export const pikewayCodexSearchConfig = 'web_search = "live"\n'

export function pikewayCcSwitchEndpoint(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, '')
}
