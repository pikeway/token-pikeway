import { describe, expect, it } from 'vitest'
import { replyParts, requestMessages, systemText } from '../pikewayConversationView'

// pikewayConversationView.spec.ts covers the request and reply shapes of each protocol.

describe('pikewayConversationView', () => {
  it('reads an Anthropic request', () => {
    const req = {
      system: [{ type: 'text', text: 'be nice' }],
      messages: [
        { role: 'user', content: 'hi' },
        {
          role: 'assistant',
          content: [
            { type: 'thinking', thinking: 'hm' },
            { type: 'tool_use', name: 'Bash', input: { command: 'ls' } },
          ],
        },
        {
          role: 'user',
          content: [{ type: 'tool_result', content: [{ type: 'text', text: 'a.txt' }] }],
        },
      ],
    }
    expect(systemText(req)).toBe('be nice')
    const m = requestMessages(req)
    expect(m.map((x) => x.role)).toEqual(['user', 'assistant', 'user'])
    expect(m[1].parts.map((p) => p.kind)).toEqual(['thinking', 'tool'])
    expect(m[1].parts[1].title).toBe('Bash')
    expect(m[2].parts[0]).toEqual({ kind: 'result', text: 'a.txt' })
  })

  it('reads other bodies without throwing', () => {
    expect(requestMessages({ input: 'q' })[0].parts[0].text).toBe('q')
    expect(
      requestMessages({
        messages: [{ role: 'assistant', content: null, tool_calls: [{ id: 1 }] }],
      })[0].parts[0].kind,
    ).toBe('tool')
    expect(
      requestMessages({ contents: [{ role: 'user', parts: [{ text: 'g' }] }] })[0].parts[0].text,
    ).toBe('g')
    expect(requestMessages('raw')[0].parts[0].text).toBe('raw')
    expect(requestMessages(null)).toHaveLength(1)
  })

  it('reads replies', () => {
    expect(replyParts('{"content":[{"type":"text","text":"ok"}]}')).toEqual([
      { kind: 'text', text: 'ok' },
    ])
    expect(replyParts('{"choices":[{"message":{"role":"assistant","content":"c"}}]}')[0].text).toBe(
      'c',
    )
    expect(replyParts('data: x')[0].text).toBe('data: x')
    expect(replyParts('')).toEqual([])
  })
})
