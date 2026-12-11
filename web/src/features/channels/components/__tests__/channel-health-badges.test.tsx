import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'

import { channelSchema, type Channel } from '../../types'
import { ChannelHealthBadges } from '../channel-health-badges'

function channel(overrides: Record<string, unknown> = {}): Channel {
  return channelSchema.parse({
    id: 1,
    type: 1,
    key: '',
    name: 'relay',
    status: 1,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    ...overrides,
  })
}

afterEach(() => {
  cleanup()
})

describe('ChannelHealthBadges', () => {
  it('renders nothing for a channel that is not external', () => {
    const { container } = render(
      <ChannelHealthBadges
        channel={channel({
          is_external: false,
          health_state: { channel_id: 1, api_health: 'failed' },
        })}
      />
    )
    expect(container).toBeEmptyDOMElement()
  })

  it('shows only the external badge when the channel was never probed', () => {
    render(<ChannelHealthBadges channel={channel({ is_external: true })} />)
    expect(screen.getByText('External')).toBeInTheDocument()
    expect(screen.queryByText(/API/)).toBeNull()
    expect(screen.queryByText(/Inference/)).toBeNull()
  })

  it('marks a failed api dimension with a down arrow and keeps unknown inference hidden', () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          health_state: {
            channel_id: 1,
            api_health: 'failed',
            inference_health: 'unknown',
            api_fail_count: 3,
          },
        })}
      />
    )
    expect(screen.getByText('API ↓')).toBeInTheDocument()
    expect(screen.getByLabelText('API unavailable')).toBeInTheDocument()
    expect(screen.queryByText(/Inference/)).toBeNull()
  })

  it('shows both dimensions as up arrows when healthy', () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          health_state: {
            channel_id: 1,
            api_health: 'ok',
            inference_health: 'ok',
          },
        })}
      />
    )
    expect(screen.getByText('API ↑')).toBeInTheDocument()
    expect(screen.getByText('Inference ↑')).toBeInTheDocument()
    expect(screen.getByLabelText('Inference available')).toBeInTheDocument()
  })

  it('colours only the health dimensions, keeping the external tag neutral', () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          health_state: {
            channel_id: 1,
            api_health: 'ok',
            inference_health: 'failed',
          },
        })}
      />
    )
    const badgeOf = (text: string) =>
      screen.getByText(text).closest('[data-slot=status-badge]')
    expect(badgeOf('External')).toHaveClass('text-muted-foreground')
    expect(badgeOf('API ↑')).toHaveClass('text-success')
    expect(badgeOf('Inference ↓')).toHaveClass('text-destructive')
  })

  it('shows a paused-models badge counting only failed models', () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          model_health_states: [
            {
              channel_id: 1,
              model: 'o3',
              inference_health: 'failed',
              inference_fail_count: 2,
            },
            {
              channel_id: 1,
              model: 'gpt-4o',
              inference_health: 'failed',
              inference_fail_count: 2,
            },
            {
              channel_id: 1,
              model: 'gpt-4o-mini',
              inference_health: 'ok',
              inference_fail_count: 1,
            },
          ],
        })}
      />
    )
    expect(screen.getByText('2 models paused')).toBeInTheDocument()
  })

  it('shows no paused-models badge when no model is failed', () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          model_health_states: [
            {
              channel_id: 1,
              model: 'o3',
              inference_health: 'ok',
              inference_fail_count: 1,
            },
          ],
        })}
      />
    )
    expect(screen.queryByText(/models paused/)).not.toBeInTheDocument()
  })

  it('tells the admin to fix the model list when the upstream does not provide a paused model', async () => {
    render(
      <ChannelHealthBadges
        channel={channel({
          is_external: true,
          model_health_states: [
            {
              channel_id: 1,
              model: 'gpt-4o',
              inference_health: 'failed',
              inference_fail_count: 1,
              fail_reason: 'model_missing',
            },
          ],
        })}
      />
    )
    await userEvent.hover(screen.getByText('1 models paused'))
    expect(
      await screen.findByText(
        'The upstream does not provide this model. Remove it from the channel model list or check the upstream group.'
      )
    ).toBeInTheDocument()
  })
})
