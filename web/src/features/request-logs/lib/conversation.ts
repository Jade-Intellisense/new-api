export interface Message {
  id?: string
  role: string
  text: string
}
function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
function textContent(value: unknown): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value)) {
    return value.map(textContent).filter(Boolean).join('\n')
  }
  if (!record(value)) return ''
  if (typeof value.text === 'string') return value.text
  if (typeof value.content === 'string') return value.content
  // Tool calls and media references remain visible without loading remote URLs.
  return JSON.stringify(value, null, 2)
}

function appendDelta(messages: Message[], text: string) {
  const previous = messages.at(-1)
  if (previous?.role === 'assistant') {
    previous.text += text
    return
  }
  messages.push({ role: 'assistant', text })
}

export function conversationMessages(text: string): Message[] {
  const messages: Message[] = []
  const parse = (value: unknown) => {
    if (!record(value)) return
    if (typeof value.data === 'string') {
      try {
        value = JSON.parse(value.data)
      } catch {
        return
      }
    }
    if (!record(value)) return
    if (typeof value.system === 'string') {
      messages.push({ role: 'system', text: value.system })
    }
    if (typeof value.instructions === 'string') {
      messages.push({ role: 'system', text: value.instructions })
    }
    const items =
      value.messages ?? value.input ?? value.contents ?? value.output
    if (Array.isArray(items)) {
      for (const item of items) {
        if (record(item)) {
          messages.push({
            role: String(item.role ?? 'assistant'),
            text: textContent(item.content ?? item.parts ?? item),
          })
        }
      }
    } else if (typeof items === 'string') {
      messages.push({ role: 'user', text: items })
    }
    if (Array.isArray(value.choices)) {
      for (const choice of value.choices) {
        if (!record(choice)) continue
        const message = choice.message ?? choice.delta
        if (record(message)) {
          const content = textContent(message.content ?? message.tool_calls)
          if (content && choice.delta) {
            appendDelta(messages, content)
          } else if (content) {
            messages.push({
              role: String(message.role ?? 'assistant'),
              text: content,
            })
          }
        }
      }
    }
    if (Array.isArray(value.candidates)) {
      for (const candidate of value.candidates) {
        if (!record(candidate) || !record(candidate.content)) continue
        messages.push({
          role: 'assistant',
          text: textContent(candidate.content.parts),
        })
      }
    }
    if (Array.isArray(value.content)) {
      messages.push({
        role: String(value.role ?? 'assistant'),
        text: textContent(value.content),
      })
    }
    if (record(value.delta)) {
      const content = value.delta.text ?? value.delta.partial_json
      if (typeof content === 'string') {
        appendDelta(messages, content)
      }
    } else if (typeof value.delta === 'string') {
      appendDelta(messages, value.delta)
    }
    if (value.error) {
      messages.push({
        role: 'error',
        text: JSON.stringify(value.error, null, 2),
      })
    }
  }
  try {
    parse(JSON.parse(text))
  } catch {
    for (const line of text.split('\n')) {
      const raw = line.startsWith('data:') ? line.slice(5).trim() : line.trim()
      if (!raw || raw === '[DONE]') continue
      try {
        parse(JSON.parse(raw))
      } catch {
        /* An incomplete last event remains in the raw view. */
      }
    }
  }
  const seen = new Map<string, number>()
  return messages.map((message, index) => {
    const signature = `${message.role}-${message.text}`
    const occurrence = seen.get(signature) ?? 0
    seen.set(signature, occurrence + 1)
    return { ...message, id: `${message.role}-${index}-${occurrence}` }
  })
}
