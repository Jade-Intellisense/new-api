import { describe, expect, it } from 'vitest'

import { conversationMessages } from '../lib/conversation'
import en from '../locales/en.json'
import fr from '../locales/fr.json'
import ja from '../locales/ja.json'
import ru from '../locales/ru.json'
import vi from '../locales/vi.json'
import zhTW from '../locales/zh-TW.json'
import zh from '../locales/zh.json'

describe('conversation previews', () => {
  it.each([
    ['OpenAI', { messages: [{ role: 'user', content: 'hello' }] }],
    [
      'Claude',
      {
        system: 'rules',
        messages: [
          { role: 'user', content: [{ type: 'text', text: 'hello' }] },
        ],
      },
    ],
    ['Gemini', { contents: [{ role: 'user', parts: [{ text: 'hello' }] }] }],
    ['Responses', { input: 'hello' }],
  ])('shows the user message for %s', (_, payload) => {
    expect(conversationMessages(JSON.stringify(payload))).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ role: 'user', text: 'hello' }),
      ])
    )
  })
  it('preserves SSE message order and ignores terminal and incomplete events', () => {
    const text =
      'data: {"choices":[{"delta":{"content":"hello"}}]}\n\ndata: {"delta":{"text":" world"}}\n\ndata: [DONE]\n\ndata: {'
    expect(conversationMessages(text).map((message) => message.text)).toEqual([
      'hello world',
    ])
  })
  it('reads nested websocket events and preserves repeated message identities', () => {
    const payload = JSON.stringify({
      data: JSON.stringify({
        choices: [{ message: { role: 'assistant', content: 'hello' } }],
      }),
    })
    const messages = conversationMessages(`${payload}\n${payload}\n`)
    expect(messages.map((message) => message.text)).toEqual(['hello', 'hello'])
    expect(new Set(messages.map((message) => message.id)).size).toBe(2)
  })
  it('preserves errors and tool calls and falls back for unsupported content', () => {
    expect(conversationMessages('{"error":{"message":"failed"}}')[0].role).toBe(
      'error'
    )
    expect(
      conversationMessages(
        '{"choices":[{"message":{"tool_calls":[{"id":"call-1"}]}}]}'
      )[0].text
    ).toContain('call-1')
    expect(conversationMessages('not a supported format')).toEqual([])
  })
})

it('provides equivalent key sets in all seven independent locales', () => {
  for (const locale of [zh, zhTW, fr, ja, ru, vi]) {
    expect(Object.keys(locale).sort()).toEqual(Object.keys(en).sort())
    expect(
      Object.values(locale).every(
        (value) => typeof value === 'string' && value.length > 0
      )
    ).toBe(true)
  }
})
