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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { ChannelTraceOverrideField } from '../channel-trace-override-field'

afterEach(() => cleanup())

it('choosing a summary mode writes it and keeps the header list', async () => {
  const onChange = vi.fn()
  render(
    <ChannelTraceOverrideField
      value='{"upstream_request_id_headers":["Cf-Ray"]}'
      onChange={onChange}
    />
  )
  await userEvent.selectOptions(
    screen.getByRole('combobox', { name: 'Request structure summary' }),
    'all'
  )
  expect(onChange).toHaveBeenLastCalledWith(
    '{"upstream_request_id_headers":["Cf-Ray"],"summary_mode":"all"}'
  )
})

it('going back to inherit with no headers clears the override', async () => {
  const onChange = vi.fn()
  render(
    <ChannelTraceOverrideField
      value='{"summary_mode":"off"}'
      onChange={onChange}
    />
  )
  await userEvent.selectOptions(
    screen.getByRole('combobox', { name: 'Request structure summary' }),
    ''
  )
  expect(onChange).toHaveBeenLastCalledWith('')
})

it('invalid JSON offers a reset instead of editing', async () => {
  const onChange = vi.fn()
  render(<ChannelTraceOverrideField value='{bad' onChange={onChange} />)
  await userEvent.click(
    screen.getByRole('button', { name: 'Reset to inherit' })
  )
  expect(onChange).toHaveBeenCalledWith('')
})
