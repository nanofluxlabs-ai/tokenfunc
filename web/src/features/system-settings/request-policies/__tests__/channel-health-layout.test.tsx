/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { ChannelHealthSection } from '../channel-health-section'
import { defaultRequestPolicySettings } from '../defaults'

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
})

function show() {
  render(
    <QueryClientProvider client={client}>
      <ChannelHealthSection defaultValues={defaultRequestPolicySettings} />
    </QueryClientProvider>
  )
}

function formItemOf(control: HTMLElement) {
  return control.closest('[data-slot=form-item]')
}

describe('channel health layout', () => {
  it('nests only the test mode and interval under the scheduled channel tests switch', () => {
    show()
    const options = screen.getByRole('group', {
      name: 'Scheduled test options',
    })
    expect(within(options).getByRole('combobox')).toBeVisible()
    expect(
      within(options).getByRole('spinbutton', {
        name: 'Test interval (minutes)',
      })
    ).toBeVisible()
    expect(
      within(options).queryByRole('spinbutton', {
        name: 'Channel test concurrency',
      })
    ).not.toBeInTheDocument()
    expect(within(options).queryByRole('switch')).not.toBeInTheDocument()
  })

  it('nests interval and thresholds under the API probe switch and inference thresholds under their own group', () => {
    show()
    for (const [groupName, labels] of [
      [
        'API probe options',
        [
          'API probe interval (seconds)',
          'API failures before an inference check',
          'API successes before resuming',
        ],
      ],
      [
        'Inference health options',
        [
          'Inference failures before pausing',
          'Inference successes before resuming',
        ],
      ],
      [
        'Per-model pausing options',
        [
          'Model failures before pausing',
          'Model reprobes per channel per round',
          'Failed models before pausing the channel',
          'Escalation window (seconds)',
        ],
      ],
    ] as const) {
      const options = screen.getByRole('group', { name: groupName })
      for (const label of labels) {
        expect(
          within(options).getByRole('spinbutton', { name: label })
        ).toBeVisible()
      }
      expect(within(options).queryByRole('switch')).not.toBeInTheDocument()
    }
  })

  it('marks every switch row as full width so it never shares a grid row with an input', () => {
    show()
    for (const name of [
      'Scheduled channel tests',
      'Re-enable on success',
      'Disable on failure',
      'API probes',
      'Per-model pausing',
    ]) {
      expect(formItemOf(screen.getByRole('switch', { name }))).toHaveAttribute(
        'data-settings-form-span',
        'full'
      )
    }
  })

  it('has no separate inference probe switch or interval because scheduled channel tests cover external channels', () => {
    show()
    expect(
      screen.queryByRole('switch', { name: 'Inference probes' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('spinbutton', {
        name: 'Inference probe interval (seconds)',
      })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Scheduled channel tests are off, so external channels are judged by live traffic only.'
      )
    ).toBeVisible()
  })

  it('lays out the auto-disable switch, inputs and keyword list in one shared grid', () => {
    show()
    const grid = formItemOf(
      screen.getByRole('switch', { name: 'Disable on failure' })
    )?.parentElement
    expect(grid).toHaveAttribute('data-settings-form-span', 'full')
    for (const control of [
      screen.getByRole('spinbutton', {
        name: 'Health check timeout threshold (seconds)',
      }),
      screen.getByRole('textbox', { name: 'Auto-disable status codes' }),
      screen.getByRole('textbox', { name: 'Failure keywords' }),
    ]) {
      expect(formItemOf(control)?.parentElement).toBe(grid)
    }
  })
})
