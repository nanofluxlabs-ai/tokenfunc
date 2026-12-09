import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider } from '../channels-provider'

function ColumnCell(props: { channel: Channel; columnId: string }) {
  const table = useReactTable({
    data: [props.channel],
    columns: useChannelsColumns({ enableSelection: false }),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0]?.getAllCells()
    .find((item) => item.column.id === props.columnId)
  return cell ? flexRender(cell.column.columnDef.cell, cell.getContext()) : null
}

afterEach(() => {
  cleanup()
})

const channel = channelSchema.parse({
  id: 1,
  type: 1,
  key: 'test-key',
  name: 'Channel',
  status: 1,
  created_time: 1,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
  tag: 'gptpaid',
  models: 'gpt-6-sol,claude-sonnet-5',
})

const HASHED_OR_SEMANTIC = /text-(chart-\d|success|warning|destructive|info)\b/

test.each([
  { columnId: 'tag', texts: ['gptpaid'] },
  { columnId: 'models', texts: ['gpt-6-sol', 'claude-sonnet-5'] },
])(
  'the $columnId column renders attribute badges in the neutral colour',
  (item) => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <ColumnCell channel={channel} columnId={item.columnId} />
        </ChannelsProvider>
      </QueryClientProvider>
    )
    for (const text of item.texts) {
      const badge = screen.getByText(text).closest('[data-slot=status-badge]')
      expect(badge).toHaveClass('text-muted-foreground')
      expect(badge?.className).not.toMatch(HASHED_OR_SEMANTIC)
    }
  }
)
