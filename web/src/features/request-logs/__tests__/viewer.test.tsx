import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import i18n from '@/i18n/config'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { RequestLogsButton } from '..'
import { BodyViewer } from '../components/body-viewer'
import { RequestLogViewer } from '../components/request-log-viewer'

const initialAuth = useAuthStore.getState().auth
beforeEach(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: initialAuth })
  vi.restoreAllMocks()
})
function wrapper(children: React.ReactNode) {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {children}
    </QueryClientProvider>
  )
}

it.each([0, 1, 10])('hides the request log entry for role %s', (role) => {
  useAuthStore.setState({
    auth: {
      ...initialAuth,
      user: { ...initialAuth.user, id: 1, role } as NonNullable<
        typeof initialAuth.user
      >,
    },
  })
  wrapper(<RequestLogsButton />)
  expect(
    screen.queryByRole('button', { name: 'Request logs' })
  ).not.toBeInTheDocument()
})
it('changes the entry label when the interface language changes', async () => {
  useAuthStore.setState({
    auth: {
      ...initialAuth,
      user: { ...initialAuth.user, id: 1, role: 100 } as NonNullable<
        typeof initialAuth.user
      >,
    },
  })
  wrapper(<RequestLogsButton />)
  expect(screen.getByRole('button', { name: 'Request logs' })).toBeVisible()
  await i18n.changeLanguage('zhCN')
  expect(await screen.findByRole('button', { name: '请求日志' })).toBeVisible()
})
it('applies user filters on search and resets the page', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [], total: 0 } },
  })
  wrapper(<RequestLogViewer />)
  await screen.findByText('No records')
  fireEvent.change(screen.getByRole('textbox', { name: 'Username' }), {
    target: { value: 'alice' },
  })
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/request-logs',
      expect.objectContaining({
        params: expect.objectContaining({ username: 'alice', p: 1 }),
      })
    )
  )
  await userEvent.click(screen.getByRole('button', { name: 'Reset' }))
  expect(screen.getByRole('textbox', { name: 'Username' })).toHaveValue('')
})
it('shows a retry action when loading the list fails', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new Error('test network failure'))
  wrapper(<RequestLogViewer />)
  expect(await screen.findByText('Failed to load request logs')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
})
it('loads large bodies in pages and keeps the complete download available', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (_url, config) => ({
    data: {
      success: true,
      data:
        (config?.params as { offset?: number } | undefined)?.offset === 256
          ? { text: 'world', next_offset: 261, has_more: false }
          : { text: 'hello', next_offset: 256, has_more: true },
    },
  }))
  wrapper(<BodyViewer id='test' side='response' />)
  expect(await screen.findByText('Showing part of the content')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
  expect(await screen.findByText('helloworld')).toBeVisible()
  expect(get).toHaveBeenLastCalledWith(
    '/api/request-logs/test/body/response',
    expect.objectContaining({ params: { offset: 256 } })
  )
  expect(
    screen.getByRole('button', { name: 'Download full content' })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Load more' })
  ).not.toBeInTheDocument()
})

it('opens the full viewer and restores focus to its entry after Escape', async () => {
  useAuthStore.setState({
    auth: {
      ...initialAuth,
      user: { ...initialAuth.user, id: 1, role: 100 } as NonNullable<
        typeof initialAuth.user
      >,
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [], total: 0 } },
  })
  wrapper(<RequestLogsButton />)
  const user = userEvent.setup()
  const trigger = screen.getByRole('button', { name: 'Request logs' })
  await user.click(trigger)
  const dialog = await screen.findByRole('dialog', { name: 'Request logs' })
  expect(
    await within(dialog).findByRole('textbox', { name: 'Username' })
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Request logs' })
    ).not.toBeInTheDocument()
  )
  await waitFor(() => expect(trigger).toHaveFocus())
})
it('prevents a search when the end time precedes the start time', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [], total: 0 } },
  })
  wrapper(<RequestLogViewer />)
  fireEvent.change(screen.getByLabelText('Start time'), {
    target: { value: '2026-12-24T12:00' },
  })
  fireEvent.change(screen.getByLabelText('End time'), {
    target: { value: '2026-12-23T12:00' },
  })
  expect(screen.getByRole('button', { name: 'Search' })).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent(
    'End time must be after start time'
  )
})
