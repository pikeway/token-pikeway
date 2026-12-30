import { describe, expect, it } from 'vitest'
import { pikewayProxyList } from '../admin/pikewayProxyResponse'

// pikewayProxyResponse.spec.ts verifies malformed API collections fail before
// reaching proxy pickers, while valid empty lists remain usable.

describe('Pikeway proxy response validation', () => {
  it.each([null, undefined, {}, { items: [] }, 'unavailable'])(
    'rejects a non-array response %s',
    (value) => expect(() => pikewayProxyList(value)).toThrow('Invalid proxy list response'),
  )
  it('retains the supplied array', () => {
    const value = [{ id: 1 }]
    expect(pikewayProxyList(value)).toBe(value)
    expect(pikewayProxyList([])).toEqual([])
  })
})
