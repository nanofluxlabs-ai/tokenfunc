/*
tokenfunc 二开：个人资料里的「展示货币」偏好。
跟随站点 / USD / CNY，保存到账号随设备同步；模型广场的 USD / CNY 快捷切换写的也是这一项。
*/
import { Coins, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Combobox } from '@/components/ui/combobox'
import { TitledCard } from '@/components/ui/titled-card'
import {
  isDisplayCurrencyPreference,
  useDisplayCurrencyPreference,
} from '@/hooks/use-display-currency-preference'

const FOLLOW_SITE_OPTION = 'site'

type CurrencyPreferencesCardProps = {
  onProfileUpdate: () => void
}

export function CurrencyPreferencesCard(props: CurrencyPreferencesCardProps) {
  const { t } = useTranslation()
  const {
    preference,
    siteDisplayType,
    usdExchangeRate,
    cnyAvailable,
    saving,
    save,
  } = useDisplayCurrencyPreference()

  const options = [
    {
      value: FOLLOW_SITE_OPTION,
      label: t('Follow site setting ({{currency}})', {
        currency: siteDisplayType,
      }),
    },
    { value: 'USD', label: 'USD' },
    ...(cnyAvailable ? [{ value: 'CNY', label: 'CNY' }] : []),
  ]

  const handleChange = async (value: string | null) => {
    if (value == null) return
    const next = value === FOLLOW_SITE_OPTION ? '' : value
    if (!isDisplayCurrencyPreference(next)) return
    if (await save(next)) {
      props.onProfileUpdate()
      toast.success(t('Display currency preference saved'))
    }
  }

  return (
    <TitledCard
      title={t('Display Currency')}
      description={t(
        'Choose the currency used for balances, logs and model prices'
      )}
      icon={<Coins className='h-4 w-4' />}
      iconTone='chart-2'
      disableHoverEffect
    >
      <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4'>
        <div className='space-y-1'>
          <div className='text-sm font-medium'>{t('Display currency')}</div>
          <p className='text-muted-foreground line-clamp-2 text-xs sm:text-sm'>
            {t(
              'Applies across the site and syncs with your account. CNY is converted at the pegged rate 1 USD = {{rate}} CNY; billing itself stays in USD quota.',
              { rate: usdExchangeRate.toFixed(2) }
            )}
          </p>
        </div>
        <div className='flex items-center gap-2 sm:min-w-48'>
          <Combobox
            options={options}
            value={preference || FOLLOW_SITE_OPTION}
            onValueChange={handleChange}
            disabled={saving}
            className='w-full sm:w-48'
            placeholder={t('Select currency')}
          />
          {saving && (
            <Loader2 className='text-muted-foreground size-4 animate-spin' />
          )}
        </div>
      </div>
    </TitledCard>
  )
}
