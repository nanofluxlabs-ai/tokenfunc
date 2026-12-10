/*
tokenfunc 二开：模型广场的展示货币切换（USD / CNY）。
设备级偏好，写进 system-config store 并随之持久化到 localStorage，全站金额展示一起切换；
选回站点默认值时清掉覆盖，继续跟随站点设置。人民币按平台挂牌汇率折算。
*/
import { useTranslation } from 'react-i18next'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { getEffectiveDisplayType } from '@/lib/currency'
import {
  useSystemConfigStore,
  type ViewerDisplayType,
} from '@/stores/system-config-store'

function isViewerDisplayType(value: unknown): value is ViewerDisplayType {
  return value === 'USD' || value === 'CNY'
}

export function DisplayCurrencyToggle() {
  const { t } = useTranslation()
  const currency = useSystemConfigStore((state) => state.config.currency)
  const setViewerDisplayType = useSystemConfigStore(
    (state) => state.setViewerDisplayType
  )
  // 挂牌汇率没配（仍是占位的 1）时人民币折算没有意义，不给切换入口
  if (!(currency.usdExchangeRate > 1)) return null

  const effective = getEffectiveDisplayType(currency)
  const selected = isViewerDisplayType(effective) ? [effective] : []

  return (
    <div className='flex items-center gap-2'>
      <ToggleGroup
        value={selected}
        onValueChange={(values) => {
          const next = values[0]
          if (!isViewerDisplayType(next)) return
          setViewerDisplayType(
            next === currency.quotaDisplayType ? undefined : next
          )
        }}
        variant='outline'
        size='sm'
        aria-label={t('Display currency')}
      >
        <ToggleGroupItem value='USD'>USD</ToggleGroupItem>
        <ToggleGroupItem value='CNY'>CNY</ToggleGroupItem>
      </ToggleGroup>
      <span className='text-muted-foreground hidden text-xs tabular-nums sm:inline'>
        {t('1 USD = {{rate}} CNY', {
          rate: currency.usdExchangeRate.toFixed(2),
        })}
      </span>
    </div>
  )
}
