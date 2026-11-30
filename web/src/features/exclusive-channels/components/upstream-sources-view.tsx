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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Check,
  CheckSquare,
  ChevronsUpDown,
  DollarSign,
  Filter,
  KeyRound,
  Layers,
  Loader2,
  LogIn,
  MessageSquare,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Search,
  ShieldCheck,
  SlidersHorizontal,
  Square,
  Trash2,
  TrendingUp,
  X,
} from 'lucide-react'
import { useState, useMemo, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getChannelApiAddresses } from '@/features/channels/api'
import { ApiAddressHoverPanel } from '@/features/usage-logs/components/api-address-hover-panel'
import { formatLogQuota, formatDateTimeStr, formatDateStr } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  ackUpstreamRatioAlerts,
  deleteChannelSources,
  getChannelSources,
  probeAllUpstreamSources,
  syncAllUpstreamSourceGroups,
} from '../api'
import { openUpstreamOneClickLogin } from '../lib/one-click-login'
import type { UpstreamSourceDTO } from '../types'
import { QuickSourceDialog } from './quick-source-dialog'
import { UpstreamDomainGroupsModal } from './upstream-domain-groups-modal'

const CARD_VISUAL_PALETTES = [
  {
    rowBg: 'bg-sky-500/[0.04] border-sky-500/15',
    badgeBg:
      'bg-sky-500/15 text-sky-700 dark:text-sky-300 border-sky-500/30',
    dot: 'bg-sky-500',
  },
  {
    rowBg: 'bg-violet-500/[0.04] border-violet-500/15',
    badgeBg:
      'bg-violet-500/15 text-violet-700 dark:text-violet-300 border-violet-500/30',
    dot: 'bg-violet-500',
  },
  {
    rowBg: 'bg-amber-500/[0.04] border-amber-500/15',
    badgeBg:
      'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30',
    dot: 'bg-amber-500',
  },
  {
    rowBg: 'bg-emerald-500/[0.04] border-emerald-500/15',
    badgeBg:
      'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30',
    dot: 'bg-emerald-500',
  },
  {
    rowBg: 'bg-indigo-500/[0.04] border-indigo-500/15',
    badgeBg:
      'bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 border-indigo-500/30',
    dot: 'bg-indigo-500',
  },
] as const

function getFilterCardVisualStyle(text: string, hintText?: string) {
  const combined = `${text} ${hintText ?? ''}`.toLowerCase()
  if (
    combined.includes('cc') ||
    combined.includes('claude') ||
    combined.includes('anthropic') ||
    combined.includes('反重力') ||
    combined.includes('apiloop') ||
    combined.includes('mysandbox')
  ) {
    return CARD_VISUAL_PALETTES[1]
  }
  if (
    combined.includes('gemini') ||
    combined.includes('terrakinc') ||
    combined.includes('18331') ||
    combined.includes('18333')
  ) {
    return CARD_VISUAL_PALETTES[0]
  }
  if (
    combined.includes('香蕉') ||
    combined.includes('banana') ||
    combined.includes('nano') ||
    combined.includes('aijinmi')
  ) {
    return CARD_VISUAL_PALETTES[2]
  }
  if (
    combined.includes('gpt') ||
    combined.includes('openai') ||
    combined.includes('codex') ||
    combined.includes('o1') ||
    combined.includes('o3')
  ) {
    return CARD_VISUAL_PALETTES[3]
  }
  let hash = 0
  for (let i = 0; i < text.length; i++) {
    hash = (hash * 31 + text.charCodeAt(i)) >>> 0
  }
  return CARD_VISUAL_PALETTES[hash % CARD_VISUAL_PALETTES.length]
}

interface UpstreamSourcesViewProps {
  allGroups: string[]
  onNavigateToChannelsWithFilter?: (filterText: string) => void
}

interface GroupStatItem {
  name: string
  count: number
  income: number
  channelCount: number
}

interface WechatFilterComboboxProps {
  value: string
  onValueChange: (val: string) => void
  totalCount: number
  setCount: number
  unsetCount: number
  wechatNames: Array<{ name: string; count: number }>
}

function WechatFilterCombobox({
  value,
  onValueChange,
  totalCount,
  setCount,
  unsetCount,
  wechatNames,
}: WechatFilterComboboxProps) {
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')

  const filteredNames = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return wechatNames
    return wechatNames.filter((item) => item.name.toLowerCase().includes(q))
  }, [wechatNames, search])

  // 显示的按钮文本与对应指示
  const label = useMemo(() => {
    if (value === 'all') return '微信标记: 全部'
    if (value === 'set') return `已标微信 (${setCount})`
    if (value === 'unset') return `未标微信 (${unsetCount})`
    return `微信: ${value}`
  }, [value, setCount, unsetCount])

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            role='combobox'
            aria-expanded={open}
            className={cn(
              'h-8 min-w-[144px] max-w-[220px] justify-between gap-1.5 px-2.5 text-xs font-normal bg-background/80 shrink-0',
              value !== 'all' &&
                'border-primary/50 bg-primary/5 font-medium text-primary'
            )}
          />
        }
      >
        <span className='flex min-w-0 items-center gap-1.5 truncate'>
          <MessageSquare
            className={cn(
              'size-3.5 shrink-0',
              value === 'all'
                ? 'text-emerald-600 dark:text-emerald-400'
                : value === 'set'
                  ? 'text-emerald-600'
                  : value === 'unset'
                    ? 'text-amber-500'
                    : 'text-primary'
            )}
          />
          <span className='truncate font-mono font-medium'>{label}</span>
        </span>
        <div className='flex items-center gap-0.5 shrink-0 ml-1'>
          {value !== 'all' && (
            <span
              role='button'
              tabIndex={0}
              onClick={(e) => {
                e.stopPropagation()
                onValueChange('all')
              }}
              className='rounded-sm p-0.5 hover:bg-muted text-muted-foreground hover:text-foreground cursor-pointer'
              title='清除微信标记筛选'
            >
              <X className='size-3' />
            </span>
          )}
          <ChevronsUpDown className='size-3 opacity-50 shrink-0' />
        </div>
      </PopoverTrigger>

      <PopoverContent
        align='start'
        className='w-64 p-0 shadow-lg'
        onWheel={(e) => e.stopPropagation()}
        onTouchMove={(e) => e.stopPropagation()}
        onPointerDown={(e) => e.stopPropagation()}
      >
        <Command shouldFilter={false} className='w-full'>
          {wechatNames.length > 5 && (
            <CommandInput
              placeholder='快速搜索微信联系人...'
              value={search}
              onValueChange={setSearch}
              className='h-8 text-xs'
            />
          )}
          <CommandList className='max-h-64 overflow-y-auto p-1'>
            <CommandGroup heading='状态标记维度'>
              {/* 全部 */}
              <CommandItem
                value='all'
                onSelect={() => {
                  onValueChange('all')
                  setOpen(false)
                }}
                className={cn(
                  'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                  value === 'all' && 'bg-accent font-medium'
                )}
              >
                <div className='flex items-center gap-2'>
                  <Check
                    className={cn(
                      'size-3.5 shrink-0',
                      value === 'all' ? 'text-primary opacity-100' : 'opacity-0'
                    )}
                  />
                  <span>全部站点 (不限标记)</span>
                </div>
                <span className='text-[10px] text-muted-foreground font-mono'>
                  {totalCount} 站
                </span>
              </CommandItem>

              {/* 已标微信 */}
              <CommandItem
                value='set'
                onSelect={() => {
                  onValueChange('set')
                  setOpen(false)
                }}
                className={cn(
                  'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                  value === 'set' && 'bg-accent font-medium'
                )}
              >
                <div className='flex items-center gap-2'>
                  <Check
                    className={cn(
                      'size-3.5 shrink-0',
                      value === 'set' ? 'text-primary opacity-100' : 'opacity-0'
                    )}
                  />
                  <span className='size-2 rounded-full bg-emerald-500 shrink-0' />
                  <span className='text-emerald-700 dark:text-emerald-400 font-medium'>
                    已标记微信名称
                  </span>
                </div>
                <span className='text-[10px] text-emerald-600 font-mono'>
                  {setCount} 站
                </span>
              </CommandItem>

              {/* 未标微信 */}
              <CommandItem
                value='unset'
                onSelect={() => {
                  onValueChange('unset')
                  setOpen(false)
                }}
                className={cn(
                  'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                  value === 'unset' && 'bg-accent font-medium'
                )}
              >
                <div className='flex items-center gap-2'>
                  <Check
                    className={cn(
                      'size-3.5 shrink-0',
                      value === 'unset' ? 'text-primary opacity-100' : 'opacity-0'
                    )}
                  />
                  <span className='size-2 rounded-full bg-amber-500 shrink-0' />
                  <span className='text-amber-700 dark:text-amber-400'>
                    未标微信名称
                  </span>
                </div>
                <span className='text-[10px] text-amber-600 font-mono'>
                  {unsetCount} 站
                </span>
              </CommandItem>
            </CommandGroup>

            {filteredNames.length > 0 && (
              <CommandGroup heading='微信联系人列表'>
                {filteredNames.map((item) => {
                  const isSelected = value === item.name
                  return (
                    <CommandItem
                      key={item.name}
                      value={item.name}
                      onSelect={() => {
                        onValueChange(item.name)
                        setOpen(false)
                      }}
                      className={cn(
                        'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                        isSelected && 'bg-accent font-medium text-primary'
                      )}
                    >
                      <div className='flex items-center gap-2 min-w-0'>
                        <Check
                          className={cn(
                            'size-3.5 shrink-0',
                            isSelected ? 'text-primary opacity-100' : 'opacity-0'
                          )}
                        />
                        <span className='truncate font-mono'>{item.name}</span>
                      </div>
                      <span className='text-[10px] text-muted-foreground font-mono shrink-0 ml-2'>
                        {item.count} 站
                      </span>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

function GroupFilterCombobox({
  value,
  onValueChange,
  options,
  totalSourcesCount,
}: {
  value: string
  onValueChange: (val: string) => void
  options: GroupStatItem[]
  totalSourcesCount: number
}) {
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return options
    return options.filter((item) => item.name.toLowerCase().includes(q))
  }, [options, search])

  const selectedItem =
    value !== 'all' ? options.find((g) => g.name === value) : null

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            role='combobox'
            aria-expanded={open}
            className={cn(
              'h-8 max-w-[200px] sm:max-w-[240px] justify-between gap-1.5 px-2 text-xs font-normal',
              value !== 'all' &&
                'border-primary/50 bg-primary/5 font-medium text-primary'
            )}
          />
        }
      >
        <span className='flex min-w-0 items-center gap-1.5 truncate'>
          <Layers className='size-3.5 shrink-0 text-muted-foreground' />
          <span className='truncate font-mono'>
            {value === 'all' ? '全部分组' : value}
          </span>
          {value !== 'all' && selectedItem && (
            <span className='rounded bg-primary/10 px-1 py-0 text-[10px] text-primary shrink-0'>
              {selectedItem.count}站
            </span>
          )}
        </span>
        <div className='flex items-center gap-0.5 shrink-0 ml-1'>
          {value !== 'all' && (
            <span
              role='button'
              tabIndex={0}
              onClick={(e) => {
                e.stopPropagation()
                onValueChange('all')
              }}
              className='rounded-sm p-0.5 hover:bg-muted text-muted-foreground hover:text-foreground cursor-pointer'
              title='清除分组筛选'
            >
              <X className='size-3' />
            </span>
          )}
          <ChevronsUpDown className='size-3 opacity-50 shrink-0' />
        </div>
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className='w-72 p-0 shadow-lg'
        onWheel={(e) => e.stopPropagation()}
        onTouchMove={(e) => e.stopPropagation()}
        onPointerDown={(e) => e.stopPropagation()}
      >
        <Command shouldFilter={false} className='w-full'>
          <CommandInput
            placeholder='快速搜索分组名称...'
            value={search}
            onValueChange={setSearch}
            className='h-8 text-xs'
          />
          <CommandList className='max-h-64 overflow-y-auto p-1'>
            <CommandEmpty className='py-4 text-center text-xs text-muted-foreground'>
              未找到匹配的分组
            </CommandEmpty>
            <CommandGroup>
              <CommandItem
                value='all'
                onSelect={() => {
                  onValueChange('all')
                  setOpen(false)
                  setSearch('')
                }}
                className={cn(
                  'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                  value === 'all' && 'bg-accent font-medium'
                )}
              >
                <div className='flex items-center gap-2'>
                  <Check
                    className={cn(
                      'size-3.5 shrink-0',
                      value === 'all' ? 'text-primary opacity-100' : 'opacity-0'
                    )}
                  />
                  <span>全部分组</span>
                </div>
                <span className='text-[11px] text-muted-foreground font-mono'>
                  {totalSourcesCount} 站点
                </span>
              </CommandItem>

              {filtered.map((item) => {
                const isSelected = value === item.name
                return (
                  <CommandItem
                    key={item.name}
                    value={item.name}
                    onSelect={() => {
                      onValueChange(item.name)
                      setOpen(false)
                      setSearch('')
                    }}
                    className={cn(
                      'flex items-center justify-between rounded-md px-2 py-1.5 text-xs cursor-pointer',
                      isSelected && 'bg-accent font-medium text-primary'
                    )}
                  >
                    <div className='flex items-center gap-2 min-w-0 mr-2'>
                      <Check
                        className={cn(
                          'size-3.5 shrink-0',
                          isSelected ? 'text-primary opacity-100' : 'opacity-0'
                        )}
                      />
                      <span className='truncate font-mono' title={item.name}>
                        {item.name}
                      </span>
                    </div>
                    <div className='flex items-center gap-1.5 shrink-0'>
                      {item.income > 0 && (
                        <span className='text-[10px] text-emerald-600 dark:text-emerald-400 font-medium'>
                          +${item.income.toFixed(2)}
                        </span>
                      )}
                      <span
                        className={cn(
                          'rounded px-1.5 py-0.2 text-[10px] font-mono',
                          item.count > 0
                            ? 'bg-muted text-muted-foreground'
                            : 'text-muted-foreground/40'
                        )}
                      >
                        {item.count} 站
                      </span>
                    </div>
                  </CommandItem>
                )
              })}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

export function UpstreamSourcesView({ allGroups }: UpstreamSourcesViewProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  // 筛选状态
  const [searchKeyword, setSearchKeyword] = useState('')
  const [wechatFilter, setWechatFilter] = useState<string>('all')
  const [selectedGroupFilter, setSelectedGroupFilter] = useState('all')
  const [channelConfigFilter, setChannelConfigFilter] = useState<
    'all' | 'configured' | 'unconfigured'
  >('all')
  const [onlyWithIncome, setOnlyWithIncome] = useState(false)
  const [onlyLowBalance, setOnlyLowBalance] = useState(false)
  const [loginFilter, setLoginFilter] = useState<'all' | 'logged_in' | 'not_logged_in'>('all')

  // 批量选择与删除状态
  const [isBatchMode, setIsBatchMode] = useState(false)
  const [selectedBaseUrls, setSelectedBaseUrls] = useState<Set<string>>(new Set())
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)
  const [targetsToDelete, setTargetsToDelete] = useState<UpstreamSourceDTO[]>([])
  const [deleteCascadeChannels, setDeleteCascadeChannels] = useState(true)
  const [isDeleting, setIsDeleting] = useState(false)

  // 弹窗状态
  const [selectedSource, setSelectedSource] =
    useState<UpstreamSourceDTO | null>(null)
  const [dialogOpen, setDialogOpen] = useState(false)
  const [domainGroupsSource, setDomainGroupsSource] =
    useState<UpstreamSourceDTO | null>(null)
  const [domainGroupsOpen, setDomainGroupsOpen] = useState(false)
  const [syncingAllAlerts, setSyncingAllAlerts] = useState(false)

  // 左右分栏工作台状态（与通用日志 API 地址悬停面板完全同构）
  const [activeBaseUrl, setActiveBaseUrl] = useState<string>('')
  const [apiAddressSortField, setApiAddressSortField] = useState<
    'today' | 'margin' | 'total' | 'balance'
  >('balance')
  const [apiAddressSortOrder, setApiAddressSortOrder] = useState<
    'desc' | 'asc'
  >('desc')
  const [isProbingAllBalances, setIsProbingAllBalances] = useState(false)
  const [isSyncingAllGroups, setIsSyncingAllGroups] = useState(false)

  // 拉取来源数据
  const { data: sourcesData, isLoading } = useQuery({
    queryKey: ['channel-sources-list'],
    queryFn: async () => {
      const data = await getChannelSources()
      return data || []
    },
    staleTime: 60 * 1000,
  })

  // 拉取各 API 地址的当天与历史总计消耗（无参命中后端内存预热缓存，0ms 极速响应）
  const { data: apiAddressesData } = useQuery({
    queryKey: ['channel-api-addresses'],
    queryFn: async () => {
      try {
        const res = await getChannelApiAddresses()
        return Array.isArray(res?.data) ? res.data : []
      } catch {
        return []
      }
    },
    staleTime: 60 * 1000,
  })

  const sources = Array.isArray(sourcesData) ? sourcesData : []

  // 站点多维度健康与配置统计（已配/未配/已登录/未登录/有收入/余额低）
  const sourceStats = useMemo(() => {
    let configured = 0
    let unconfigured = 0
    let loggedIn = 0
    let notLoggedIn = 0
    let withIncome = 0
    let lowBalance = 0

    for (const s of sources) {
      if ((s.channel_count ?? 0) > 0) {
        configured++
      } else {
        unconfigured++
      }

      const norm = (s.display_base_url || s.base_url || '').toLowerCase()
      const isSelf =
        s.upstream_platform === 'internal' ||
        s.upstream_platform === 'official' ||
        norm.includes('147.124.216.251') ||
        norm.includes('127.0.0.1') ||
        norm.includes('localhost') ||
        norm.includes('googleapis.com')
      const isLogged =
        isSelf ||
        (typeof s.upstream_balance === 'number' &&
          Number.isFinite(s.upstream_balance)) ||
        (Boolean(s.upstream_access_token) && (s.upstream_updated_at ?? 0) > 0)

      if (isLogged) {
        loggedIn++
      } else {
        notLoggedIn++
      }

      if ((s.today_income ?? 0) > 0) {
        withIncome++
      }

      if (
        !isSelf &&
        typeof s.upstream_balance === 'number' &&
        Number.isFinite(s.upstream_balance) &&
        s.upstream_balance < 20
      ) {
        lowBalance++
      }
    }
    return {
      total: sources.length,
      configured,
      unconfigured,
      loggedIn,
      notLoggedIn,
      withIncome,
      lowBalance,
    }
  }, [sources])

  // 微信标记统计与去重列表
  const wechatStats = useMemo(() => {
    let setCount = 0
    let unsetCount = 0
    const nameMap = new Map<string, number>()
    for (const s of sources) {
      const name = (s.wechat_name || '').trim()
      if (name) {
        setCount++
        nameMap.set(name, (nameMap.get(name) || 0) + 1)
      } else {
        unsetCount++
      }
    }
    const wechatNames = Array.from(nameMap.entries())
      .map(([name, count]) => ({ name, count }))
      .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name))
    return {
      setCount,
      unsetCount,
      wechatNames,
    }
  }, [sources])

  // 当前激活的筛选条件计数
  const activeFiltersCount = useMemo(() => {
    let count = 0
    if (searchKeyword.trim()) count++
    if (wechatFilter !== 'all') count++
    if (selectedGroupFilter !== 'all') count++
    if (channelConfigFilter !== 'all') count++
    if (loginFilter !== 'all') count++
    if (onlyWithIncome) count++
    if (onlyLowBalance) count++
    return count
  }, [
    searchKeyword,
    wechatFilter,
    selectedGroupFilter,
    channelConfigFilter,
    loginFilter,
    onlyWithIncome,
    onlyLowBalance,
  ])

  // 一键重置所有筛选
  const handleResetFilters = useCallback(() => {
    setSearchKeyword('')
    setWechatFilter('all')
    setSelectedGroupFilter('all')
    setChannelConfigFilter('all')
    setLoginFilter('all')
    setOnlyWithIncome(false)
    setOnlyLowBalance(false)
  }, [])

  // 分组统计与智能排序（优先按关联站点数及今日收入排序）
  const groupFilterOptions = useMemo(() => {
    const map = new Map<
      string,
      { count: number; income: number; channelCount: number }
    >()

    for (const s of sources) {
      const groups = Array.isArray(s.groups) ? s.groups : []
      for (const g of groups) {
        if (!g) continue
        const curr = map.get(g) || { count: 0, income: 0, channelCount: 0 }
        curr.count += 1
        curr.income += s.group_incomes?.[g]?.today_income || 0
        curr.channelCount += s.group_channel_counts?.[g] || 0
        map.set(g, curr)
      }
    }

    for (const g of allGroups) {
      if (!g || map.has(g)) continue
      map.set(g, { count: 0, income: 0, channelCount: 0 })
    }

    const list: GroupStatItem[] = Array.from(map.entries()).map(
      ([name, stat]) => ({
        name,
        count: stat.count,
        income: stat.income,
        channelCount: stat.channelCount,
      })
    )

    list.sort((a, b) => {
      if (b.count !== a.count) return b.count - a.count
      if (b.income !== a.income) return b.income - a.income
      return a.name.localeCompare(b.name)
    })

    return list
  }, [sources, allGroups])

  const sourceByBaseUrl = useMemo(() => {
    const map = new Map<string, UpstreamSourceDTO>()
    for (const s of sources) {
      map.set((s.base_url || '').trim().toLowerCase().replace(/\/+$/, ''), s)
      map.set(
        (s.display_base_url || '').trim().toLowerCase().replace(/\/+$/, ''),
        s
      )
      if (Array.isArray(s.merged_base_urls)) {
        for (const u of s.merged_base_urls) {
          const norm = (u || '').trim().toLowerCase().replace(/\/+$/, '')
          if (norm) map.set(norm, s)
        }
      }
    }
    return map
  }, [sources])

  const apiQuotaByBaseUrl = useMemo(() => {
    const map = new Map<string, { quota: number; total_quota: number }>()
    const list = Array.isArray(apiAddressesData) ? apiAddressesData : []
    for (const item of list) {
      const key = (item?.base_url || '').trim().toLowerCase().replace(/\/+$/, '')
      if (key) {
        map.set(key, {
          quota:
            item.today_quota && item.today_quota > 0
              ? item.today_quota
              : item.period_quota || 0,
          total_quota: item.used_quota || 0,
        })
      }
    }
    return map
  }, [apiAddressesData])

  const getAggregatedSourceQuota = useCallback(
    (src: UpstreamSourceDTO) => {
      const urls =
        Array.isArray(src.merged_base_urls) && src.merged_base_urls.length > 0
          ? src.merged_base_urls
          : [src.display_base_url || src.base_url]
      const seen = new Set<string>()
      let todaySum = 0
      let totalSum = 0
      let matchedAny = false
      for (const u of urls) {
        const key = (u || '').trim().toLowerCase().replace(/\/+$/, '')
        if (!key || seen.has(key)) continue
        seen.add(key)
        const q = apiQuotaByBaseUrl.get(key)
        if (q) {
          matchedAny = true
          todaySum += q.quota || 0
          totalSum += q.total_quota || 0
        }
      }
      return {
        todayQuota: matchedAny ? todaySum : (src.today_quota ?? 0),
        totalQuota: matchedAny ? totalSum : (src.today_quota ?? 0),
      }
    },
    [apiQuotaByBaseUrl]
  )

  const handleProbeAllUpstreamBalances = useCallback(
    async (e: React.MouseEvent) => {
      e.preventDefault()
      e.stopPropagation()
      if (isProbingAllBalances) return
      setIsProbingAllBalances(true)
      try {
        const res = await probeAllUpstreamSources(false)
        toast.success(
          res.message ||
            `已刷新全部上游实时余额（更新 ${res.data?.updated ?? 0}/${res.data?.total ?? 0} 个站点）`
        )
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: ['channel-sources-list'] }),
          queryClient.invalidateQueries({
            queryKey: ['channel-api-addresses'],
          }),
        ])
      } catch {
        toast.error('批量刷新上游余额失败')
      } finally {
        setIsProbingAllBalances(false)
      }
    },
    [isProbingAllBalances, queryClient]
  )

  const handleSyncAllUpstreamGroups = useCallback(
    async (e: React.MouseEvent) => {
      e.preventDefault()
      e.stopPropagation()
      if (isSyncingAllGroups) return
      setIsSyncingAllGroups(true)
      try {
        const res = await syncAllUpstreamSourceGroups(true)
        toast.success(
          res.message ||
            `已同步 ${res.data?.synced ?? 0} 个站点分组倍率，新增 ${res.data?.created_keys ?? 0} 个专属 Key`
        )
        await queryClient.invalidateQueries({
          queryKey: ['channel-sources-list'],
        })
      } catch {
        toast.error('批量拉取上游分组倍率失败')
      } finally {
        setIsSyncingAllGroups(false)
      }
    },
    [isSyncingAllGroups, queryClient]
  )

  const sourcesWithRatioAlerts = useMemo(() => {
    return sources.filter(
      (s) =>
        Array.isArray(s.ratio_change_alerts) &&
        s.ratio_change_alerts.some((a) => !a.acknowledged)
    )
  }, [sources])

  const getEffectiveMarginValue = useCallback(
    (src: UpstreamSourceDTO): number | null => {
      const normalizedKey = (src.display_base_url || src.base_url || '')
        .trim()
        .toLowerCase()
      const isSelfPool =
        src.upstream_platform === 'internal' ||
        normalizedKey.includes('147.124.216.251') ||
        normalizedKey.includes('127.0.0.1') ||
        normalizedKey.includes('localhost')
      if (isSelfPool) return 100
      if (
        (src.today_income ?? 0) > 0 &&
        typeof src.today_gross_margin === 'number' &&
        Number.isFinite(src.today_gross_margin)
      ) {
        return src.today_gross_margin
      }
      if (
        typeof src.configured_gross_margin === 'number' &&
        Number.isFinite(src.configured_gross_margin)
      ) {
        return src.configured_gross_margin
      }
      return null
    },
    []
  )

  // 过滤数据
  const filteredSources = useMemo(() => {
    return sources.filter((s) => {
      if (searchKeyword.trim()) {
        const kw = searchKeyword.trim().toLowerCase()
        const mergedMatch = Array.isArray(s.merged_base_urls)
          ? s.merged_base_urls.some((u) => u.toLowerCase().includes(kw))
          : false
        const urlMatch =
          s.base_url.toLowerCase().includes(kw) ||
          s.display_base_url.toLowerCase().includes(kw) ||
          mergedMatch ||
          (s.dashboard_url || '').toLowerCase().includes(kw) ||
          (s.upstream_username || '').toLowerCase().includes(kw)
        const wechatMatch = (s.wechat_name || '').toLowerCase().includes(kw)
        const groupMatch = s.groups.some((g) => g.toLowerCase().includes(kw))
        const modelMatch = s.models.some((m) => m.toLowerCase().includes(kw))
        if (!urlMatch && !wechatMatch && !groupMatch && !modelMatch)
          return false
      }

      if (wechatFilter === 'set') {
        if (!s.wechat_name || !s.wechat_name.trim()) return false
      } else if (wechatFilter === 'unset') {
        if (s.wechat_name && s.wechat_name.trim()) return false
      } else if (wechatFilter !== 'all') {
        if ((s.wechat_name || '').trim() !== wechatFilter) return false
      }

      if (
        selectedGroupFilter !== 'all' &&
        !s.groups.includes(selectedGroupFilter)
      ) {
        return false
      }

      if (
        channelConfigFilter === 'configured' &&
        (s.channel_count ?? 0) <= 0
      ) {
        return false
      }
      if (
        channelConfigFilter === 'unconfigured' &&
        (s.channel_count ?? 0) > 0
      ) {
        return false
      }

      if (onlyWithIncome && (!s.today_income || s.today_income <= 0)) {
        return false
      }

      if (onlyLowBalance) {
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
        if (
          typeof s.upstream_balance !== 'number' ||
          !Number.isFinite(s.upstream_balance) ||
          s.upstream_balance >= 20
        ) {
          return false
        }
      }

      if (loginFilter !== 'all') {
        const key = (s.display_base_url || s.base_url || '').toLowerCase()
        const isSelf =
          s.upstream_platform === 'internal' ||
          s.upstream_platform === 'official' ||
          key.includes('147.124.216.251') ||
          key.includes('127.0.0.1') ||
          key.includes('localhost') ||
          key.includes('googleapis.com')
        const isLogged =
          isSelf ||
          (typeof s.upstream_balance === 'number' && Number.isFinite(s.upstream_balance)) ||
          (Boolean(s.upstream_access_token) && (s.upstream_updated_at ?? 0) > 0)
        if (loginFilter === 'logged_in' && !isLogged) return false
        if (loginFilter === 'not_logged_in' && isLogged) return false
      }

      return true
    })
  }, [
    sources,
    searchKeyword,
    wechatFilter,
    selectedGroupFilter,
    channelConfigFilter,
    onlyWithIncome,
    onlyLowBalance,
    loginFilter,
  ])

  // 左右分栏工作台的排序后来源列表（支持按当天/利润率/余额/总计升降序）
  const workbenchSources = useMemo(() => {
    const items = [...filteredSources]
    items.sort((a, b) => {
      const qA = getAggregatedSourceQuota(a)
      const qB = getAggregatedSourceQuota(b)
      const todayA = qA.todayQuota
      const todayB = qB.todayQuota
      const totalA = qA.totalQuota
      const totalB = qB.totalQuota

      if (apiAddressSortField === 'margin') {
        const mA = getEffectiveMarginValue(a)
        const mB = getEffectiveMarginValue(b)
        const hasMA = mA !== null
        const hasMB = mB !== null
        if (hasMA !== hasMB) return hasMA ? -1 : 1
        if (mA !== null && mB !== null && mB !== mA) {
          return apiAddressSortOrder === 'desc' ? mB - mA : mA - mB
        }
      } else if (apiAddressSortField === 'balance') {
        const hasBalA =
          a.upstream_balance !== undefined && a.upstream_balance !== null
        const hasBalB =
          b.upstream_balance !== undefined && b.upstream_balance !== null
        if (hasBalA !== hasBalB) {
          return hasBalA ? -1 : 1
        }
        const balA = a.upstream_balance ?? 0
        const balB = b.upstream_balance ?? 0
        if (balB !== balA) {
          return apiAddressSortOrder === 'desc' ? balB - balA : balA - balB
        }
      } else if (apiAddressSortField === 'total') {
        if (totalB !== totalA) {
          return apiAddressSortOrder === 'desc'
            ? totalB - totalA
            : totalA - totalB
        }
      } else {
        if (todayB !== todayA) {
          return apiAddressSortOrder === 'desc'
            ? todayB - todayA
            : todayA - todayB
        }
      }
      if (todayB !== todayA) return todayB - todayA
      if (totalB !== totalA) return totalB - totalA
      return a.display_base_url.localeCompare(b.display_base_url)
    })
    return items
  }, [
    filteredSources,
    getAggregatedSourceQuota,
    getEffectiveMarginValue,
    apiAddressSortField,
    apiAddressSortOrder,
  ])

  // 打开单站点删除对话框
  const handleOpenSingleDelete = useCallback((src: UpstreamSourceDTO) => {
    setTargetsToDelete([src])
    setDeleteCascadeChannels(true)
    setDeleteConfirmOpen(true)
  }, [])

  // 打开批量删除对话框
  const handleOpenBatchDelete = useCallback(() => {
    const list = workbenchSources.filter((s) =>
      selectedBaseUrls.has(s.base_url)
    )
    if (list.length === 0) {
      toast.warning('请先勾选需要删除的站点')
      return
    }
    setTargetsToDelete(list)
    setDeleteCascadeChannels(true)
    setDeleteConfirmOpen(true)
  }, [workbenchSources, selectedBaseUrls])

  // 执行删除操作
  const handleConfirmDelete = async () => {
    if (targetsToDelete.length === 0) return
    setIsDeleting(true)
    try {
      const urlSet = new Set<string>()
      const channelIdSet = new Set<number>()

      for (const tgt of targetsToDelete) {
        if (tgt.base_url) urlSet.add(tgt.base_url)
        if (tgt.display_base_url) urlSet.add(tgt.display_base_url)
        if (Array.isArray(tgt.merged_base_urls)) {
          tgt.merged_base_urls.forEach((u) => u && urlSet.add(u))
        }
        if (Array.isArray(tgt.channel_ids)) {
          tgt.channel_ids.forEach((id) => channelIdSet.add(id))
        }
      }

      const urls = Array.from(urlSet)
      const channelIds = Array.from(channelIdSet)

      const res = await deleteChannelSources({
        baseUrls: urls,
        channelIds,
        deleteChannels: deleteCascadeChannels,
      })

      toast.success(
        res.message ||
          `已成功彻底删除 ${targetsToDelete.length} 个站点档案`
      )

      // 清除已选列表中被删除的项
      setSelectedBaseUrls((prev) => {
        const next = new Set(prev)
        urls.forEach((u) => next.delete(u))
        return next
      })

      // 如果当前工作台正好选中的是被删除的站点，置空切换
      if (
        effectiveActiveBaseUrl &&
        urls.some(
          (u) =>
            u.toLowerCase() === effectiveActiveBaseUrl.toLowerCase() ||
            effectiveActiveBaseUrl.toLowerCase().includes(u.toLowerCase())
        )
      ) {
        setActiveBaseUrl('')
      }

      setDeleteConfirmOpen(false)
      setTargetsToDelete([])

      // 刷新数据（来源列表与渠道列表）
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['channel-sources-list'] }),
        queryClient.invalidateQueries({ queryKey: ['channels'] }),
        queryClient.invalidateQueries({ queryKey: ['channel-api-addresses'] }),
      ])
    } catch (err: any) {
      toast.error(err?.message || '删除失败，请稍后重试')
    } finally {
      setIsDeleting(false)
    }
  }

  // 批量模式切换单项选择
  const toggleSelectUrl = useCallback((url: string) => {
    setSelectedBaseUrls((prev) => {
      const next = new Set(prev)
      if (next.has(url)) {
        next.delete(url)
      } else {
        next.add(url)
      }
      return next
    })
  }, [])

  // 全选/全不选当前筛选出来的站点
  const toggleSelectAll = useCallback(() => {
    const currentAllUrls = workbenchSources.map((s) => s.base_url)
    const isAllSelected =
      currentAllUrls.length > 0 &&
      currentAllUrls.every((u) => selectedBaseUrls.has(u))
    if (isAllSelected) {
      setSelectedBaseUrls((prev) => {
        const next = new Set(prev)
        currentAllUrls.forEach((u) => next.delete(u))
        return next
      })
    } else {
      setSelectedBaseUrls((prev) => {
        const next = new Set(prev)
        currentAllUrls.forEach((u) => next.add(u))
        return next
      })
    }
  }, [workbenchSources, selectedBaseUrls])

  const effectiveActiveSource = useMemo(() => {
    if (activeBaseUrl) {
      const normalized = activeBaseUrl.trim().toLowerCase().replace(/\/+$/, '')
      const matched = sourceByBaseUrl.get(normalized)
      if (matched) return matched
    }
    return workbenchSources[0] || sources[0] || null
  }, [activeBaseUrl, sourceByBaseUrl, workbenchSources, sources])

  const effectiveActiveBaseUrl =
    effectiveActiveSource?.display_base_url || activeBaseUrl || ''

  return (
    <div className='flex h-full min-h-0 flex-col space-y-2.5 overflow-hidden'>
      {/* 顶部固定区域：告警横幅 + 搜索筛选工具栏，在滚动时绝对固定不移动 */}
      <div className='shrink-0 space-y-2 sticky top-0 z-20 bg-background/95 backdrop-blur-xs'>
        {/* 上游分组倍率变化全局提醒横幅 */}
      {sourcesWithRatioAlerts.length > 0 && (
        <div className='rounded-lg border border-amber-500/40 bg-amber-500/10 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 shadow-2xs'>
          <div className='flex flex-wrap items-center gap-2 text-xs text-amber-800 dark:text-amber-300'>
            <AlertTriangle className='size-4 text-amber-600 shrink-0 animate-bounce' />
            <span className='font-semibold'>
              检测到 {sourcesWithRatioAlerts.length} 个上游站点分组倍率发生变化：
            </span>
            <div className='flex flex-wrap items-center gap-1.5'>
              {sourcesWithRatioAlerts.map((src) => {
                const alerts = (src.ratio_change_alerts ?? []).filter(
                  (a) => !a.acknowledged
                )
                return (
                  <button
                    key={src.base_url}
                    type='button'
                    onClick={(e) => {
                      e.stopPropagation()
                      e.preventDefault()
                      setDomainGroupsSource(src)
                      setDomainGroupsOpen(true)
                    }}
                    className='inline-flex items-center gap-1 rounded border border-amber-500/40 bg-background/85 px-2 py-0.5 font-mono text-[11px] font-medium text-amber-700 dark:text-amber-300 hover:bg-amber-500/20 active:scale-95 transition-all cursor-pointer'
                  >
                    <span>{src.display_base_url}</span>
                    <span className='rounded bg-amber-500/20 px-1 text-[10px]'>
                      {alerts.length}项变更
                    </span>
                  </button>
                )
              })}
            </div>
          </div>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={syncingAllAlerts}
            className='h-7 px-2.5 text-xs border-amber-500/40 hover:bg-amber-500/20 cursor-pointer disabled:opacity-50'
            onClick={async () => {
              if (syncingAllAlerts) return
              setSyncingAllAlerts(true)
              try {
                await Promise.all(
                  sourcesWithRatioAlerts.map((s) =>
                    ackUpstreamRatioAlerts({
                      base_url: s.base_url,
                      apply_to_local: true,
                    })
                  )
                )
                toast.success('已同步全部变更分组倍率并消除提醒')
                queryClient.invalidateQueries({
                  queryKey: ['channel-sources-list'],
                })
              } catch (err: any) {
                toast.error(err?.message || '同步倍率提醒失败')
              } finally {
                setSyncingAllAlerts(false)
              }
            }}
          >
            {syncingAllAlerts && (
              <Loader2 className='size-3 mr-1 animate-spin shrink-0' />
            )}
            一键同步新倍率并忽略全部
          </Button>
        </div>
      )}

      {/* 搜索与筛选工具条（现代化高颜值双层精致卡片） */}
      <div className='flex flex-col gap-2 rounded-xl border border-border/80 bg-card/95 p-2.5 shadow-xs backdrop-blur-sm'>
        {/* 第一行：搜索与核心维度（微信、分组）+ 导入新站点与批量管理入口 */}
        <div className='flex flex-wrap items-center justify-between gap-2.5'>
          <div className='flex flex-wrap items-center gap-2 flex-1 min-w-[280px]'>
            {/* 搜索框：宽度适中舒展，完整展示提示词不被截断 */}
            <div className='relative w-80 xl:w-96'>
              <Search className='absolute left-2.5 top-1/2 -translate-y-1/2 size-3.5 text-muted-foreground' />
              <Input
                placeholder={t(
                  'Search address, account, WeChat, group or model...',
                  '搜索来源地址、账号、微信、分组或模型...'
                )}
                value={searchKeyword}
                onChange={(e) => setSearchKeyword(e.target.value)}
                className='h-8 pl-8 pr-7 text-xs bg-background/80 focus-visible:ring-1'
              />
              {searchKeyword && (
                <button
                  type='button'
                  onClick={() => setSearchKeyword('')}
                  className='absolute right-2 top-1/2 -translate-y-1/2 text-muted-foreground/60 hover:text-foreground text-xs p-0.5 rounded-full hover:bg-muted cursor-pointer transition-colors'
                  title='清空搜索'
                >
                  <X className='size-3' />
                </button>
              )}
            </div>

            {/* 微信标记筛选（文字舒展绝不截断、带联系人检索与一键重置） */}
            <WechatFilterCombobox
              value={wechatFilter}
              onValueChange={setWechatFilter}
              totalCount={sources.length}
              setCount={wechatStats.setCount}
              unsetCount={wechatStats.unsetCount}
              wechatNames={wechatStats.wechatNames}
            />

            {/* 分组筛选（支持快速输入检索分组名、关联站点数及收益展示） */}
            <GroupFilterCombobox
              value={selectedGroupFilter}
              onValueChange={setSelectedGroupFilter}
              options={groupFilterOptions}
              totalSourcesCount={sources.length}
            />

            {/* 重置筛选（仅在有筛选激活时优雅展示） */}
            {activeFiltersCount > 0 && (
              <Button
                variant='ghost'
                size='sm'
                onClick={handleResetFilters}
                className='h-8 text-xs px-2.5 text-muted-foreground hover:text-foreground hover:bg-muted/70 transition-colors cursor-pointer gap-1.5'
                title='清空全部搜索与过滤条件'
              >
                <RotateCcw className='size-3 text-muted-foreground' />
                <span>重置筛选</span>
                <span className='rounded-full bg-primary/10 text-primary font-mono text-[10px] font-semibold px-1.5 py-0.2'>
                  {activeFiltersCount}
                </span>
              </Button>
            )}
          </div>

          {/* 右侧：手动导入新站点 + 批量管理站点操作入口 */}
          <div className='flex items-center gap-2 shrink-0'>
            <Button
              type='button'
              size='sm'
              onClick={() => {
                setSelectedSource(null)
                setDialogOpen(true)
              }}
              className='h-8 text-xs px-3 font-medium gap-1.5 shadow-2xs bg-violet-600 hover:bg-violet-700 text-white cursor-pointer'
              title='手动录入新的上游站点接口地址与登录账号密码'
            >
              <Plus className='size-3.5' />
              <span>导入新站点</span>
            </Button>

            <Button
              variant={isBatchMode ? 'secondary' : 'outline'}
              size='sm'
              onClick={() => {
                const nextMode = !isBatchMode
                setIsBatchMode(nextMode)
                if (!nextMode) {
                  setSelectedBaseUrls(new Set())
                }
              }}
              className={cn(
                'h-8 text-xs px-3 font-medium transition-all cursor-pointer',
                isBatchMode
                  ? 'bg-primary text-primary-foreground hover:bg-primary/90 shadow-2xs'
                  : 'hover:bg-accent'
              )}
              title={
                isBatchMode
                  ? '点击退出批量管理'
                  : '点击勾选并批量删除无用站点档案'
              }
            >
              <CheckSquare className='size-3.5 mr-1.5' />
              {isBatchMode ? '退出批量管理' : '批量管理站点'}
            </Button>
          </div>
        </div>
        </div>

        {/* 第二行：高颜值状态切片药丸栏（快速过滤已配/未配、登录有效/失效、收入、余额） */}
        <div className='flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-border/50 text-xs'>
          <div className='flex flex-wrap items-center gap-1.5'>
            <span className='text-[11px] font-medium text-muted-foreground mr-1 shrink-0'>
              快速筛选:
            </span>

            {/* 渠道配置状态分段（全部 / 已配渠道 / 未配渠道） */}
            <div className='inline-flex items-center rounded-lg bg-muted/60 p-0.5 border border-border/50 gap-0.5 shadow-2xs'>
              <button
                type='button'
                onClick={() => setChannelConfigFilter('all')}
                className={cn(
                  'px-2 py-0.5 rounded-md text-xs font-medium transition-all cursor-pointer',
                  channelConfigFilter === 'all'
                    ? 'bg-background text-foreground shadow-2xs font-semibold'
                    : 'text-muted-foreground hover:text-foreground'
                )}
              >
                全部 ({sourceStats.total})
              </button>
              <button
                type='button'
                onClick={() =>
                  setChannelConfigFilter(
                    channelConfigFilter === 'configured' ? 'all' : 'configured'
                  )
                }
                className={cn(
                  'inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium transition-all cursor-pointer',
                  channelConfigFilter === 'configured'
                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 font-semibold shadow-2xs ring-1 ring-emerald-500/30'
                    : 'text-muted-foreground hover:text-foreground'
                )}
                title='仅看已在系统渠道库中配置的站点'
              >
                <span className='size-1.5 rounded-full bg-emerald-500' />
                <span>已配渠道 ({sourceStats.configured})</span>
              </button>
              <button
                type='button'
                onClick={() =>
                  setChannelConfigFilter(
                    channelConfigFilter === 'unconfigured'
                      ? 'all'
                      : 'unconfigured'
                  )
                }
                className={cn(
                  'inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium transition-all cursor-pointer',
                  channelConfigFilter === 'unconfigured'
                    ? 'bg-primary/15 text-primary font-semibold shadow-2xs ring-1 ring-primary/30'
                    : 'text-muted-foreground hover:text-foreground'
                )}
                title='仅看尚未配置渠道的站点（便于批量选择并删除）'
              >
                <span className='size-1.5 rounded-full bg-muted-foreground/60' />
                <span>未配渠道 ({sourceStats.unconfigured})</span>
              </button>
            </div>

            {/* 分隔线 */}
            <div className='h-4 w-px bg-border/60 mx-1 shrink-0' />

            {/* 登录状态分段 */}
            <div className='inline-flex items-center rounded-lg bg-muted/60 p-0.5 border border-border/50 gap-0.5 shadow-2xs'>
              <button
                type='button'
                onClick={() =>
                  setLoginFilter(
                    loginFilter === 'logged_in' ? 'all' : 'logged_in'
                  )
                }
                className={cn(
                  'inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium transition-all cursor-pointer',
                  loginFilter === 'logged_in'
                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 font-semibold shadow-2xs ring-1 ring-emerald-500/30'
                    : 'text-muted-foreground hover:text-foreground'
                )}
                title='仅看已成功登录且凭证有效的站点'
              >
                <ShieldCheck className='size-3 text-emerald-600' />
                <span>已登录 ({sourceStats.loggedIn})</span>
              </button>
              <button
                type='button'
                onClick={() =>
                  setLoginFilter(
                    loginFilter === 'not_logged_in' ? 'all' : 'not_logged_in'
                  )
                }
                className={cn(
                  'inline-flex items-center gap-1 px-2 py-0.5 rounded-md text-xs font-medium transition-all cursor-pointer',
                  loginFilter === 'not_logged_in'
                    ? 'bg-rose-500/15 text-rose-700 dark:text-rose-300 font-semibold shadow-2xs ring-1 ring-rose-500/30'
                    : 'text-muted-foreground hover:text-foreground'
                )}
                title='仅看未登录或登录凭证失效的站点'
              >
                <span className='size-1.5 rounded-full bg-rose-500' />
                <span>未登录/失效 ({sourceStats.notLoggedIn})</span>
              </button>
            </div>

            {/* 分隔线 */}
            <div className='h-4 w-px bg-border/60 mx-1 shrink-0' />

            {/* 今日有收入 */}
            <button
              type='button'
              onClick={() => setOnlyWithIncome(!onlyWithIncome)}
              className={cn(
                'inline-flex items-center gap-1 px-2.5 py-0.5 rounded-lg text-xs font-medium transition-all cursor-pointer border shadow-2xs',
                onlyWithIncome
                  ? 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30 font-semibold ring-1 ring-amber-500/30'
                  : 'bg-background/60 text-muted-foreground border-border/50 hover:text-foreground hover:bg-muted/40'
              )}
              title='仅看当天产生了调用金额收入的站点'
            >
              <DollarSign className='size-3 text-amber-600' />
              <span>今日有收入 ({sourceStats.withIncome})</span>
            </button>

            {/* 余额不足告警 */}
            <button
              type='button'
              onClick={() => setOnlyLowBalance(!onlyLowBalance)}
              className={cn(
                'inline-flex items-center gap-1 px-2.5 py-0.5 rounded-lg text-xs font-medium transition-all cursor-pointer border shadow-2xs',
                onlyLowBalance
                  ? 'bg-rose-500/15 text-rose-700 dark:text-rose-300 border-rose-500/30 font-semibold ring-1 ring-rose-500/30'
                  : 'bg-background/60 text-rose-600/80 border-rose-200/50 hover:text-rose-600 hover:bg-rose-500/10 dark:border-rose-900/50 dark:text-rose-400'
              )}
              title='仅看余额低于 $20 的上游站点'
            >
              <AlertTriangle className='size-3 text-rose-500' />
              <span>余额不足 &lt;$20 ({sourceStats.lowBalance})</span>
            </button>
          </div>

          {/* 右侧展示当前匹配数量 */}
          <div className='text-[11px] text-muted-foreground font-mono shrink-0'>
            已匹配{' '}
            <span className='font-semibold text-foreground font-mono'>
              {workbenchSources.length}
            </span>{' '}
            / {sourceStats.total} 个站点
          </div>
        </div>
      </div>

      {/* 左右分栏：充满视口剩余空间，内部独立滚动 */}
      <div className='flex-1 min-h-0 grid grid-cols-1 xl:grid-cols-12 gap-3 items-stretch overflow-hidden pb-1'>
        {/* 左侧：全部 API 地址列表（支持一键刷新全部余额、按当天/余额/总计排序、悬浮/点击联动右侧） */}
        <div className='xl:col-span-7 flex flex-col h-full min-h-0 rounded-xl border bg-card shadow-xs overflow-hidden'>
          {/* 顶部栏：全部 API 地址 + 刷新 + 利润率/当天/余额/总计排序 */}
          <div className='flex w-full items-center justify-between gap-2 border-b border-primary/15 bg-primary/[0.04] px-3 py-2'>
            <div className='flex items-center gap-1.5 min-w-0'>
              <span className='text-xs font-semibold text-foreground truncate'>
                {t('All API Addresses', '全部 API 地址')}
              </span>
              <span className='rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[10px] font-medium text-primary shrink-0'>
                {workbenchSources.length} {t('Addresses', '个')}
              </span>
              <button
                type='button'
                disabled={isProbingAllBalances}
                onClick={handleProbeAllUpstreamBalances}
                title='一键刷新所有已配置上游账号/令牌的实时余额'
                className={cn(
                  'inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium transition-colors shrink-0 cursor-pointer',
                  isProbingAllBalances
                    ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 opacity-80'
                    : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-500/20'
                )}
              >
                <RefreshCw
                  className={cn(
                    'size-2.5',
                    isProbingAllBalances && 'animate-spin'
                  )}
                />
                <span>{isProbingAllBalances ? '刷新中' : '刷新'}</span>
              </button>
              <button
                type='button'
                disabled={isSyncingAllGroups}
                onClick={handleSyncAllUpstreamGroups}
                title='一键拉取全部上游站点的分组与分组倍率，并自动生成缺失分组的 API Key'
                className={cn(
                  'inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium transition-colors shrink-0 cursor-pointer',
                  isSyncingAllGroups
                    ? 'border-violet-500/40 bg-violet-500/15 text-violet-700 dark:text-violet-300 opacity-80'
                    : 'border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-300 hover:bg-violet-500/20'
                )}
              >
                <KeyRound
                  className={cn(
                    'size-2.5',
                    isSyncingAllGroups && 'animate-spin'
                  )}
                />
                <span>
                  {isSyncingAllGroups ? '拉取分组中' : '拉取分组&Key'}
                </span>
              </button>
            </div>

            <div className='flex items-center gap-1.5 shrink-0'>
              <button
                type='button'
                onClick={() => {
                  if (apiAddressSortField === 'margin') {
                    setApiAddressSortOrder((prev) =>
                      prev === 'desc' ? 'asc' : 'desc'
                    )
                  } else {
                    setApiAddressSortField('margin')
                    setApiAddressSortOrder('desc')
                  }
                }}
                className={cn(
                  'inline-flex w-[92px] justify-center items-center gap-0.5 rounded px-1.5 py-0.5 font-mono text-[10px] transition-colors cursor-pointer border',
                  apiAddressSortField === 'margin'
                    ? 'bg-teal-500/15 text-teal-700 dark:text-teal-300 border-teal-500/30 font-semibold'
                    : 'bg-background/60 text-muted-foreground border-border/50 hover:text-foreground'
                )}
                title='点击按当天利润率升/降序排列'
              >
                <span>利润率</span>
                <span>
                  {apiAddressSortField === 'margin'
                    ? apiAddressSortOrder === 'desc'
                      ? '↓'
                      : '↑'
                    : '↕'}
                </span>
              </button>
              <button
                type='button'
                onClick={() => {
                  if (apiAddressSortField === 'today') {
                    setApiAddressSortOrder((prev) =>
                      prev === 'desc' ? 'asc' : 'desc'
                    )
                  } else {
                    setApiAddressSortField('today')
                    setApiAddressSortOrder('desc')
                  }
                }}
                className={cn(
                  'inline-flex w-[112px] justify-center items-center gap-0.5 rounded px-1.5 py-0.5 font-mono text-[10px] transition-colors cursor-pointer border',
                  apiAddressSortField === 'today'
                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30 font-semibold'
                    : 'bg-background/60 text-muted-foreground border-border/50 hover:text-foreground'
                )}
                title='点击按当天金额升/降序排列'
              >
                <span>当天排序</span>
                <span>
                  {apiAddressSortField === 'today'
                    ? apiAddressSortOrder === 'desc'
                      ? '↓'
                      : '↑'
                    : '↕'}
                </span>
              </button>
              <button
                type='button'
                onClick={() => {
                  if (apiAddressSortField === 'balance') {
                    setApiAddressSortOrder((prev) =>
                      prev === 'desc' ? 'asc' : 'desc'
                    )
                  } else {
                    setApiAddressSortField('balance')
                    setApiAddressSortOrder('desc')
                  }
                }}
                className={cn(
                  'inline-flex w-[100px] justify-center items-center gap-0.5 rounded px-1.5 py-0.5 font-mono text-[10px] transition-colors cursor-pointer border',
                  apiAddressSortField === 'balance'
                    ? 'bg-sky-500/15 text-sky-700 dark:text-sky-300 border-sky-500/30 font-semibold'
                    : 'bg-background/60 text-muted-foreground border-border/50 hover:text-foreground'
                )}
                title='点击按上游剩余余额升/降序排列'
              >
                <span>余额排序</span>
                <span>
                  {apiAddressSortField === 'balance'
                    ? apiAddressSortOrder === 'desc'
                      ? '↓'
                      : '↑'
                    : '↕'}
                </span>
              </button>
              <button
                type='button'
                onClick={() => {
                  if (apiAddressSortField === 'total') {
                    setApiAddressSortOrder((prev) =>
                      prev === 'desc' ? 'asc' : 'desc'
                    )
                  } else {
                    setApiAddressSortField('total')
                    setApiAddressSortOrder('desc')
                  }
                }}
                className={cn(
                  'inline-flex w-[128px] justify-center items-center gap-0.5 rounded px-1.5 py-0.5 font-mono text-[10px] transition-colors cursor-pointer border',
                  apiAddressSortField === 'total'
                    ? 'bg-violet-500/15 text-violet-700 dark:text-violet-300 border-violet-500/30 font-semibold'
                    : 'bg-background/60 text-muted-foreground border-border/50 hover:text-foreground'
                )}
                title='点击按总计金额升/降序排列'
              >
                <span>总计排序</span>
                <span>
                  {apiAddressSortField === 'total'
                    ? apiAddressSortOrder === 'desc'
                      ? '↓'
                      : '↑'
                    : '↕'}
                </span>
              </button>
            </div>
          </div>

          {/* 批量管理操作条（激活批量模式时显示） */}
          {isBatchMode && (
            <div className='flex items-center justify-between border-b bg-muted/60 px-3 py-1.5 text-xs text-muted-foreground'>
              <div className='flex items-center gap-2'>
                <Checkbox
                  checked={
                    workbenchSources.length > 0 &&
                    workbenchSources.every((s) => selectedBaseUrls.has(s.base_url))
                  }
                  onCheckedChange={toggleSelectAll}
                  aria-label='全选当前站点'
                />
                <span className='font-medium text-foreground'>
                  全选当前筛选的 {workbenchSources.length} 个站点
                </span>
                <span className='rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[11px] font-semibold text-primary'>
                  已选 {selectedBaseUrls.size} 个
                </span>
              </div>
              <div className='flex items-center gap-2'>
                {selectedBaseUrls.size > 0 && (
                  <Button
                    variant='ghost'
                    size='sm'
                    className='h-7 text-xs px-2 text-muted-foreground hover:text-foreground cursor-pointer'
                    onClick={() => setSelectedBaseUrls(new Set())}
                  >
                    取消选择
                  </Button>
                )}
                <Button
                  variant='destructive'
                  size='sm'
                  disabled={selectedBaseUrls.size === 0}
                  onClick={handleOpenBatchDelete}
                  className='h-7 text-xs gap-1 font-medium cursor-pointer'
                >
                  <Trash2 className='size-3.5' />
                  <span>批量删除已选 ({selectedBaseUrls.size})</span>
                </Button>
              </div>
            </div>
          )}

          {/* 列表独立滚动区：填满左卡片高度，用户滚轮只滚动列表，顶部绝对固定 */}
          <div className='flex-1 min-h-0 overflow-y-auto p-2 space-y-1.5'>
            {isLoading ? (
              <div className='flex items-center justify-center py-16 text-xs text-muted-foreground gap-2'>
                <Loader2 className='size-4 animate-spin text-primary' />
                <span>正在加载 API 地址与来源成本...</span>
              </div>
            ) : workbenchSources.length === 0 ? (
              <div className='py-12 text-center text-xs text-muted-foreground'>
                未找到匹配的 API 地址
              </div>
            ) : (
              workbenchSources.map((src) => {
                const url = src.display_base_url
                const normalizedKey = url
                  .trim()
                  .toLowerCase()
                  .replace(/\/+$/, '')
                const { todayQuota, totalQuota } = getAggregatedSourceQuota(src)
                const mergedUrls = Array.isArray(src.merged_base_urls)
                  ? src.merged_base_urls
                  : []
                const hasToday = todayQuota > 0
                const hasTotal = totalQuota > 0
                const upstreamBal = src.upstream_balance
                const rawBal = src.upstream_raw_balance
                const discountScale = src.cost_discount_scale ?? 1
                const isScaledBalance =
                  discountScale > 0 && Math.abs(discountScale - 1) > 1e-6
                const hasBalance =
                  upstreamBal !== undefined && upstreamBal !== null
                const isSelfPool =
                  src.upstream_platform === 'internal' ||
                  normalizedKey.includes('147.124.216.251') ||
                  normalizedKey.includes('127.0.0.1') ||
                  normalizedKey.includes('localhost')
                const isOfficialGoogle =
                  src.upstream_platform === 'official' ||
                  normalizedKey === 'default' ||
                  normalizedKey.includes('googleapis.com') ||
                  normalizedKey.includes('api.openai.com') ||
                  normalizedKey.includes('api.anthropic.com')
                const isLowBalanceAlert =
                  !isSelfPool &&
                  !isOfficialGoogle &&
                  hasBalance &&
                  upstreamBal <= 0
                const isWarningBalance =
                  !isSelfPool &&
                  !isOfficialGoogle &&
                  hasBalance &&
                  upstreamBal > 0 &&
                  upstreamBal < 20
                const isSelected =
                  effectiveActiveSource?.base_url === src.base_url
                const isCheckedInBatch = selectedBaseUrls.has(src.base_url)
                const style = getFilterCardVisualStyle(
                  url,
                  src.groups?.join(' ')
                )
                const unackedAlerts = (src.ratio_change_alerts ?? []).filter(
                  (a) => !a.acknowledged
                )
                const hasLiveMargin =
                  (src.today_income ?? 0) > 0 &&
                  typeof src.today_gross_margin === 'number' &&
                  Number.isFinite(src.today_gross_margin)
                const marginVal = isSelfPool
                  ? 100
                  : hasLiveMargin
                    ? src.today_gross_margin!
                    : typeof src.configured_gross_margin === 'number' &&
                        Number.isFinite(src.configured_gross_margin)
                      ? src.configured_gross_margin
                      : null

                const isLoggedIn =
                  isSelfPool ||
                  isOfficialGoogle ||
                  hasBalance ||
                  (Boolean(src.upstream_access_token) && (src.upstream_updated_at ?? 0) > 0)

                return (
                  <div
                    key={src.base_url}
                    onMouseEnter={() => {
                      if (!isBatchMode) setActiveBaseUrl(url)
                    }}
                    onClick={() => {
                      if (isBatchMode) {
                        toggleSelectUrl(src.base_url)
                      } else {
                        setActiveBaseUrl(url)
                      }
                    }}
                    className={cn(
                      'group flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 transition-all cursor-pointer',
                      isLowBalanceAlert
                        ? 'bg-rose-500/[0.08] border-rose-500/40 shadow-[0_0_0_1px_rgba(244,63,94,0.15)]'
                        : style.rowBg,
                      isSelected &&
                        'ring-2 ring-primary/50 border-primary/50 bg-primary/[0.06]',
                      isBatchMode &&
                        isCheckedInBatch &&
                        'ring-2 ring-primary/70 border-primary/60 bg-primary/10'
                    )}
                  >
                    <div className='flex min-w-0 flex-1 items-center gap-2 overflow-hidden'>
                      {/* 批量管理多选框 */}
                      {isBatchMode && (
                        <Checkbox
                          checked={isCheckedInBatch}
                          onCheckedChange={() => toggleSelectUrl(src.base_url)}
                          onClick={(e) => e.stopPropagation()}
                          className='mr-0.5 shrink-0'
                          aria-label={`选择 ${url}`}
                        />
                      )}

                      <span
                        onClick={(e) => {
                          e.stopPropagation()
                          setActiveBaseUrl(url)
                          setDomainGroupsSource(src)
                          setDomainGroupsOpen(true)
                        }}
                        title={
                          isLoggedIn
                            ? '🟢 已登录 / 鉴权有效（点击查看分组或重新握手）'
                            : '🔴 未登录 / 凭证失效（点击打开握手助手）'
                        }
                        className={cn(
                          'relative flex size-4 shrink-0 items-center justify-center rounded-full border transition-all cursor-pointer shadow-2xs hover:scale-115',
                          isLoggedIn
                            ? 'border-emerald-500/50 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                            : 'border-rose-500/50 bg-rose-500/15 text-rose-600 dark:text-rose-400'
                        )}
                      >
                        <span
                          className={cn(
                            'size-2 rounded-full transition-all',
                            isLoggedIn
                              ? 'bg-emerald-500 shadow-[0_0_6px_rgba(16,185,129,0.7)]'
                              : 'bg-rose-500 animate-pulse shadow-[0_0_6px_rgba(244,63,94,0.8)]'
                          )}
                        />
                        {isSelected && (
                          <span className='absolute -inset-1 rounded-full border border-primary/60' />
                        )}
                      </span>
                      <span
                        onClick={(e) => {
                          e.stopPropagation()
                          setActiveBaseUrl(url)
                          setDomainGroupsSource(src)
                          setDomainGroupsOpen(true)
                        }}
                        title={
                          mergedUrls.length > 1
                            ? `点击查看该站点全部分组倍率与自动生成的 API Key\n已合并同一站点 ${mergedUrls.length} 个地址:\n${mergedUrls.join('\n')}`
                            : `点击查看 ${url} 下所有分组、分组倍率及自动生成的 API Key`
                        }
                        className={cn(
                          'inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono text-xs font-medium min-w-0 max-w-[calc(100%-68px)] hover:ring-1 hover:ring-primary/40 transition-all',
                          isLowBalanceAlert
                            ? 'bg-rose-500/15 text-rose-700 dark:text-rose-300 border-rose-500/35'
                            : style.badgeBg
                        )}
                      >
                        <span
                          className={cn(
                            'size-1.5 shrink-0 rounded-full',
                            isLowBalanceAlert
                              ? 'bg-rose-500 animate-pulse'
                              : style.dot
                          )}
                        />
                        <span className='truncate'>{url}</span>
                        {mergedUrls.length > 1 && (
                          <span
                            className='rounded bg-background/70 px-1 py-0 text-[9px] font-semibold text-muted-foreground border border-border/50 shrink-0'
                            title={`已自动合并同一站点 ${mergedUrls.length} 个地址:\n${mergedUrls.join('\n')}`}
                          >
                            +{mergedUrls.length - 1}
                          </span>
                        )}
                        {(src.channel_count ?? 0) > 0 ? (
                          <span
                            className='rounded bg-emerald-500/15 px-1 py-0 text-[9px] font-mono font-medium text-emerald-700 dark:text-emerald-300 border border-emerald-500/25 shrink-0'
                            title={`已在渠道库中配置 ${src.channel_count} 个渠道（${src.enabled_channel_count ?? 0} 个启用）`}
                          >
                            {src.channel_count}渠
                          </span>
                        ) : (
                          <span
                            className='rounded bg-muted/60 px-1 py-0 text-[9px] font-mono font-normal text-muted-foreground/60 border border-border/40 shrink-0'
                            title='尚未在系统渠道库中配置此站点'
                          >
                            未配
                          </span>
                        )}
                        {src.created_at ? (
                          <span
                            className='rounded bg-muted/50 px-1 py-0 text-[9px] font-mono font-normal text-muted-foreground/75 border border-border/40 shrink-0'
                            title={`站点导入时间: ${formatDateTimeStr(new Date(src.created_at * (src.created_at > 1e11 ? 1 : 1000)))}`}
                          >
                            导入 {formatDateStr(new Date(src.created_at * (src.created_at > 1e11 ? 1 : 1000)))}
                          </span>
                        ) : null}
                        {unackedAlerts.length > 0 && (
                          <span
                            className='inline-flex items-center gap-0.5 rounded bg-amber-500/20 px-1 py-0 text-[9px] font-bold text-amber-700 dark:text-amber-300 border border-amber-500/40 shrink-0 animate-pulse'
                            title={`检测到 ${unackedAlerts.length} 个上游分组倍率发生变化，点击查看详情`}
                          >
                            ⚠️
                          </span>
                        )}
                      </span>

                      {/* 统一垂直对齐的快捷操作图标组 */}
                      <div className='flex items-center gap-1 shrink-0 ml-auto pr-0.5'>
                        <button
                          type='button'
                          title={
                            src.upstream_username
                              ? `🚀 一键登录控制台 (${src.upstream_username})`
                              : `🌐 打开上游站点: ${url}`
                          }
                          onClick={(e) => {
                            e.preventDefault()
                            e.stopPropagation()
                            openUpstreamOneClickLogin(src, { rawBaseUrl: url })
                          }}
                          className='inline-flex size-6 items-center justify-center rounded border border-primary/20 text-primary hover:bg-primary hover:text-primary-foreground bg-primary/10 transition-colors shrink-0 cursor-pointer'
                        >
                          <LogIn className='size-3' />
                        </button>
                        <button
                          type='button'
                          title={`删除站点档案: ${url}`}
                          onClick={(e) => {
                            e.preventDefault()
                            e.stopPropagation()
                            handleOpenSingleDelete(src)
                          }}
                          className='inline-flex size-6 items-center justify-center rounded border border-transparent text-muted-foreground/40 hover:text-rose-600 hover:border-rose-300 hover:bg-rose-500/15 transition-colors shrink-0 cursor-pointer opacity-0 group-hover:opacity-100'
                        >
                          <Trash2 className='size-3' />
                        </button>
                      </div>
                    </div>

                    <div className='flex shrink-0 items-center gap-1.5'>
                      {/* 当天利润率徽章（展示每个渠道当天的利润率） */}
                      <span
                        className={cn(
                          'inline-flex w-[92px] shrink-0 items-center justify-between gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px] tabular-nums whitespace-nowrap',
                          marginVal === null
                            ? 'bg-muted/40 text-muted-foreground/60 font-normal border-border/40'
                            : !hasLiveMargin && !isSelfPool
                              ? 'bg-indigo-500/10 text-indigo-700 dark:text-indigo-300 border-indigo-500/20 font-medium'
                              : marginVal < 0
                                ? 'bg-rose-500/20 font-bold text-rose-700 dark:text-rose-200 border-rose-500/45'
                                : marginVal < 15
                                  ? 'bg-amber-500/15 font-semibold text-amber-700 dark:text-amber-300 border-amber-500/35'
                                  : marginVal >= 40
                                    ? 'bg-emerald-500/12 font-semibold text-emerald-700 dark:text-emerald-300 border-emerald-500/25'
                                    : 'bg-teal-500/10 font-semibold text-teal-700 dark:text-teal-300 border-teal-500/25'
                        )}
                        title={
                          isSelfPool
                            ? '自有号池 / CLIProxyAPI 集群（无外采成本，毛利率 100%）'
                            : hasLiveMargin
                              ? `当天收入: $${(src.today_income ?? 0).toFixed(2)} | 预计成本: ~$${(src.today_estimated_cost ?? 0).toFixed(2)} | 当天毛利: ${(src.today_gross_profit ?? 0) >= 0 ? '+' : ''}$${(src.today_gross_profit ?? 0).toFixed(2)} (${marginVal?.toFixed(1)}%)`
                              : marginVal !== null
                                ? `今日暂无消耗，按当前分组售价与成本倍率折算预设利润率: ${marginVal.toFixed(1)}%`
                                : '暂未配置成本倍率'
                        }
                      >
                        <span className='font-sans text-[9px] opacity-80 flex items-center gap-0.5'>
                          <TrendingUp className='size-2.5 shrink-0' />
                          {hasLiveMargin || isSelfPool ? '利润' : '预设'}
                        </span>
                        <span>
                          {marginVal !== null
                            ? `${marginVal.toFixed(1)}%`
                            : '—'}
                        </span>
                      </span>

                      <span
                        className={cn(
                          'inline-flex w-[112px] shrink-0 items-center justify-between gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px] tabular-nums whitespace-nowrap',
                          hasToday
                            ? 'bg-emerald-500/10 font-semibold text-emerald-600 dark:text-emerald-400 border-emerald-500/20'
                            : 'bg-muted/60 text-muted-foreground font-normal border-border/50'
                        )}
                        title={t('Today Revenue', '当天消耗金额')}
                      >
                        <span className='font-sans text-[9px] opacity-80'>
                          {t('Today', '当天')}
                        </span>
                        <span>
                          {hasToday ? formatLogQuota(todayQuota) : '$0'}
                        </span>
                      </span>

                      <span
                        className={cn(
                          'inline-flex w-[100px] shrink-0 items-center justify-between gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px] tabular-nums whitespace-nowrap',
                          isSelfPool
                            ? 'bg-emerald-500/10 font-semibold text-emerald-700 dark:text-emerald-300 border-emerald-500/25'
                            : isOfficialGoogle
                              ? 'bg-indigo-500/10 font-semibold text-indigo-700 dark:text-indigo-300 border-indigo-500/25'
                              : !hasBalance
                                ? 'bg-muted/40 text-muted-foreground/60 font-normal border-border/40'
                                : isLowBalanceAlert
                                  ? 'bg-rose-500/20 font-bold text-rose-700 dark:text-rose-200 border-rose-500/50 shadow-2xs'
                                  : isWarningBalance
                                    ? 'bg-amber-500/15 font-semibold text-amber-700 dark:text-amber-300 border-amber-500/35'
                                    : 'bg-sky-500/10 font-semibold text-sky-700 dark:text-sky-300 border-sky-500/20'
                        )}
                        title={
                          isSelfPool
                            ? '自有号池 / CLIProxyAPI 集群（无需充值上游余额）'
                            : isOfficialGoogle
                              ? 'Google 官方直连 API（按 GCP 账单/绑卡结算）'
                              : hasBalance
                                ? isScaledBalance
                                  ? `真实余额: $${upstreamBal.toFixed(2)}（按 1:${Math.round(1 / discountScale)} 充值折算，站点账面余额 $${(rawBal ?? upstreamBal / discountScale).toFixed(2)}）`
                                  : isLowBalanceAlert
                                    ? `⚠️ 余额告警！上游账户当前真实余额仅剩: $${upstreamBal.toFixed(2)}，请及时充值`
                                    : `上游账户当前真实余额: $${upstreamBal.toFixed(2)}`
                                : '暂未探测到余额（可在右侧点“探测”或配置登录信息）'
                        }
                      >
                        <span className='font-sans text-[9px] opacity-80 flex items-center gap-0.5'>
                          {isLowBalanceAlert && (
                            <span className='size-1.5 rounded-full bg-rose-500 animate-ping' />
                          )}
                          余额
                        </span>
                        <span>
                          {isSelfPool
                            ? '自有号池'
                            : isOfficialGoogle
                              ? '官方直连'
                              : hasBalance
                                ? `$${upstreamBal.toFixed(2)}`
                                : '—'}
                        </span>
                      </span>

                      <span
                        className={cn(
                          'inline-flex w-[128px] shrink-0 items-center justify-between gap-1 rounded border px-1.5 py-0.5 font-mono text-[10px] tabular-nums whitespace-nowrap',
                          hasTotal
                            ? 'bg-violet-500/10 font-semibold text-violet-600 dark:text-violet-400 border-violet-500/20'
                            : 'bg-muted/60 text-muted-foreground font-normal border-border/50'
                        )}
                        title={t('Total Revenue', '历史总计消耗金额')}
                      >
                        <span className='font-sans text-[9px] opacity-80'>
                          {t('Total', '总计')}
                        </span>
                        <span>
                          {hasTotal ? formatLogQuota(totalQuota) : '$0'}
                        </span>
                      </span>
                    </div>
                  </div>
                )
              })
            )}
          </div>
        </div>

        {/* 右侧：当前选中/悬浮 API 地址的来源成本与分组倍率/模型单价工作台 */}
        <div className='xl:col-span-5 flex flex-col h-full min-h-0 rounded-xl border bg-card shadow-xs overflow-hidden'>
          {effectiveActiveBaseUrl ? (
            <div className='flex-1 min-h-0 overflow-y-auto'>
              <ApiAddressHoverPanel
                baseUrl={effectiveActiveBaseUrl}
                source={effectiveActiveSource || undefined}
                expandedHeight={true}
                onOpenFullConfig={(src) => {
                  setSelectedSource(src)
                  setDialogOpen(true)
                }}
                onDeleteSource={(src) => handleOpenSingleDelete(src)}
              />
            </div>
          ) : (
            <div className='flex-1 flex items-center justify-center p-8 text-center text-xs text-muted-foreground'>
              请在左侧选择或悬浮任意 API 地址以查看和配置分组成本倍率与模型单价
            </div>
          )}
        </div>
      </div>

      {/* 来源编辑弹窗 */}
      <QuickSourceDialog
        source={selectedSource}
        allGroups={allGroups}
        open={dialogOpen}
        onOpenChange={setDialogOpen}
      />

      {/* 点击域名卡片弹出：该域名下所有分组、分组倍率及自动生成 API Key 弹窗 */}
      <UpstreamDomainGroupsModal
        open={domainGroupsOpen}
        onOpenChange={setDomainGroupsOpen}
        source={domainGroupsSource}
        onUpdated={() => {
          queryClient.invalidateQueries({ queryKey: ['channel-sources-list'] })
        }}
      />

      {/* 删除站点档案二次确认弹窗 */}
      <Dialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
        <DialogContent className='max-w-md'>
          <DialogHeader>
            <DialogTitle className='flex items-center gap-2 text-rose-600'>
              <AlertTriangle className='size-5 text-rose-500' />
              确认删除上游站点档案？
            </DialogTitle>
            <DialogDescription className='pt-2 text-xs text-muted-foreground'>
              即将从来源成本库与专属配置中删除以下{' '}
              <span className='font-semibold text-foreground font-mono'>
                {targetsToDelete.length}
              </span>{' '}
              个站点。此操作无法撤销。
            </DialogDescription>
          </DialogHeader>

          <div className='max-h-48 overflow-y-auto rounded-lg border bg-muted/40 p-2.5 space-y-1.5'>
            {targetsToDelete.map((tgt) => (
              <div
                key={tgt.base_url}
                className='flex items-center justify-between gap-2 text-xs font-mono py-0.5'
              >
                <span className='truncate text-foreground font-medium' title={tgt.display_base_url}>
                  {tgt.display_base_url}
                </span>
                <span className='text-[10px] text-muted-foreground shrink-0'>
                  {(tgt.channel_count ?? 0) > 0 ? (
                    <span className='text-emerald-600 font-semibold'>
                      {tgt.channel_count} 个渠道
                    </span>
                  ) : (
                    '未配渠道'
                  )}
                </span>
              </div>
            ))}
          </div>

          <div className='rounded-lg border border-primary/30 bg-primary/5 p-2.5 text-xs text-foreground'>
            <label className='flex items-start gap-2 cursor-pointer'>
              <Checkbox
                checked={deleteCascadeChannels}
                onCheckedChange={(c) => setDeleteCascadeChannels(!!c)}
                className='mt-0.5'
              />
              <span className='leading-tight'>
                <strong className='text-rose-600 font-semibold'>彻底删除并注销渠道（推荐）：</strong>
                同时删除这些站点在系统渠道库中配置的所有 Channels 及模型能力，确保站点彻底从列表消失。
                {!deleteCascadeChannels && (
                  <span className='block text-amber-600 text-[11px] mt-1'>
                    ⚠️ 注意：若不勾选，仅删除上游凭证档案，系统渠道仍将保留，刷新后该站点依然会按渠道来源显示在列表中。
                  </span>
                )}
              </span>
            </label>
          </div>

          <DialogFooter className='gap-2 sm:gap-0'>
            <Button
              variant='outline'
              size='sm'
              disabled={isDeleting}
              onClick={() => setDeleteConfirmOpen(false)}
            >
              取消
            </Button>
            <Button
              variant='destructive'
              size='sm'
              disabled={isDeleting}
              onClick={handleConfirmDelete}
              className='gap-1.5 cursor-pointer'
            >
              {isDeleting ? (
                <>
                  <Loader2 className='size-3.5 animate-spin' />
                  <span>正在删除...</span>
                </>
              ) : (
                <>
                  <Trash2 className='size-3.5' />
                  <span>确认删除 ({targetsToDelete.length})</span>
                </>
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
