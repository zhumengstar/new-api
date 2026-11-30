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
import {
  AlertTriangle,
  BadgeDollarSign,
  Coins,
  Globe,
  RefreshCw,
  TrendingUp,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import type {
  ChannelTodayIncomeResponse,
  EnrichedChannel,
  UpstreamSourceDTO,
} from '../types'

interface ExclusiveSummaryCardsProps {
  channels: EnrichedChannel[]
  sources?: UpstreamSourceDTO[]
  todayIncomeData?: ChannelTodayIncomeResponse | null
  isRefreshingIncome?: boolean
  onRefreshIncome?: () => void
  totalSourcesCount?: number
  wechatConfiguredCount?: number
}

function formatQuota(quota: number) {
  if (!quota || quota <= 0) return '0'
  if (quota >= 1000000000) return `${(quota / 1000000000).toFixed(2)}B`
  if (quota >= 1000000) return `${(quota / 1000000).toFixed(2)}M`
  if (quota >= 1000) return `${(quota / 1000).toFixed(1)}k`
  return `${quota}`
}

export function ExclusiveSummaryCards({
  sources = [],
  todayIncomeData,
  isRefreshingIncome = false,
  onRefreshIncome,
  totalSourcesCount,
  wechatConfiguredCount,
}: ExclusiveSummaryCardsProps) {
  const { t } = useTranslation()

  const sourceList = Array.isArray(sources) ? sources : []
  const sumSourceIncome = sourceList.reduce(
    (acc, s) => acc + (s.today_income || 0),
    0
  )
  const sumSourceCost = sourceList.reduce(
    (acc, s) => acc + (s.today_estimated_cost || 0),
    0
  )
  const totalIncome =
    todayIncomeData?.total_income && todayIncomeData.total_income > 0
      ? todayIncomeData.total_income
      : sumSourceIncome
  const totalQuota = todayIncomeData?.total_quota || 0
  const totalProfit = totalIncome - sumSourceCost
  const grossMargin =
    totalIncome > 0 ? Math.round((totalProfit / totalIncome) * 1000) / 10 : 0

  const lowBalanceCount = sourceList.filter((s) => {
    const key = (s.display_base_url || '').toLowerCase()
    if (
      s.upstream_platform === 'internal' ||
      s.upstream_platform === 'official' ||
      key.includes('147.124.216.251') ||
      key.includes('127.0.0.1') ||
      key.includes('googleapis.com')
    ) {
      return false
    }
    return (
      typeof s.upstream_balance === 'number' &&
      Number.isFinite(s.upstream_balance) &&
      s.upstream_balance < 20
    )
  }).length

  return (
    <div className='flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-card/60 px-3.5 py-2 text-xs shadow-2xs'>
      <div className='flex flex-wrap items-center gap-4 sm:gap-6'>
        {/* 1. 今日全量总收入 */}
        <div className='flex items-center gap-2'>
          <div className='flex size-6 shrink-0 items-center justify-center rounded-md bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'>
            <BadgeDollarSign className='size-3.5' />
          </div>
          <div className='flex items-baseline gap-1.5'>
            <span className='text-xs text-muted-foreground font-medium'>
              {t('Today Revenue', '今日总收入')}:
            </span>
            <span className='font-mono font-black text-emerald-600 dark:text-emerald-400 text-sm'>
              ${totalIncome.toFixed(2)}
            </span>
            <span className='text-[11px] text-muted-foreground font-mono'>
              (≈¥{(totalIncome * 7.3).toFixed(0)}
              {totalQuota > 0 ? ` · ${formatQuota(totalQuota)}` : ''})
            </span>
            {onRefreshIncome && (
              <Button
                variant='ghost'
                size='icon'
                onClick={onRefreshIncome}
                disabled={isRefreshingIncome}
                className='size-4 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/10'
                title={t('Refresh today revenue', '强制刷新今日收入缓存')}
              >
                <RefreshCw
                  className={`size-2.5 ${isRefreshingIncome ? 'animate-spin' : ''}`}
                />
              </Button>
            )}
          </div>
        </div>

        <div className='h-3.5 w-px bg-border hidden sm:block' />

        {/* 2. 今日预计总成本 & 净毛利 */}
        <div className='flex items-center gap-2'>
          <div className='flex size-6 shrink-0 items-center justify-center rounded-md bg-indigo-500/10 text-indigo-600 dark:text-indigo-400'>
            <Coins className='size-3.5' />
          </div>
          <div className='flex items-baseline gap-1.5'>
            <span className='text-xs text-muted-foreground font-medium'>
              预计成本:
            </span>
            <span className='font-mono font-bold text-indigo-600 dark:text-indigo-400 text-sm'>
              ~${sumSourceCost.toFixed(2)}
            </span>
            <span
              className={cn(
                'inline-flex items-center gap-0.5 rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold',
                totalProfit >= 0
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                  : 'border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300'
              )}
            >
              <TrendingUp className='size-2.5' />
              {totalProfit >= 0
                ? `毛利 +$${totalProfit.toFixed(2)} (${grossMargin}%)`
                : `倒挂 -$${Math.abs(totalProfit).toFixed(2)}`}
            </span>
          </div>
        </div>

        <div className='h-3.5 w-px bg-border hidden sm:block' />

        {/* 3. 供应商来源与余额告警 */}
        <div className='flex items-center gap-2'>
          <div className='flex size-6 shrink-0 items-center justify-center rounded-md bg-blue-500/10 text-blue-600 dark:text-blue-400'>
            <Globe className='size-3.5' />
          </div>
          <div className='flex items-baseline gap-1.5'>
            <span className='text-xs text-muted-foreground font-medium'>
              {t('Upstream Sources', '来源站点')}:
            </span>
            <span className='font-mono font-bold text-foreground'>
              {typeof totalSourcesCount === 'number'
                ? totalSourcesCount
                : sourceList.length}
            </span>
            <span className='text-muted-foreground text-[11px]'>个</span>
            <span className='text-[10px] text-emerald-700 dark:text-emerald-300 bg-emerald-50 dark:bg-emerald-950/40 border border-emerald-200 dark:border-emerald-800/50 px-1 rounded ml-0.5'>
              {typeof wechatConfiguredCount === 'number'
                ? wechatConfiguredCount
                : 0}{' '}
              已标微信
            </span>
            {lowBalanceCount > 0 && (
              <span className='inline-flex items-center gap-0.5 text-[10px] font-semibold text-rose-700 dark:text-rose-300 bg-rose-500/10 border border-rose-500/30 px-1.5 rounded'>
                <AlertTriangle className='size-2.5 text-rose-500' />
                {lowBalanceCount} 余额不足
              </span>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
