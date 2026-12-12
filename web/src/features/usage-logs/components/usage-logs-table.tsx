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
import type { ColumnDef } from '@tanstack/react-table'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePage,
  DataTableRow,
  useDataTable,
} from '@/components/data-table'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { TooltipProvider } from '@/components/ui/tooltip'

import {
  DEFAULT_LOGS_DATA,
  LOG_TYPE_ALL_VALUE,
  LOG_TYPE_ENUM,
} from '../constants'
import { useColumnsByCategory } from '../lib/columns'
import { parseLogOther } from '../lib/format'
import { fetchLogsByCategory, getDefaultTimeRange } from '../lib/utils'
import type { LogCategory } from '../types'
import { CommonLogsFilterBar } from './common-logs-filter-bar'
import { TaskLogsFilterBar } from './task-logs-filter-bar'
import { UsageLogsMobileList } from './usage-logs-mobile-card'
import {
  useLogsViewScope,
  useUsageLogsContext,
  type LogsViewAccess,
} from './usage-logs-provider'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { getChannelSources } from '@/features/exclusive-channels/api'
import {
  buildChannelSourceLookup,
  resolveLogChannelCost,
} from '../lib/channel-cost'
import { computeOriginalCostResult } from '../lib/original-cost'
import type { UsageLog } from '../data/schema'

const route = getRouteApi('/_authenticated/usage-logs/$section')

const logTypeRowTint: Record<number, string> = {
  [LOG_TYPE_ENUM.ERROR]: 'bg-rose-50/40 dark:bg-rose-950/20',
  [LOG_TYPE_ENUM.REFUND]: 'bg-blue-50/30 dark:bg-blue-950/15',
}

// Warning tint for logs where a quota conversion saturated (admin-only marker).
// Takes precedence over the per-type tint since it flags a billing anomaly.
const quotaSaturationRowTint = 'bg-amber-50/60 dark:bg-amber-950/25'

function getColumnVisibilityStorageKey(
  logCategory: LogCategory,
  viewAccess: LogsViewAccess
): string {
  return `usage-logs:${logCategory}:${viewAccess}:column-visibility`
}

function deserializeLogTypeFilter(value: unknown): unknown[] {
  let values: unknown[] = []
  if (Array.isArray(value)) {
    values = value
  } else if (value) {
    values = [value]
  }
  return values.filter((item) => String(item) !== LOG_TYPE_ALL_VALUE)
}

interface UsageLogsTableProps {
  logCategory: LogCategory
}

export function UsageLogsTable({ logCategory }: UsageLogsTableProps) {
  const { t } = useTranslation()
  const {
    isAdminView: isAdmin,
    isRootView: isRoot,
    viewAccess,
  } = useLogsViewScope()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const searchParams = route.useSearch()

  const {
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: route.useSearch(),
    navigate: route.useNavigate(),
    pagination: { defaultPage: 1, defaultPageSize: isMobile ? 20 : 100 },
    globalFilter: { enabled: false },
    columnFilters: [
      {
        columnId: 'created_at',
        searchKey: 'type',
        type: 'array' as const,
        deserialize: deserializeLogTypeFilter,
      },
      { columnId: 'model_name', searchKey: 'model', type: 'string' as const },
      { columnId: 'token_name', searchKey: 'token', type: 'string' as const },
      { columnId: 'group', searchKey: 'group', type: 'string' as const },
      ...(isAdmin
        ? [
            {
              columnId: 'channel',
              searchKey: 'channel',
              type: 'string' as const,
            },
            {
              columnId: 'username',
              searchKey: 'username',
              type: 'string' as const,
            },
          ]
        : []),
    ],
  })

  const {
    autoRefresh,
    refreshTrigger,
    setLogProfitSummary,
    showErrorLogs,
  } = useUsageLogsContext()

  const { models: pricingModels } = usePricingData()
  const { data: upstreamSourcesList } = useQuery({
    queryKey: ['channel-sources-list', 'brief'],
    queryFn: async () => {
      try {
        const res = await getChannelSources(true)
        return res || []
      } catch {
        return []
      }
    },
    enabled: isAdmin,
    staleTime: 60_000,
  })
  const channelSourceLookup = useMemo(
    () => buildChannelSourceLookup(upstreamSourcesList),
    [upstreamSourcesList]
  )

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      'logs',
      logCategory,
      viewAccess,
      pagination.pageIndex + 1,
      pagination.pageSize,
      columnFilters,
      searchParams,
      refreshTrigger,
      showErrorLogs,
      t,
    ],
    queryFn: async () => {
      let effectiveSearchParams = searchParams
      if (pagination.pageIndex === 0) {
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
      }

      const result = await fetchLogsByCategory({
        logCategory,
        isAdmin,
        page: pagination.pageIndex + 1,
        pageSize: pagination.pageSize,
        searchParams: effectiveSearchParams,
        columnFilters,
        excludeError: isAdmin && !showErrorLogs,
      })

      if (!result?.success) {
        throw createServerError(result, t('Failed to load logs'))
      }

      return result.data || DEFAULT_LOGS_DATA
    },
    placeholderData: (previousData, previousQuery) => {
      if (
        previousQuery?.queryKey[1] === logCategory &&
        previousQuery.queryKey[2] === viewAccess
      ) {
        return previousData
      }
      return undefined
    },
  })

  const logs = data?.items || []
  const columns = useColumnsByCategory(logCategory, isAdmin, isRoot)
  const isLoadingData = isLoading || (isFetching && !data)

  // 实时根据当前日志计算收入、成本与利润（自建渠道不计外采成本）
  useEffect(() => {
    if (!isAdmin || logCategory !== 'common' || !logs || logs.length === 0) {
      setLogProfitSummary(null)
      return
    }

    let totalIncomeUSD = 0
    let totalCostUSD = 0
    let selfIncomeUSD = 0
    let externalCostUSD = 0
    let count = 0

    let recentMinuteIncomeUSD = 0
    let recentMinuteCostUSD = 0
    let recentMinuteCount = 0

    const nowSec = Math.floor(Date.now() / 1000)
    let minTimestamp = Number.MAX_SAFE_INTEGER
    let maxTimestamp = 0

    for (const rawLog of logs) {
      const log = rawLog as UsageLog
      if (log.type !== 2) continue
      const incomeUSD = (log.quota || 0) / 500_000
      totalIncomeUSD += incomeUSD
      count++

      if (log.created_at) {
        if (log.created_at < minTimestamp) minTimestamp = log.created_at
        if (log.created_at > maxTimestamp) maxTimestamp = log.created_at
      }

      const other = parseLogOther(log.other)
      const costResult = computeOriginalCostResult(log, other, pricingModels)
      const costInfo = resolveLogChannelCost(
        log,
        other,
        costResult.originalQuota,
        channelSourceLookup
      )

      let c = 0
      if (costInfo?.mode === 'self') {
        selfIncomeUSD += incomeUSD
        // 自建渠道无需扣除外采成本
      } else {
        c = costInfo?.estimatedCostUSD ?? 0
        externalCostUSD += c
        totalCostUSD += c
      }

      // 如果属于最近 60 秒内的调用
      if (log.created_at && log.created_at >= nowSec - 60) {
        recentMinuteIncomeUSD += incomeUSD
        recentMinuteCostUSD += c
        recentMinuteCount++
      }
    }

    const totalProfitUSD = totalIncomeUSD - totalCostUSD
    const profitMargin =
      totalIncomeUSD > 0 ? (totalProfitUSD / totalIncomeUSD) * 100 : 0

    const recentMinuteProfitUSD = recentMinuteIncomeUSD - recentMinuteCostUSD
    const timeSpanSeconds =
      maxTimestamp >= minTimestamp && minTimestamp !== Number.MAX_SAFE_INTEGER
        ? maxTimestamp - minTimestamp
        : 0
    const timeSpanMinutes = Math.max(1, Math.round(timeSpanSeconds / 60))

    // 真正根据当前日志逐笔重新计算出来的 PPM (USD)
    // 优先取最近一分钟内日志的实际净利润；若当前不是实时/跨越了历史区间，则取样本时间跨度的平均 PPM
    const logPpmUSD =
      recentMinuteCount > 0
        ? recentMinuteProfitUSD
        : totalProfitUSD / timeSpanMinutes

    setLogProfitSummary({
      totalIncomeUSD,
      totalCostUSD,
      totalProfitUSD,
      selfIncomeUSD,
      externalCostUSD,
      profitMargin,
      logCount: count,
      recentMinuteProfitUSD,
      recentMinuteIncomeUSD,
      recentMinuteCount,
      logPpmUSD,
      timeSpanMinutes,
    })
  }, [
    logs,
    pricingModels,
    channelSourceLookup,
    isAdmin,
    logCategory,
    setLogProfitSummary,
  ])

  const { table } = useDataTable({
    data: logs as Record<string, unknown>[],
    columns: columns as ColumnDef<Record<string, unknown>>[],
    columnFilters,
    columnVisibilityStorageKey: getColumnVisibilityStorageKey(
      logCategory,
      viewAccess
    ),
    pagination,
    enableRowSelection: false,
    onPaginationChange,
    onColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total || 0,
    ensurePageInRange,
  })

  const isCommon = logCategory === 'common'

  return (
    <TooltipProvider delayDuration={200}>
      <DataTablePage
        table={table}
        compactPagination={isMobile && isCommon}
        columns={columns as ColumnDef<Record<string, unknown>>[]}
        isLoading={isLoadingData}
        isFetching={isFetching}
        emptyTitle={t('No Logs Found')}
        emptyDescription={t(
          'No usage logs available. Logs will appear here once API calls are made.'
        )}
        skeletonKeyPrefix='usage-log-skeleton'
        applyHeaderSize
        tableClassName={cn(
          '[&_[data-slot=table]]:text-[13px] [&_[data-slot=table]_td]:text-[13px] [&_[data-slot=table]_td_*]:text-[13px] [&_[data-slot=table]_th]:text-[13px] [&_[data-slot=table]_th_*]:text-[13px]'
        )}
        mobile={
          <UsageLogsMobileList
            table={table}
            isLoading={isLoadingData}
            logCategory={logCategory}
          />
        }
        toolbar={
          isCommon ? (
            <CommonLogsFilterBar table={table} />
          ) : (
            <TaskLogsFilterBar table={table} logCategory={logCategory} />
          )
        }
        renderRow={(row) => {
          const logType = (row.original as Record<string, unknown>).type as
            | number
            | undefined
          let tintClass =
            isCommon && logType != null ? (logTypeRowTint[logType] ?? '') : ''
          if (isCommon && isAdmin) {
            const other = parseLogOther(
              ((row.original as Record<string, unknown>).other as string) ?? ''
            )
            if (other?.admin_info?.quota_saturation) {
              tintClass = quotaSaturationRowTint
            }
          }

          return (
            <DataTableRow
              key={row.id}
              row={row}
              className={cn('transition-colors', tintClass)}
              getColumnClassName={() => (isCommon ? 'py-2' : 'py-3.5')}
            />
          )
        }}
      />
    </TooltipProvider>
  )
}
