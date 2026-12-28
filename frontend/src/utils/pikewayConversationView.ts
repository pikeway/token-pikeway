// pikewayConversationView.ts is a Pikeway addition: it turns a logged request and reply
// into readable pieces. It handles Anthropic, OpenAI chat / responses and Gemini bodies;
// anything unknown is shown as JSON.

export interface MessagePart {
  kind: 'text' | 'thinking' | 'tool' | 'result' | 'other'
  title?: string
  text: string
}
export interface MessageView {
  role: string
  parts: MessagePart[]
}

type Obj = Record<string, unknown>
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v)
const pretty = (v: unknown) => (typeof v === 'string' ? v : (JSON.stringify(v, null, 2) ?? ''))

function plain(v: unknown): string {
  if (typeof v === 'string') return v
  if (Array.isArray(v))
    return v.map((x) => (isObj(x) && typeof x.text === 'string' ? x.text : pretty(x))).join('\n')
  return pretty(v)
}

function part(v: unknown): MessagePart {
  if (typeof v === 'string') return { kind: 'text', text: v }
  if (!isObj(v)) return { kind: 'other', text: pretty(v) }
  if (v.type === 'thinking') return { kind: 'thinking', text: plain(v.thinking) }
  if (v.type === 'tool_result') return { kind: 'result', text: plain(v.content) }
  if (typeof v.type === 'string' && v.type.endsWith('tool_use'))
    return { kind: 'tool', title: String(v.name ?? ''), text: pretty(v.input) }
  if (typeof v.text === 'string') return { kind: 'text', text: v.text }
  return { kind: 'other', title: typeof v.type === 'string' ? v.type : undefined, text: pretty(v) }
}

function message(v: unknown): MessageView {
  if (!isObj(v)) return { role: '', parts: [part(v)] }
  const content = v.content ?? v.parts
  if (v.role === undefined || content === undefined) {
    if (Array.isArray(v.tool_calls))
      return {
        role: String(v.role ?? ''),
        parts: v.tool_calls.map((c) => ({ kind: 'tool', text: pretty(c) })),
      }
    return { role: String(v.role ?? v.type ?? ''), parts: [{ kind: 'other', text: pretty(v) }] }
  }
  const parts = Array.isArray(content) ? content.map(part) : content === null ? [] : [part(content)]
  if (Array.isArray(v.tool_calls))
    parts.push(...v.tool_calls.map((c): MessagePart => ({ kind: 'tool', text: pretty(c) })))
  return { role: String(v.role), parts }
}

export function requestMessages(request: unknown): MessageView[] {
  if (!isObj(request)) return [{ role: '', parts: [{ kind: 'other', text: pretty(request) }] }]
  for (const key of ['messages', 'input', 'contents']) {
    const list = request[key]
    if (Array.isArray(list)) return list.map(message)
    if (typeof list === 'string') return [{ role: 'user', parts: [{ kind: 'text', text: list }] }]
  }
  return [{ role: '', parts: [{ kind: 'other', text: pretty(request) }] }]
}

export function systemText(request: unknown): string {
  if (!isObj(request)) return ''
  const v = request.system ?? request.instructions ?? request.systemInstruction
  return v === undefined || v === null ? '' : plain(v)
}

export function replyParts(response: string): MessagePart[] {
  if (!response) return []
  try {
    const v: unknown = JSON.parse(response)
    if (isObj(v)) {
      if (Array.isArray(v.content)) {
        const parts = v.content.map(part)
        if (v.stream_errors)
          parts.push({ kind: 'other', title: 'error', text: pretty(v.stream_errors) })
        return parts
      }
      if (Array.isArray(v.choices))
        return v.choices.flatMap((c) => (isObj(c) ? message(c.message).parts : []))
    }
    return [{ kind: 'other', text: pretty(v) }]
  } catch {
    return [{ kind: 'other', text: response }]
  }
}
