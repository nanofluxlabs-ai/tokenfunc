// TokenFunc 二开：全局模型配置卡片里的 owned_by 别名编辑器交互回归
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { GlobalSettingsCard } from '../global-settings-card'

const ALIASES_KEY = 'tokenfunc_model_setting.owned_by_aliases'

function Fixture(props: { aliases: string }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <GlobalSettingsCard
          defaultValues={{
            global: {
              pass_through_request_enabled: false,
              thinking_model_blacklist: '[]',
              chat_completions_to_responses_policy: '{}',
            },
            general_setting: {
              ping_interval_enabled: false,
              ping_interval_seconds: 60,
            },
            tokenfunc_model_setting: {
              owned_by_aliases: props.aliases,
            },
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

async function renderCard(aliases: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const router = createRouter({
    routeTree: createRootRoute({ component: () => <Fixture aliases={aliases} /> }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return screen.findByRole('button', { name: 'Add alias' })
}

function aliasInputs() {
  return screen.getAllByRole('textbox', { name: 'Public owner name' })
}

function typeComboboxes() {
  return screen.getAllByRole('combobox', { name: 'Channel type' })
}

async function pickChannelType(
  user: ReturnType<typeof userEvent.setup>,
  combobox: HTMLElement,
  label: string
) {
  await user.click(combobox)
  await user.click(await screen.findByRole('option', { name: label }))
}

beforeEach(() => {
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

test('renders one row per configured alias with the channel type name', async () => {
  await renderCard('{"59":"openai"}')
  expect(typeComboboxes()).toHaveLength(1)
  expect(typeComboboxes()[0]).toHaveValue('Sub2API')
  expect(aliasInputs()[0]).toHaveValue('openai')
})

test('shows the empty state when nothing is configured', async () => {
  await renderCard('{}')
  expect(screen.getByText('No aliases configured')).toBeInTheDocument()
  expect(screen.queryAllByRole('combobox', { name: 'Channel type' })).toHaveLength(0)
})

test('adding a row and saving sends only the aliases option as formatted JSON', async () => {
  const user = userEvent.setup()
  const addButton = await renderCard('{"59":"openai"}')
  await user.click(addButton)
  expect(typeComboboxes()).toHaveLength(2)

  await pickChannelType(user, typeComboboxes()[1], 'New API')
  await user.type(aliasInputs()[1], 'custom')
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
  expect(api.put).toHaveBeenCalledWith('/api/option/', {
    key: ALIASES_KEY,
    value: JSON.stringify({ '59': 'openai', '60': 'custom' }, null, 2),
  })
})

test('a duplicate channel type blocks saving and marks the row invalid', async () => {
  const user = userEvent.setup()
  const addButton = await renderCard('{"59":"openai"}')
  await user.click(addButton)
  await pickChannelType(user, typeComboboxes()[1], 'Sub2API')
  await user.type(aliasInputs()[1], 'custom')

  expect(screen.getByText('Duplicate channel type')).toBeInTheDocument()
  expect(typeComboboxes()[1]).toHaveAttribute('aria-invalid', 'true')
  expect(screen.getByRole('button', { name: 'Save Changes' })).toBeDisabled()
  expect(api.put).not.toHaveBeenCalled()
})

test('an incomplete new row blocks saving until it is filled or removed', async () => {
  const user = userEvent.setup()
  const addButton = await renderCard('{}')
  await user.click(addButton)
  expect(screen.getByText('Select a channel type')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save Changes' })).toBeDisabled()

  await user.click(screen.getByRole('button', { name: 'Delete' }))
  expect(screen.getByText('No aliases configured')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
})

test('deleting the only row saves an empty object', async () => {
  const user = userEvent.setup()
  await renderCard('{"59":"openai"}')
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
  expect(api.put).toHaveBeenCalledWith('/api/option/', {
    key: ALIASES_KEY,
    value: '{}',
  })
})

test('saving without changes does not call the API', async () => {
  const user = userEvent.setup()
  await renderCard('{"59":"openai"}')
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(api.put).not.toHaveBeenCalled()
})
