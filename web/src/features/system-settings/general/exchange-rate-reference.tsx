/*
tokenfunc 二开：挂牌汇率的参考行情。
拉取市场汇率给管理员看市场价与建议挂牌价，点「应用」只回填到输入框，保存仍走原表单与审计。
*/
import { useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getExchangeRateReference } from '../api'
import type { ExchangeRateReference } from '../types'

type ExchangeRateReferenceProps = {
  onApply: (rate: number) => void
}

export function ExchangeRateReferencePanel(props: ExchangeRateReferenceProps) {
  const { t } = useTranslation()
  const reference = useMutation({
    mutationFn: async () =>
      requireServerSuccess(await getExchangeRateReference()).data,
    onError: (error: Error) => {
      handleServerError(error, t('Failed to fetch the reference exchange rate'))
    },
  })
  const result: ExchangeRateReference | undefined = reference.data

  return (
    <div className='space-y-2'>
      <Button
        type='button'
        variant='outline'
        size='sm'
        disabled={reference.isPending}
        onClick={() => reference.mutate()}
      >
        {reference.isPending
          ? t('Fetching reference rate...')
          : t('Fetch reference rate')}
      </Button>
      {result && (
        <div
          className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-sm'
          data-testid='exchange-rate-reference-result'
        >
          <span>
            {t('Market rate {{rate}} ({{source}}, {{date}})', {
              rate: result.market_rate.toFixed(4),
              source: result.source,
              date: result.date,
            })}
          </span>
          <span className='text-foreground font-medium'>
            {t('Suggested pegged rate {{rate}}', {
              rate: result.suggested_rate.toFixed(2),
            })}
          </span>
          <Button
            type='button'
            variant='link'
            size='sm'
            className='h-auto p-0'
            onClick={() => props.onApply(result.suggested_rate)}
          >
            {t('Apply suggested rate')}
          </Button>
        </div>
      )}
    </div>
  )
}
