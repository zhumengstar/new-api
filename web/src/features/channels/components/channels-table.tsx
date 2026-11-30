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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import type {
  ColumnFiltersState,
  OnChangeFn,
  SortingState,
  Row,
} from '@tanstack/react-table'
import { Eye, EyeOff, Power, PowerOff, ScanLine } from 'lucide-react'
import { useState, useMemo, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDebouncedColumnFilter,
  useDataTable,
} from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { usePricingData } from '@/features/pricing/hooks'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  detectAllChannelTypes,
  getChannelGroups,
  getChannels,
  searchChannels,
  updateChannelGroupAdaptiveEnabled,
  updateChannelGroupPriorityOrder,
} from '../api'
import {
  DEFAULT_PAGE_SIZE,
  CHANNEL_STATUS,
  CHANNEL_STATUS_OPTIONS,
  CHANNEL_TYPE_OPTIONS,
  MODEL_FAMILY_ORDER,
} from '../constants'
import {
  channelsQueryKeys,
  aggregateChannelsByTag,
  getChannelTableRowId,
  isTagAggregateRow,
  getChannelTypeLabel,
  sortGroupsByQuotaAndRatio,
  sortGroupsByRatio,
} from '../lib'
import type { Channel, ChannelSortBy } from '../types'
import { ChannelCard } from './channel-card'
import { ChannelTypeLogo } from './channel-type-badge'
import { useChannelsColumns } from './channels-columns'
import { useChannels } from './channels-provider'
import { DataTableBulkActions } from './data-table-bulk-actions'

const route = getRouteApi('/_authenticated/channels/')
const CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY = 'channels:column-visibility'
// v2 places the independently managed site type column next to the channel
// name. The versioned key migrates users who still have the pre-site-type
// column order persisted in localStorage.
const CHANNELS_COLUMN_ORDER_STORAGE_KEY = 'channels:column-order:v2'
const CHANNELS_COLUMN_SIZING_STORAGE_KEY = 'channels:column-sizing'
const CHANNELS_VIEW_MODE_STORAGE_KEY = 'channels:view-mode'
const CHANNELS_STATUS_FILTER_STORAGE_KEY = 'channel-status-filter'
const CHANNELS_TYPE_FILTER_STORAGE_KEY = 'channel-type-filter'
const CHANNELS_GROUP_FILTER_STORAGE_KEY = 'channel-group-filter'
const CHANNELS_GROUP_ORDER_STORAGE_KEY = 'channel-group-order:v2'
const CHANNELS_MODEL_FAMILY_FILTER_STORAGE_KEY = 'channel-model-family-filter'
const CHANNELS_MODEL_TYPE_FILTER_STORAGE_KEY = 'channel-model-type-filter'
const CHANNELS_BILLING_TYPE_FILTER_STORAGE_KEY = 'channel-billing-type-filter'
const CHANNELS_EXCLUSIVE_FILTER_STORAGE_KEY = 'channel-exclusive-filter'

function getStoredChannelArrayFilter(key: string): string[] | undefined {
  try {
    const stored = localStorage.getItem(key)
    if (stored === null) return undefined

    const parsed: unknown = JSON.parse(stored)
    return Array.isArray(parsed)
      ? parsed.filter((value): value is string => typeof value === 'string')
      : []
  } catch {
    return []
  }
}

function setStoredChannelArrayFilter(key: string, value: string[]) {
  try {
    if (value.length === 0) {
      localStorage.removeItem(key)
      return
    }
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Ignore storage failures, such as private browsing restrictions.
  }
}

function clearStoredChannelFilter(key: string) {
  try {
    localStorage.removeItem(key)
  } catch {
    // Ignore storage failures, such as private browsing restrictions.
  }
}

const CHANNEL_SORTABLE_COLUMNS = new Set<ChannelSortBy>([
  'id',
  'name',
  'site_type',
  'type',
  'group',
  'priority',
  'weight',
  'balance',
  'channel_ratio',
  'used_quota',
  'response_time',
  'test_time',
])

function isDisabledChannelRow(channel: Channel) {
  return (
    !isTagAggregateRow(channel) && channel.status !== CHANNEL_STATUS.ENABLED
  )
}

export function ChannelsTable() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const {
    enableTagMode,
    idSort,
    groupSort,
    batchMode,
    groupOrderSort,
    sensitiveVisible,
    setSensitiveVisible,
  } = useChannels()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const { groupRatio } = usePricingData()

  // Table state (默认先按分组排序，同组内再按优先级倒序排序)
  const [sorting, setSorting] = useState<SortingState>([
    { id: 'group', desc: false },
    { id: 'priority', desc: true },
  ])

  // URL state management
  const routeSearch = route.useSearch()
  const routeNavigate = route.useNavigate()

  const {
    globalFilter,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: routeSearch,
    navigate: routeNavigate,
    pagination: {
      defaultPage: 1,
      defaultPageSize: isMobile ? 10 : DEFAULT_PAGE_SIZE,
    },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      {
        columnId: 'status',
        searchKey: 'status',
        type: 'array',
        deserialize: (value) => {
          if (value !== undefined) return value
          const stored = localStorage.getItem(
            CHANNELS_STATUS_FILTER_STORAGE_KEY
          )
          return stored === 'enabled' || stored === 'disabled' ? [stored] : []
        },
      },
      {
        columnId: 'type',
        searchKey: 'type',
        type: 'array',
        deserialize: (value) => {
          let rawValues: string[] | undefined = undefined
          if (value !== undefined) {
            rawValues = Array.isArray(value)
              ? (value as string[])
              : [String(value)]
          } else {
            const stored = getStoredChannelArrayFilter(
              CHANNELS_TYPE_FILTER_STORAGE_KEY
            )
            if (stored && stored.length > 0) {
              rawValues = stored
            } else {
              const legacyFamily = (routeSearch as Record<string, unknown>)
                ?.model_family
              if (legacyFamily) {
                const familyList = Array.isArray(legacyFamily)
                  ? legacyFamily
                  : [legacyFamily]
                rawValues = familyList.map((v) =>
                  typeof v === 'string' &&
                  !v.startsWith('family:') &&
                  v !== 'all'
                    ? `family:${v}`
                    : String(v)
                )
              } else {
                const storedFamily = getStoredChannelArrayFilter(
                  CHANNELS_MODEL_FAMILY_FILTER_STORAGE_KEY
                )
                if (
                  storedFamily &&
                  storedFamily.length > 0 &&
                  storedFamily[0] !== 'all'
                ) {
                  rawValues = storedFamily.map((v) => `family:${v}`)
                }
              }
            }
          }

          if (!rawValues) return []

          return rawValues.map((v) => {
            const str = String(v)
            if (str === 'all') return 'all'
            if (/^\d+$/.test(str)) return `protocol:${str}`
            if (!str.startsWith('family:') && !str.startsWith('protocol:'))
              return `family:${str}`
            return str
          })
        },
      },
      {
        columnId: 'group',
        searchKey: 'group',
        type: 'array',
        deserialize: (value) =>
          value !== undefined
            ? value
            : getStoredChannelArrayFilter(CHANNELS_GROUP_FILTER_STORAGE_KEY),
      },
      {
        columnId: 'model_type',
        searchKey: 'model_type',
        type: 'array',
        deserialize: (value) =>
          value !== undefined
            ? value
            : getStoredChannelArrayFilter(
                CHANNELS_MODEL_TYPE_FILTER_STORAGE_KEY
              ),
      },
      {
        columnId: 'billing_type',
        searchKey: 'billing_type',
        type: 'array',
        deserialize: (value) =>
          value !== undefined
            ? value
            : getStoredChannelArrayFilter(
                CHANNELS_BILLING_TYPE_FILTER_STORAGE_KEY
              ),
      },
      {
        columnId: 'exclusive',
        searchKey: 'exclusive',
        type: 'array',
        deserialize: (value) =>
          value !== undefined
            ? value
            : getStoredChannelArrayFilter(
                CHANNELS_EXCLUSIVE_FILTER_STORAGE_KEY
              ),
      },
      { columnId: 'model', searchKey: 'model', type: 'string' },
    ],
  })

  const handleColumnFiltersChange: OnChangeFn<ColumnFiltersState> = (
    updater
  ) => {
    onColumnFiltersChange((previous) => {
      const next = typeof updater === 'function' ? updater(previous) : updater
      const status = next.find((f) => f.id === 'status')?.value as
        | string[]
        | undefined
      localStorage.setItem(
        CHANNELS_STATUS_FILTER_STORAGE_KEY,
        status?.[0] ?? 'all'
      )
      const type = next.find((f) => f.id === 'type')?.value
      setStoredChannelArrayFilter(
        CHANNELS_TYPE_FILTER_STORAGE_KEY,
        Array.isArray(type)
          ? type.filter((value): value is string => typeof value === 'string')
          : []
      )
      const group = next.find((f) => f.id === 'group')?.value
      setStoredChannelArrayFilter(
        CHANNELS_GROUP_FILTER_STORAGE_KEY,
        Array.isArray(group)
          ? group.filter((value): value is string => typeof value === 'string')
          : []
      )
      clearStoredChannelFilter(CHANNELS_MODEL_FAMILY_FILTER_STORAGE_KEY)
      const modelType = next.find((f) => f.id === 'model_type')?.value
      setStoredChannelArrayFilter(
        CHANNELS_MODEL_TYPE_FILTER_STORAGE_KEY,
        Array.isArray(modelType)
          ? modelType.filter((value): value is string => typeof value === 'string')
          : []
      )
      const billingType = next.find((f) => f.id === 'billing_type')?.value
      setStoredChannelArrayFilter(
        CHANNELS_BILLING_TYPE_FILTER_STORAGE_KEY,
        Array.isArray(billingType)
          ? billingType.filter((value): value is string => typeof value === 'string')
          : []
      )
      const exclusive = next.find((f) => f.id === 'exclusive')?.value
      setStoredChannelArrayFilter(
        CHANNELS_EXCLUSIVE_FILTER_STORAGE_KEY,
        Array.isArray(exclusive)
          ? exclusive.filter((value): value is string => typeof value === 'string')
          : []
      )
      return next
    })
  }

  // Extract filters from column filters
  const statusFilter =
    (columnFilters.find((f) => f.id === 'status')?.value as string[]) || []
  const typeFilter = useMemo(
    () => (columnFilters.find((f) => f.id === 'type')?.value as string[]) || [],
    [columnFilters]
  )
  const groupFilter =
    (columnFilters.find((f) => f.id === 'group')?.value as string[]) || []
  const resolvedGroupFilter = useMemo(() => {
    const valid = groupFilter.filter((g) => g && g !== 'all')
    return valid.length > 0 ? valid.join(',') : undefined
  }, [groupFilter])
  const modelTypeFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'model_type')?.value as string[]) ||
      [],
    [columnFilters]
  )
  const billingTypeFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'billing_type')?.value as string[]) ||
      [],
    [columnFilters]
  )
  const exclusiveFilter = useMemo(
    () =>
      (columnFilters.find((f) => f.id === 'exclusive')?.value as string[]) ||
      [],
    [columnFilters]
  )

  const { resolvedTypeFilter, resolvedModelFamilyFilter } = useMemo(() => {
    const raw = typeFilter.find((v) => v !== 'all')
    if (!raw) {
      return {
        resolvedTypeFilter: undefined,
        resolvedModelFamilyFilter: undefined,
      }
    }
    if (raw.startsWith('family:')) {
      return {
        resolvedTypeFilter: undefined,
        resolvedModelFamilyFilter: raw.slice('family:'.length),
      }
    }
    if (raw.startsWith('protocol:')) {
      const parsed = Number(raw.slice('protocol:'.length))
      return {
        resolvedTypeFilter: Number.isFinite(parsed) ? parsed : undefined,
        resolvedModelFamilyFilter: undefined,
      }
    }
    if (/^\d+$/.test(raw)) {
      return {
        resolvedTypeFilter: Number(raw),
        resolvedModelFamilyFilter: undefined,
      }
    }
    return {
      resolvedTypeFilter: undefined,
      resolvedModelFamilyFilter: raw,
    }
  }, [typeFilter])
  const {
    value: modelFilter,
    inputValue: modelFilterInput,
    onChange: onModelFilterInputChange,
    onCompositionStart: onModelFilterCompositionStart,
    onCompositionEnd: onModelFilterCompositionEnd,
    resetInput: resetModelFilterInput,
  } = useDebouncedColumnFilter({
    columnFilters,
    columnId: 'model',
    onColumnFiltersChange,
  })

  // Determine whether to use search or regular list API
  const shouldSearch = Boolean(globalFilter?.trim() || modelFilter.trim())
  const isGlobalKeywordSearch = Boolean(globalFilter?.trim())

  const effectiveStatus = isGlobalKeywordSearch
    ? undefined
    : statusFilter.length > 0 && !statusFilter.includes('all')
      ? statusFilter[0]
      : undefined
  const effectiveGroup = isGlobalKeywordSearch ? undefined : resolvedGroupFilter
  const effectiveType = isGlobalKeywordSearch ? undefined : resolvedTypeFilter
  const effectiveModelFamily = isGlobalKeywordSearch
    ? undefined
    : resolvedModelFamilyFilter
  const effectiveModelType = isGlobalKeywordSearch
    ? undefined
    : modelTypeFilter.length > 0 && !modelTypeFilter.includes('all')
      ? modelTypeFilter[0]
      : undefined
  const effectiveBillingType = isGlobalKeywordSearch
    ? undefined
    : billingTypeFilter.length > 0 && !billingTypeFilter.includes('all')
      ? billingTypeFilter[0]
      : undefined
  const effectiveExclusive = isGlobalKeywordSearch
    ? undefined
    : exclusiveFilter.length > 0 && !exclusiveFilter.includes('all')
      ? exclusiveFilter[0]
      : undefined

  const sortParams = useMemo(() => {
    const activeSort = sorting[0]
    if (
      !activeSort ||
      !CHANNEL_SORTABLE_COLUMNS.has(activeSort.id as ChannelSortBy)
    ) {
      return { sort_by: 'group' as const, sort_order: 'asc' as const }
    }

    return {
      sort_by: activeSort.id as ChannelSortBy,
      sort_order: activeSort.desc ? 'desc' : 'asc',
    } as const
  }, [sorting])

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting((previous) => {
      const next = typeof updater === 'function' ? updater(previous) : updater
      if (pagination.pageIndex > 0) {
        onPaginationChange({ ...pagination, pageIndex: 0 })
      }
      return next
    })
  }

  // The group filter order is also the canonical order used by the table when
  // group sorting is enabled. Keep both views driven by the same memoized list.
  const { data: groupsData } = useQuery({
    queryKey: ['channel-groups'],
    queryFn: getChannelGroups,
    refetchInterval: 5000,
    staleTime: 2000,
  })

  const groupQuotas = useMemo(
    () => groupsData?.quotas ?? {},
    [groupsData]
  )

  const groupRates = useMemo(
    () => groupsData?.rates ?? {},
    [groupsData]
  )

  const groupOptions = useMemo(
    () =>
      (groupsData?.data || []).map((g) => ({
        label: g,
        value: g,
      })),
    [groupsData]
  )

  const [groupSortMode, setGroupSortMode] = useState<'quota' | 'ratio'>('quota')

  const [groupOrderOverride, setGroupOrderOverride] = useState<string[]>(
    () => getStoredChannelArrayFilter(CHANNELS_GROUP_ORDER_STORAGE_KEY) ?? []
  )
  const groupOrder = useMemo(
    () => {
      const rawGroups = groupOptions.map((option) => option.value)
      const naturalOrder =
        groupSortMode === 'ratio'
          ? sortGroupsByRatio(rawGroups, groupRatio, groupQuotas)
          : sortGroupsByQuotaAndRatio(rawGroups, groupRatio, groupQuotas)
      if (groupSortMode === 'quota' || groupOrderOverride.length === 0) {
        return naturalOrder
      }
      const known = new Set(naturalOrder)
      const persisted = groupOrderOverride.filter((group) => known.has(group))
      return [
        ...persisted,
        ...naturalOrder.filter((group) => !persisted.includes(group)),
      ]
    },
    [groupOptions, groupOrderOverride, groupQuotas, groupRatio, groupSortMode]
  )

  const groupPriorityMutation = useMutation({
    mutationFn: updateChannelGroupPriorityOrder,
    onSuccess: (_, order) => {
      lastAppliedGroupPriorityOrder.current = order.join(',')
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    },
    onError: (error, order) => {
      if (order) pendingGroupPriorityOrder.current = ''
      toast.error(error instanceof Error ? error.message : t('Failed to update channel'))
    },
  })

  // Applying group-order sorting also normalizes persisted priorities once per
  // order. This keeps existing channels consistent even when the user only
  // enables the toggle and does not drag a row first.
  const lastAppliedGroupPriorityOrder = useRef('')
  const pendingGroupPriorityOrder = useRef('')
  useEffect(() => {
    if (!groupOrderSort || groupOrder.length === 0) return
    const orderKey = groupOrder.join(',')
    if (
      lastAppliedGroupPriorityOrder.current === orderKey ||
      pendingGroupPriorityOrder.current === orderKey
    ) return
    pendingGroupPriorityOrder.current = orderKey
    groupPriorityMutation.mutate(groupOrder)
  }, [groupOrder, groupOrderSort, groupPriorityMutation])

  const moveGroup = (source: string, target: string) => {
    if (source === target || target === 'all' || source === 'all') return
    const next = [...groupOrder]
    const sourceIndex = next.indexOf(source)
    const targetIndex = next.indexOf(target)
    if (sourceIndex < 0 || targetIndex < 0) return
    next.splice(sourceIndex, 1)
    next.splice(next.indexOf(target), 0, source)
    setGroupOrderOverride(next)
    setStoredChannelArrayFilter(CHANNELS_GROUP_ORDER_STORAGE_KEY, next)
  }

  // Fetch channels data
  // eslint-disable-next-line @tanstack/query/exhaustive-deps
  const { data, isLoading, isFetching } = useQuery({
    queryKey: channelsQueryKeys.list({
      keyword: globalFilter,
      model: modelFilter,
      group: effectiveGroup,
      status: effectiveStatus,
      type: effectiveType,
      model_family: effectiveModelFamily,
      model_type: effectiveModelType,
      billing_type: effectiveBillingType,
      exclusive: effectiveExclusive,
      tag_mode: enableTagMode,
      id_sort: idSort,
      ...(groupOrderSort || sortParams.sort_by === 'group' ? { group_order: groupOrder.join(',') } : {}),
      ...sortParams,
      p: pagination.pageIndex + 1,
      page_size: pagination.pageSize,
    }),
    queryFn: async () => {
      if (shouldSearch) {
        return requireServerSuccess(
          await searchChannels({
            keyword: globalFilter,
            model: modelFilter,
            group: effectiveGroup,
            status: effectiveStatus,
            type: effectiveType,
            model_family: effectiveModelFamily,
            model_type: effectiveModelType,
            billing_type: effectiveBillingType,
            exclusive: effectiveExclusive,
            tag_mode: enableTagMode,
            id_sort: idSort,
            ...(groupOrderSort || sortParams.sort_by === 'group' ? { group_order: groupOrder.join(',') } : {}),
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      } else {
        return requireServerSuccess(
          await getChannels({
            group: resolvedGroupFilter,
            status:
              statusFilter.length > 0 && !statusFilter.includes('all')
                ? statusFilter[0]
                : undefined,
            type: resolvedTypeFilter,
            model_family: resolvedModelFamilyFilter,
            model_type:
              modelTypeFilter.length > 0 && !modelTypeFilter.includes('all')
                ? modelTypeFilter[0]
                : undefined,
            billing_type:
              billingTypeFilter.length > 0 && !billingTypeFilter.includes('all')
                ? billingTypeFilter[0]
                : undefined,
            exclusive:
              exclusiveFilter.length > 0 && !exclusiveFilter.includes('all')
                ? exclusiveFilter[0]
                : undefined,
            tag_mode: enableTagMode,
            id_sort: idSort,
            ...(groupOrderSort || sortParams.sort_by === 'group' ? { group_order: groupOrder.join(',') } : {}),
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      }
    },
    placeholderData: (previousData) => previousData,
  })

  const detectSiteTypesMutation = useMutation({
    mutationFn: (ids: number[]) => detectAllChannelTypes(ids, true),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() }),
  })

  // Apply tag aggregation if tag mode is enabled
  const channels = useMemo(() => {
    const rawChannels = data?.data?.items || []

    if (enableTagMode && rawChannels.length > 0) {
      return aggregateChannelsByTag(rawChannels)
    }

    return rawChannels
  }, [data, enableTagMode])

  const totalCount = data?.data?.total || 0
  const typeCounts = data?.data?.type_counts
  const modelFamilyCounts = data?.data?.model_family_counts
  const modelTypeCounts = data?.data?.model_type_counts
  const billingTypeCounts = data?.data?.billing_type_counts
  const exclusiveCounts = data?.data?.exclusive_counts

  // Columns configuration
  const columns = useChannelsColumns({ enableSelection: batchMode })

  // React Table instance
  const { table } = useDataTable({
    data: channels,
    columns,
    totalCount,
    sorting,
    initialColumnVisibility: {
      models: false,
      tag: false,
    },
    columnVisibilityStorageKey: CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY,
    columnOrderStorageKey: CHANNELS_COLUMN_ORDER_STORAGE_KEY,
    fixedColumnOrder: {
      start: batchMode ? ['select'] : [],
      end: ['actions'],
    },
    columnSizingStorageKey: isMobile
      ? false
      : CHANNELS_COLUMN_SIZING_STORAGE_KEY,
    columnFilters,
    pagination,
    globalFilter,
    enableRowSelection: batchMode
      ? (row: Row<Channel>) => !isTagAggregateRow(row.original)
      : false,
    onSortingChange: handleSortingChange,
    onColumnFiltersChange: handleColumnFiltersChange,
    onPaginationChange,
    onGlobalFilterChange,
    getRowId: getChannelTableRowId,
    getSubRows: (row: Channel & { children?: Channel[] }) => row.children,
    manualPagination: true,
    manualSorting: true,
    manualFiltering: true,
    withExpandedRowModel: true,
    enableColumnResizing: !isMobile,
    ensurePageInRange,
  })

  useEffect(() => {
    if (!batchMode) {
      table.resetRowSelection()
    }
  }, [batchMode, table])

  // Prepare merged filter options (Model Family + Provider Protocol)
  const typeFilterOptions = useMemo(() => {
    const counts = typeCounts || {}
    const typeIds = Object.entries(counts)
      .map(([type, count]) => ({
        type: Number(type),
        count: Number(count) || 0,
      }))
      .filter((item) => item.type > 0 && item.count > 0)
      .sort((a, b) => {
        const orderA = CHANNEL_TYPE_OPTIONS.findIndex(
          (option) => option.value === a.type
        )
        const orderB = CHANNEL_TYPE_OPTIONS.findIndex(
          (option) => option.value === b.type
        )
        // Keep the filter order aligned with the channel type order used by
        // the channel form; unknown types remain at the end.
        return (
          (orderA < 0 ? Number.MAX_SAFE_INTEGER : orderA) -
          (orderB < 0 ? Number.MAX_SAFE_INTEGER : orderB)
        )
      })

    if (
      resolvedTypeFilter &&
      !typeIds.some((item) => item.type === resolvedTypeFilter)
    ) {
      typeIds.push({
        type: resolvedTypeFilter,
        count: Number(counts[resolvedTypeFilter]) || 0,
      })
    }

    const totalTypes = Object.values(counts).reduce(
      (sum, count) => sum + (Number(count) || 0),
      0
    )

    // Model families
    const fCounts = modelFamilyCounts || {}
    const availableFamilies = MODEL_FAMILY_ORDER.filter(
      (family) => (Number(fCounts[family]) || 0) > 0
    ).map((family) => ({
      label: family,
      value: `family:${family}`,
      count: Number(fCounts[family]) || 0,
      group: t('Family'),
    }))

    const knownSet = new Set<string>(MODEL_FAMILY_ORDER)
    for (const [key, count] of Object.entries(fCounts)) {
      if (key !== 'all' && !knownSet.has(key) && (Number(count) || 0) > 0) {
        availableFamilies.push({
          label: key,
          value: `family:${key}`,
          count: Number(count) || 0,
          group: t('Family'),
        })
      }
    }

    if (
      resolvedModelFamilyFilter &&
      !availableFamilies.some(
        (item) => item.value === `family:${resolvedModelFamilyFilter}`
      )
    ) {
      availableFamilies.push({
        label: resolvedModelFamilyFilter,
        value: `family:${resolvedModelFamilyFilter}`,
        count: Number(fCounts[resolvedModelFamilyFilter]) || 0,
        group: t('Family'),
      })
    }

    // Provider protocols
    const protocolOptions = typeIds.map((item) => ({
      label: getChannelTypeLabel(item.type),
      value: `protocol:${item.type}`,
      count: item.count,
      iconNode: <ChannelTypeLogo type={item.type} size={16} />,
      group: t('Provider Protocol'),
    }))

    return [
      {
        label: t('All Types'),
        value: 'all',
        count: totalTypes || totalCount,
      },
      ...availableFamilies,
      ...protocolOptions,
    ]
  }, [
    typeCounts,
    modelFamilyCounts,
    resolvedTypeFilter,
    resolvedModelFamilyFilter,
    totalCount,
    t,
  ])

  const modelTypeFilterOptions = useMemo(() => {
    const counts = modelTypeCounts || {}
    const totalTypes =
      typeof counts.all === 'number'
        ? counts.all
        : (Number(counts.Text) || 0) +
          (Number(counts.Multimodal) || 0) +
          (Number(counts.Image) || 0) +
          (Number(counts.Video) || 0)

    return [
      {
        label: t('All Types'),
        value: 'all',
        count: totalTypes,
      },
      {
        label: t('Text'),
        value: 'Text',
        count: Number(counts.Text) || 0,
      },
      {
        label: t('Multimodal'),
        value: 'Multimodal',
        count: Number(counts.Multimodal) || 0,
      },
      {
        label: t('Image'),
        value: 'Image',
        count: Number(counts.Image) || 0,
      },
      {
        label: t('Video'),
        value: 'Video',
        count: Number(counts.Video) || 0,
      },
    ]
  }, [modelTypeCounts, t])

  const billingTypeFilterOptions = useMemo(() => {
    const counts = billingTypeCounts || {}
    const totalBilling =
      typeof counts.all === 'number'
        ? counts.all
        : (Number(counts.PerToken) || 0) + (Number(counts.PerRequest) || 0)

    return [
      {
        label: t('All Billing Types'),
        value: 'all',
        count: totalBilling,
      },
      {
        label: t('Per Token'),
        value: 'PerToken',
        count: Number(counts.PerToken) || 0,
      },
      {
        label: t('Per Request'),
        value: 'PerRequest',
        count: Number(counts.PerRequest) || 0,
      },
    ]
  }, [billingTypeCounts, t])

  const exclusiveFilterOptions = useMemo(() => {
    const counts = exclusiveCounts || {}
    const totalExclusive =
      typeof counts.all === 'number'
        ? counts.all
        : (Number(counts.bound) || 0) + (Number(counts.unbound) || 0)

    return [
      {
        label: t('All Channels', '全部渠道'),
        value: 'all',
        count: totalExclusive,
      },
      {
        label: t('Exclusive Bound', '已设置专属绑定'),
        value: 'bound',
        count: Number(counts.bound) || 0,
      },
      {
        label: t('Public Unbound', '未设置专属绑定'),
        value: 'unbound',
        count: Number(counts.unbound) || 0,
      },
    ]
  }, [exclusiveCounts, t])

  const sortedGroupNames = groupOrder

  const groupAdaptiveMutation = useMutation({
    mutationFn: ({ group, enabled }: { group: string; enabled: boolean }) =>
      updateChannelGroupAdaptiveEnabled(group, enabled),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() }),
    onError: (error) =>
      toast.error(
        error instanceof Error ? error.message : t('Failed to update channel')
      ),
  })

  const groupAdaptiveState = useMemo(() => {
    const state = new Map<string, boolean>()
    for (const channel of data?.data?.items || []) {
      for (const group of channel.group?.split(',').map((item) => item.trim()) || []) {
        if (!group) continue
        state.set(group, (state.get(group) ?? true) && channel.adaptive_enabled)
      }
    }
    return state
  }, [data])

  const groupFilterOptions = useMemo(() => {
    const ratioForGroup = (group: string) => {
      const ratio = groupRatio[group]
      return typeof ratio === 'number' && Number.isFinite(ratio) ? ratio : null
    }

    const getGroupVisualStyle = (groupName: string) => {
      const lower = groupName.toLowerCase()
      if (
        lower.includes('cc') ||
        lower.includes('claude') ||
        lower.includes('anthropic') ||
        groupName.includes('反重力')
      ) {
        return {
          rowBg: 'bg-violet-500/[0.04] border-violet-500/15',
          badgeBg:
            'bg-violet-500/15 text-violet-700 dark:text-violet-300 border-violet-500/30',
          dot: 'bg-violet-500',
        }
      }
      if (lower.includes('gemini')) {
        return {
          rowBg: 'bg-sky-500/[0.04] border-sky-500/15',
          badgeBg:
            'bg-sky-500/15 text-sky-700 dark:text-sky-300 border-sky-500/30',
          dot: 'bg-sky-500',
        }
      }
      if (
        groupName.includes('香蕉') ||
        lower.includes('banana') ||
        lower.includes('nano')
      ) {
        return {
          rowBg: 'bg-amber-500/[0.04] border-amber-500/15',
          badgeBg:
            'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30',
          dot: 'bg-amber-500',
        }
      }
      if (
        lower.includes('gpt') ||
        lower.includes('openai') ||
        lower.includes('codex') ||
        lower.includes('o1') ||
        lower.includes('o3')
      ) {
        return {
          rowBg: 'bg-emerald-500/[0.04] border-emerald-500/15',
          badgeBg:
            'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30',
          dot: 'bg-emerald-500',
        }
      }
      return {
        rowBg: 'bg-muted/35 border-border/60',
        badgeBg:
          'bg-slate-500/12 text-slate-700 dark:text-slate-300 border-slate-500/25',
        dot: 'bg-slate-400',
      }
    }

    return [
      {
        label: t('All Groups'),
        value: 'all',
        labelNode: (
          <div className='flex w-full items-center justify-between gap-2 rounded-md border border-primary/20 bg-primary/[0.05] px-2.5 py-1'>
            <span className='text-xs font-semibold text-foreground'>
              {t('All Groups')}
            </span>
            <span className='rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[10px] font-medium text-primary'>
              {sortedGroupNames.length} {t('Groups', '个分组')}
            </span>
          </div>
        ),
      },
      ...sortedGroupNames.map((group) => {
        const ratio = ratioForGroup(group)
        const quota = groupQuotas[group] ?? 0
        const rate = groupRates[group]
        const mpm = rate?.mpm ?? 0
        const rpm = rate?.rpm ?? 0
        const isLive = mpm > 0 || rpm > 0
        const label = sensitiveVisible ? group : '••••'
        const style = getGroupVisualStyle(group)

        const searchKeywords = [
          group,
          `MPM ${formatQuotaWithCurrency(mpm)}`,
          `RPM ${rpm}`,
          quota > 0 ? formatQuotaWithCurrency(quota) : '',
          ratio !== null ? `${ratio}x` : '',
        ].filter(Boolean)

        return {
          value: group,
          label,
          keywords: searchKeywords,
          labelNode: (
            <div
              className={cn(
                'flex w-full items-center justify-between gap-2 rounded-md border px-2 py-1 transition-colors',
                style.rowBg
              )}
            >
              {/* 左侧：固定宽度分组名称色块徽章 */}
              <span
                title={label}
                className={cn(
                  'inline-flex w-[140px] shrink-0 items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-semibold whitespace-nowrap shadow-2xs',
                  style.badgeBg
                )}
              >
                <span
                  className={cn('size-1.5 shrink-0 rounded-full', style.dot)}
                />
                <span className='truncate'>{label}</span>
              </span>

              {/* 右侧：等宽对齐的实时速率 / 今日消费 / 倍率 胶囊底色标签 */}
              <div className='flex shrink-0 items-center gap-1.5'>
                <span
                  className={cn(
                    'inline-flex w-[158px] shrink-0 items-center justify-between gap-1 rounded-md border px-2 py-0.5 font-mono text-[11px] tabular-nums whitespace-nowrap',
                    isLive
                      ? 'border-indigo-500/25 bg-indigo-500/12 font-medium text-indigo-700 dark:text-indigo-300'
                      : 'border-border/60 bg-background/70 text-muted-foreground'
                  )}
                >
                  <span>MPM {formatQuotaWithCurrency(mpm)}</span>
                  <span className='opacity-40'>·</span>
                  <span>RPM {rpm}</span>
                </span>

                <span
                  className={cn(
                    'inline-flex w-[116px] shrink-0 items-center justify-between gap-1 rounded-md border px-2 py-0.5 font-mono text-[11px] tabular-nums whitespace-nowrap',
                    quota > 0
                      ? 'border-emerald-500/25 bg-emerald-500/12 font-semibold text-emerald-700 dark:text-emerald-300'
                      : 'border-border/60 bg-background/70 text-muted-foreground'
                  )}
                >
                  <span className='font-sans text-[10px] font-medium opacity-80'>
                    {t('Today', '今日')}
                  </span>
                  <span>
                    {quota > 0 ? formatQuotaWithCurrency(quota) : '$0'}
                  </span>
                </span>

                <span className='inline-flex w-[80px] shrink-0 items-center justify-between gap-1 rounded-md border border-amber-500/25 bg-amber-500/12 px-2 py-0.5 font-mono text-[11px] font-semibold text-amber-700 dark:text-amber-300 tabular-nums whitespace-nowrap'>
                  <span className='font-sans text-[10px] font-medium opacity-80'>
                    {t('RatioLabel', '倍率')}
                  </span>
                  <span>{ratio !== null ? `${ratio}x` : '1x'}</span>
                </span>
              </div>
            </div>
          ),
        }
      }),
    ]
  }, [groupQuotas, groupRates, groupRatio, sensitiveVisible, sortedGroupNames, t])

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No Channels Found')}
      emptyDescription={t(
        'No channels available. Create your first channel to get started.'
      )}
      skeletonKeyPrefix='channel-skeleton'
      enableCardView
      viewModeStorageKey={CHANNELS_VIEW_MODE_STORAGE_KEY}
      renderCard={(row, { isSelected }) => (
        <ChannelCard
          row={row}
          isSelected={isSelected}
          groupRatio={groupRatio}
        />
      )}
      cardGridClassName='grid grid-cols-1 gap-3 sm:gap-4 lg:grid-cols-3'
      applyHeaderSize
      toolbarProps={{
        enableColumnReordering: true,
        collapsibleOnMobile: true,
        searchPlaceholder: t('Filter by name, ID, or key...'),
        searchDebounceMs: 500,
        onReset: () => {
          setSorting([
            { id: 'group', desc: false },
            { id: 'priority', desc: true },
          ])
          resetModelFilterInput()
          setGroupOrderOverride([])
          clearStoredChannelFilter(CHANNELS_STATUS_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_TYPE_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_GROUP_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_GROUP_ORDER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_MODEL_FAMILY_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_MODEL_TYPE_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_BILLING_TYPE_FILTER_STORAGE_KEY)
          clearStoredChannelFilter(CHANNELS_EXCLUSIVE_FILTER_STORAGE_KEY)
        },
        additionalSearch: (
          <Input
            placeholder={t('Filter by model...')}
            value={modelFilterInput}
            onChange={onModelFilterInputChange}
            onCompositionStart={onModelFilterCompositionStart}
            onCompositionEnd={onModelFilterCompositionEnd}
            className='w-full sm:w-[150px] lg:w-[180px]'
          />
        ),
        filters: [
          {
            columnId: 'status',
            title: t('Status'),
            options: [...CHANNEL_STATUS_OPTIONS],
            singleSelect: true,
            onClear: () =>
              clearStoredChannelFilter(CHANNELS_STATUS_FILTER_STORAGE_KEY),
          },
          {
            columnId: 'type',
            title: t('Type'),
            options: typeFilterOptions,
            singleSelect: true,
            onClear: () => {
              clearStoredChannelFilter(CHANNELS_TYPE_FILTER_STORAGE_KEY)
              clearStoredChannelFilter(CHANNELS_MODEL_FAMILY_FILTER_STORAGE_KEY)
            },
          },
          {
            columnId: 'group',
            title: t('Group'),
            options: groupFilterOptions,
            selectedFirst: true,
            headerExtra: (
              <div className='inline-flex items-center rounded border bg-background p-0.5'>
                <button
                  type='button'
                  onClick={(e) => {
                    e.preventDefault()
                    e.stopPropagation()
                    setGroupSortMode('quota')
                    setGroupOrderOverride([])
                    clearStoredChannelFilter(CHANNELS_GROUP_ORDER_STORAGE_KEY)
                  }}
                  className={cn(
                    'rounded-xs px-1.5 py-0.5 text-[11px] leading-none transition-colors',
                    groupSortMode === 'quota'
                      ? 'bg-primary text-primary-foreground font-medium'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  {t('By Today Spend', '当天消费')}
                </button>
                <button
                  type='button'
                  onClick={(e) => {
                    e.preventDefault()
                    e.stopPropagation()
                    setGroupSortMode('ratio')
                    setGroupOrderOverride([])
                    clearStoredChannelFilter(CHANNELS_GROUP_ORDER_STORAGE_KEY)
                  }}
                  className={cn(
                    'rounded-xs px-1.5 py-0.5 text-[11px] leading-none transition-colors',
                    groupSortMode === 'ratio'
                      ? 'bg-primary text-primary-foreground font-medium'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  {t('By Ratio', '按倍率')}
                </button>
              </div>
            ),
            renderOptionActions: (option) => {
              if (option.value === 'all') return null
              const enabled = groupAdaptiveState.get(option.value) ?? false
              return (
                <Button
                  variant='ghost'
                  size='icon'
                  className={cn(
                    'size-7 shrink-0 rounded-md border transition-colors',
                    enabled
                      ? 'border-emerald-500/25 bg-emerald-500/10 text-emerald-600 hover:bg-emerald-500/20 dark:text-emerald-400'
                      : 'border-border/60 bg-muted/50 text-muted-foreground hover:bg-muted hover:text-foreground'
                  )}
                  disabled={groupAdaptiveMutation.isPending}
                  title={t(enabled ? 'Disable' : 'Enable')}
                  aria-label={t(enabled ? 'Disable' : 'Enable')}
                  onPointerDown={(event) => event.stopPropagation()}
                  onClick={(event) => {
                    event.stopPropagation()
                    event.preventDefault()
                    groupAdaptiveMutation.mutate({
                      group: option.value,
                      enabled: !enabled,
                    })
                  }}
                >
                  {enabled ? <PowerOff className='size-3.5' /> : <Power className='size-3.5' />}
                </Button>
              )
            },
            onOptionReorder: moveGroup,
            onClear: () =>
              clearStoredChannelFilter(CHANNELS_GROUP_FILTER_STORAGE_KEY),
          },
          {
            columnId: 'model_type',
            title: t('Model Type'),
            options: modelTypeFilterOptions,
            singleSelect: true,
            onClear: () =>
              clearStoredChannelFilter(CHANNELS_MODEL_TYPE_FILTER_STORAGE_KEY),
          },
          {
            columnId: 'billing_type',
            title: t('Billing Type'),
            options: billingTypeFilterOptions,
            singleSelect: true,
            onClear: () =>
              clearStoredChannelFilter(
                CHANNELS_BILLING_TYPE_FILTER_STORAGE_KEY
              ),
          },
          {
            columnId: 'exclusive',
            title: t('Exclusive Binding', '专属绑定'),
            options: exclusiveFilterOptions,
            singleSelect: true,
            onClear: () =>
              clearStoredChannelFilter(CHANNELS_EXCLUSIVE_FILTER_STORAGE_KEY),
          },
        ],
        preActions: (
          <>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='icon'
                    onClick={() => {
                      const ids = (data?.data?.items || [])
                        .filter(
                          (channel) =>
                            !channel.site_type || channel.site_type === 'unknown'
                        )
                        .map((channel) => channel.id)
                      if (ids.length > 0) {
                        detectSiteTypesMutation.mutate(ids)
                      }
                    }}
                    disabled={
                      detectSiteTypesMutation.isPending ||
                      !(data?.data?.items || []).some(
                        (channel) =>
                          !channel.site_type || channel.site_type === 'unknown'
                      )
                    }
                    aria-label={t('Detect Site Types')}
                    className='text-muted-foreground hover:text-foreground size-8'
                  />
                }
              >
                <ScanLine />
              </TooltipTrigger>
              <TooltipContent>{t('Detect Site Types')}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='icon'
                    onClick={() => setSensitiveVisible(!sensitiveVisible)}
                    aria-label={sensitiveVisible ? t('Hide') : t('Show')}
                    className='text-muted-foreground hover:text-foreground size-8'
                  />
                }
              >
                {sensitiveVisible ? <Eye /> : <EyeOff />}
              </TooltipTrigger>
              <TooltipContent>
                {sensitiveVisible ? t('Hide') : t('Show')}
              </TooltipContent>
            </Tooltip>
          </>
        ),
      }}
      getRowClassName={(row, { isMobile }) => {
        if (!isDisabledChannelRow(row.original)) {
          return undefined
        }
        if (isMobile) {
          return DISABLED_ROW_MOBILE
        }
        return DISABLED_ROW_DESKTOP
      }}
      bulkActions={batchMode ? <DataTableBulkActions table={table} /> : null}
    />
  )
}
