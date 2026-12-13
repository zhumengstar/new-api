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
import { useQuery } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { formatLogQuota } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { getLogStats, getUserLogStats } from '../api'
import { DEFAULT_LOG_STATS } from '../constants'
import { buildApiParams, getDefaultTimeRange } from '../lib/utils'
import { useLogsViewScope, useUsageLogsContext } from './usage-logs-provider'

const route = getRouteApi('/_authenticated/usage-logs/$section')

function StatBadge(props: {
  label: string
  value: string | number
  accent: string
  cardClass?: string
  valueClass?: string
  title?: string
}) {
  return (
    <span
      title={props.title}
      className={cn(
        'inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border px-2.5 text-xs whitespace-nowrap shadow-2xs transition-colors',
        props.cardClass ?? 'border-border/60 bg-muted/25'
      )}
    >
      <span className={cn('size-1.5 shrink-0 rounded-full', props.accent)} />
      <span className='text-muted-foreground font-medium'>{props.label}</span>
      <span
        className={cn(
          'font-mono font-semibold tabular-nums',
          props.valueClass ?? 'text-foreground/90'
        )}
      >
        {props.value}
      </span>
    </span>
  )
}

export function CommonLogsStats() {
  const { t } = useTranslation()
  const { isAdminView: isAdmin } = useLogsViewScope()
  const searchParams = route.useSearch()
  const { sensitiveVisible, autoRefresh, refreshTrigger, logProfitSummary } =
    useUsageLogsContext()

  const { data: stats, isLoading } = useQuery({
    queryKey: ['usage-logs-stats', isAdmin, searchParams, refreshTrigger],
    queryFn: async () => {
      let effectiveSearchParams = searchParams
      const nowMs = Date.now()
      const endParam = searchParams.endTime ? Number(searchParams.endTime) : 0
      const isHistorical =
        !autoRefresh && endParam > 0 && endParam < nowMs - 4 * 3600 * 1000
      if (!isHistorical) {
        const defaultRange = getDefaultTimeRange()
        effectiveSearchParams = {
          ...searchParams,
          startTime: searchParams.startTime ?? defaultRange.start.getTime(),
          endTime: nowMs + 3600 * 1000,
        }
      }

      const params = buildApiParams({
        page: 1,
        pageSize: 1,
        searchParams: effectiveSearchParams,
        columnFilters: [],
        isAdmin,
      })

      const result = isAdmin
        ? requireServerSuccess(await getLogStats(params))
        : requireServerSuccess(await getUserLogStats(params))

      return result.success
        ? result.data || DEFAULT_LOG_STATS
        : DEFAULT_LOG_STATS
    },
    placeholderData: (previousData) => previousData,
  })

  const todayProfitSummary = (() => {
    if (!isAdmin) return null
    const totalIncome = (stats?.quota || 0) / 500_000
    const costQuota = stats?.cost_quota ?? 0
    const profitQuota = stats?.profit_quota ?? 0
    const sumCost = costQuota / 500_000
    const totalProfit = profitQuota / 500_000
    const marginPercent =
      totalIncome > 0
        ? (totalProfit / totalIncome) * 100
        : sumCost > 0
          ? -100
          : 0
    return {
      totalIncome,
      sumCost,
      costQuota,
      totalProfit,
      profitQuota,
      marginPercent,
      hasData: (stats?.quota || 0) > 0 || costQuota > 0,
    }
  })()

  if (isLoading) {
    return (
      <div className='flex items-center gap-2'>
        <Skeleton className='h-7 w-[150px] rounded-md' />
        <Skeleton className='h-7 w-[100px] rounded-md' />
        <Skeleton className='h-7 w-[120px] rounded-md' />
        {isAdmin && <Skeleton className='h-7 w-[130px] rounded-md' />}
      </div>
    )
  }

  return (
    <div className='flex flex-wrap items-center gap-1.5 max-sm:flex-nowrap max-sm:overflow-x-auto max-sm:pb-1'>
      <StatBadge
        label={t('Usage')}
        value={sensitiveVisible ? formatLogQuota(stats?.quota || 0) : '••••'}
        accent='bg-sky-500'
        cardClass='border-sky-500/20 bg-sky-500/[0.06]'
        valueClass='text-sky-700 dark:text-sky-300'
      />
      {isAdmin && todayProfitSummary && (
        <StatBadge
          label='总成本'
          value={
            sensitiveVisible
              ? todayProfitSummary.hasData
                ? formatLogQuota(todayProfitSummary.costQuota)
                : '$0'
              : '••••'
          }
          accent='bg-amber-500'
          cardClass='border-amber-500/20 bg-amber-500/[0.06]'
          valueClass='text-amber-700 dark:text-amber-300'
          title={`【当前筛选区间成本统计 (按日志费用渠道倍率/单价精确核算)】\n总流水: $${todayProfitSummary.totalIncome.toFixed(4)}\n外采总成本: $${todayProfitSummary.sumCost.toFixed(4)}\n净利润: $${todayProfitSummary.totalProfit.toFixed(4)} (${todayProfitSummary.marginPercent.toFixed(1)}%)`}
        />
      )}
      {isAdmin && todayProfitSummary && (
        <StatBadge
          label={t('Profit', '利润')}
          value={
            sensitiveVisible
              ? todayProfitSummary.hasData
                ? `${formatLogQuota(todayProfitSummary.profitQuota)} (${todayProfitSummary.marginPercent >= 0 ? '+' : ''}${todayProfitSummary.marginPercent.toFixed(1)}%)`
                : '$0'
              : '••••'
          }
          accent={
            todayProfitSummary.totalProfit >= 0
              ? 'bg-emerald-500'
              : 'bg-rose-500'
          }
          cardClass={
            todayProfitSummary.totalProfit >= 0
              ? 'border-emerald-500/25 bg-emerald-500/[0.08]'
              : 'border-rose-500/25 bg-rose-500/[0.08]'
          }
          valueClass={
            todayProfitSummary.totalProfit >= 0
              ? 'text-emerald-700 dark:text-emerald-300'
              : 'text-rose-700 dark:text-rose-300'
          }
          title={`【当前筛选区间利润统计 (按日志费用渠道倍率精确核算)】\n总流水: $${todayProfitSummary.totalIncome.toFixed(4)}\n外采成本: $${todayProfitSummary.sumCost.toFixed(4)}\n净利润: $${todayProfitSummary.totalProfit.toFixed(4)} (${todayProfitSummary.marginPercent.toFixed(1)}%)`}
        />
      )}
      <StatBadge
        label={t('RPM')}
        value={stats?.rpm || 0}
        accent='bg-rose-500'
        cardClass='border-rose-500/20 bg-rose-500/[0.06]'
        valueClass='text-rose-700 dark:text-rose-300'
      />
      <StatBadge
        label={t('TPM')}
        value={stats?.tpm || 0}
        accent='bg-indigo-500'
        cardClass='border-indigo-500/20 bg-indigo-500/[0.06]'
        valueClass='text-indigo-700 dark:text-indigo-300'
      />
      {isAdmin && (
        <StatBadge
          label={t('MPM')}
          value={
            sensitiveVisible
              ? formatLogQuota(stats?.mpm ?? 0)
              : '••••'
          }
          accent='bg-emerald-500'
          cardClass='border-emerald-500/20 bg-emerald-500/[0.06]'
          valueClass='text-emerald-700 dark:text-emerald-300'
          title={t('Current Minute Spend (MPM)') || '最近一分钟消耗金额 (MPM)'}
        />
      )}
      {isAdmin && (
        <StatBadge
          label='PPM'
          value={
            sensitiveVisible
              ? (() => {
                  if (!logProfitSummary || logProfitSummary.logCount === 0) {
                    return '$0'
                  }
                  if ((stats?.mpm ?? 0) === 0) {
                    return '$0'
                  }
                  // 1. 全局分钟流水金额 (USD)
                  const mpmUSD = (stats?.mpm ?? 0) / 500_000
                  // 2. 优先使用最近 60 秒日志的实际利润率，避免被同页更早时段的日志稀释
                  const hasRecentMinute =
                    logProfitSummary.recentMinuteCount > 0 &&
                    logProfitSummary.recentMinuteIncomeUSD > 0
                  const marginRatio = hasRecentMinute
                    ? logProfitSummary.recentMinuteProfitUSD /
                      logProfitSummary.recentMinuteIncomeUSD
                    : logProfitSummary.totalIncomeUSD > 0
                      ? logProfitSummary.totalProfitUSD /
                        logProfitSummary.totalIncomeUSD
                      : 0

                  // 3. 若当前页已覆盖最近 60 秒全部请求，直接使用精确累计净利润；否则按 60 秒利润率折算
                  const ppmUSD =
                    hasRecentMinute &&
                    (stats?.rpm ?? 0) <= logProfitSummary.recentMinuteCount
                      ? logProfitSummary.recentMinuteProfitUSD
                      : mpmUSD * marginRatio

                  const ppmQuota = Math.round(ppmUSD * 500_000)
                  const marginPercent = marginRatio * 100
                  const isPositive = marginPercent >= 0
                  const marginText = ` (${isPositive ? '+' : ''}${marginPercent.toFixed(1)}%)`
                  return `${formatLogQuota(ppmQuota)}${marginText}`
                })()
              : '••••'
          }
          accent={
            (logProfitSummary?.totalProfitUSD ?? 0) >= 0
              ? 'bg-teal-500'
              : 'bg-rose-500'
          }
          cardClass={
            (logProfitSummary?.totalProfitUSD ?? 0) >= 0
              ? 'border-teal-500/20 bg-teal-500/[0.06]'
              : 'border-rose-500/20 bg-rose-500/[0.06]'
          }
          valueClass={
            (logProfitSummary?.totalProfitUSD ?? 0) >= 0
              ? 'text-teal-700 dark:text-teal-300'
              : 'text-rose-700 dark:text-rose-300'
          }
          title={
            logProfitSummary && logProfitSummary.logCount > 0
              ? (() => {
                  const mpmUSD = (stats?.mpm ?? 0) / 500_000
                  const hasRecentMinute =
                    logProfitSummary.recentMinuteCount > 0 &&
                    logProfitSummary.recentMinuteIncomeUSD > 0
                  const marginRatio = hasRecentMinute
                    ? logProfitSummary.recentMinuteProfitUSD /
                      logProfitSummary.recentMinuteIncomeUSD
                    : logProfitSummary.totalIncomeUSD > 0
                      ? logProfitSummary.totalProfitUSD /
                        logProfitSummary.totalIncomeUSD
                      : 0
                  const ppmUSD =
                    mpmUSD === 0
                      ? 0
                      : hasRecentMinute &&
                          (stats?.rpm ?? 0) <= logProfitSummary.recentMinuteCount
                        ? logProfitSummary.recentMinuteProfitUSD
                        : mpmUSD * marginRatio
                  const marginPercent = marginRatio * 100
                  return `【分钟请求利润统计 (PPM/MPM 统一口径)】\n全网每分钟流水 (MPM): $${mpmUSD.toFixed(4)}\n全网每分钟净利 (PPM): $${ppmUSD.toFixed(4)}\n当前分钟利润率: ${marginPercent >= 0 ? '+' : ''}${marginPercent.toFixed(1)}%\n────────────────────\n近60秒样本 (${logProfitSummary.recentMinuteCount} 笔): 流水 $${logProfitSummary.recentMinuteIncomeUSD.toFixed(4)} / 净利 $${logProfitSummary.recentMinuteProfitUSD.toFixed(4)}\n当前页样本 (${logProfitSummary.logCount} 笔): 实付 $${logProfitSummary.totalIncomeUSD.toFixed(4)} / 外采 $${logProfitSummary.externalCostUSD.toFixed(4)} / 净利 $${logProfitSummary.totalProfitUSD.toFixed(4)}`
                })()
              : '最近一分钟利润 (PPM · 根据分钟请求与日志按量成本倍率/单价重新核算)'
          }
        />
      )}
    </div>
  )
}
