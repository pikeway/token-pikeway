// pikewayProxyResponse.ts rejects malformed proxy lists at the API boundary
// so selection controls receive arrays rather than failing during rendering.

export function pikewayProxyList<T>(value: unknown): T[] {
  if (!Array.isArray(value)) throw new Error('Invalid proxy list response')
  return value as T[]
}
