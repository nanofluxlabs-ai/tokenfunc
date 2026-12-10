/*
tokenfunc 二开：模型广场的展示货币快捷切换（USD / CNY）。
与个人资料「展示货币」偏好是同一份设置：登录用户切换即保存到账号并全站生效，游客只在本机生效。
选中项高亮，悬停显示挂牌汇率换算。
*/
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useDisplayCurrencyPreference } from '@/hooks/use-display-currency-preference'
import type { ViewerDisplayType } from '@/stores/system-config-store'

const SEGMENTS: ViewerDisplayType[] = ['USD', 'CNY']

export function DisplayCurrencyToggle() {
  const { t } = useTranslation()
  const { effective, cnyAvailable, usdExchangeRate, saving, save } =
    useDisplayCurrencyPreference()
  if (!cnyAvailable) return null

  const rateText = t('1 USD = {{rate}} CNY (pegged rate)', {
    rate: usdExchangeRate.toFixed(2),
  })

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <div
            role='group'
            aria-label={t('Display currency')}
            className='bg-muted/60 inline-flex h-8 items-center rounded-lg border p-0.5'
          />
        }
      >
        {SEGMENTS.map((segment) => {
          const isActive = effective === segment
          return (
            <Button
              key={segment}
              type='button'
              variant={isActive ? 'default' : 'ghost'}
              size='sm'
              aria-pressed={isActive}
              disabled={saving}
              onClick={() => void save(segment)}
              className='h-full px-2.5 text-xs font-semibold'
            >
              {segment}
            </Button>
          )
        })}
      </TooltipTrigger>
      <TooltipContent side='bottom' className='text-xs'>
        {rateText}
      </TooltipContent>
    </Tooltip>
  )
}
