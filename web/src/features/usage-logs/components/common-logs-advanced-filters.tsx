import { useState } from 'react'
import {
  Activity,
  ChevronDown,
  ChevronUp,
  Coins,
  Database,
  Gauge,
  RotateCcw,
  SlidersHorizontal,
  TrendingUp,
  X,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'
import type { CommonLogFilters } from '../types'

interface AdvancedFiltersProps {
  filters: CommonLogFilters
  onPatchAndApply: (patch: Partial<CommonLogFilters>) => void
  onChange: <K extends keyof CommonLogFilters>(
    key: K,
    value: CommonLogFilters[K]
  ) => void
  onApply: () => void
  onKeyDown: (e: React.KeyboardEvent) => void
}

const COST_MODE_ITEMS = [
  { value: 'all', label: '全部模式' },
  { value: 'per_call', label: '按次' },
  { value: 'per_token', label: '按量' },
]

const CACHE_STATUS_ITEMS = [
  { value: 'all', label: '全部' },
  { value: 'hit', label: '有缓存命中' },
  { value: 'miss', label: '无缓存命中' },
]

const RETRY_STATUS_ITEMS = [
  { value: 'all', label: '全部' },
  { value: 'single', label: '单次直达' },
  { value: 'retried', label: '发生过重试' },
]

const STREAM_STATUS_ITEMS = [
  { value: 'all', label: '全部' },
  { value: 'eof', label: '正常 EOF/Done' },
  { value: 'client_gone', label: '客户端断开' },
  { value: 'error', label: '上游流异常' },
  { value: 'block', label: '内容拦截 (block)' },
]

const BILLING_PATH_ITEMS = [
  { value: 'all', label: '全部' },
  { value: 'usage', label: '上游 usage' },
  { value: 'local', label: 'local_count_tokens' },
  { value: 'estimated', label: '估算 estimated' },
]

export function countActiveAdvancedFilters(filters: CommonLogFilters): number {
  return [
    filters.costMode,
    filters.minMarginPct,
    filters.maxMarginPct,
    filters.minInputTokens,
    filters.maxInputTokens,
    filters.cacheStatus,
    filters.retryStatus,
    filters.streamStatus,
    filters.billingPath,
  ].filter((v) => v != null && String(v).trim() !== '').length
}

function PillButton({
  active,
  activeClass,
  idleClass,
  onClick,
  children,
}: {
  active: boolean
  activeClass: string
  idleClass?: string
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <button
      type='button'
      onClick={onClick}
      className={cn(
        'inline-flex h-7 shrink-0 items-center gap-1 rounded-full border px-2.5 text-xs font-medium whitespace-nowrap transition-all',
        active
          ? activeClass
          : idleClass ||
              'border-border/80 bg-background text-muted-foreground hover:bg-muted/60 hover:text-foreground'
      )}
    >
      {children}
    </button>
  )
}

export function CommonLogsAdvancedFilters({
  filters,
  onPatchAndApply,
  onChange,
  onApply,
  onKeyDown,
}: AdvancedFiltersProps) {
  const activeCount = countActiveAdvancedFilters(filters)
  const [open, setOpen] = useState(activeCount > 0)
  const [mobileExpanded, setMobileExpanded] = useState(false)

  const handleClearAdvanced = () => {
    onPatchAndApply({
      costMode: undefined,
      minMarginPct: undefined,
      maxMarginPct: undefined,
      minInputTokens: undefined,
      maxInputTokens: undefined,
      cacheStatus: undefined,
      retryStatus: undefined,
      streamStatus: undefined,
      billingPath: undefined,
    })
  }

  const isMarginPreset = (min?: string, max?: string) =>
    (filters.minMarginPct || '') === (min || '') &&
    (filters.maxMarginPct || '') === (max || '')

  const isTokenPreset = (min?: string, max?: string) =>
    (filters.minInputTokens || '') === (min || '') &&
    (filters.maxInputTokens || '') === (max || '')

  const toggleMarginPreset = (min?: string, max?: string) => {
    onPatchAndApply(
      isMarginPreset(min, max)
        ? { minMarginPct: undefined, maxMarginPct: undefined }
        : { minMarginPct: min, maxMarginPct: max }
    )
  }

  const toggleTokenPreset = (min?: string, max?: string) => {
    onPatchAndApply(
      isTokenPreset(min, max)
        ? { minInputTokens: undefined, maxInputTokens: undefined }
        : { minInputTokens: min, maxInputTokens: max }
    )
  }

  return (
    <div className='w-full'>
      {/* 手机端默认折叠条：避免快捷筛选占据首屏，需要时点一下展开 */}
      <button
        type='button'
        onClick={() => setMobileExpanded((v) => !v)}
        className='bg-muted/25 hover:bg-muted/40 flex w-full items-center justify-between rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors sm:hidden'
      >
        <span className='flex items-center gap-1.5'>
          <SlidersHorizontal className='text-muted-foreground h-3.5 w-3.5' />
          <span>快捷筛选</span>
          {activeCount > 0 && (
            <span className='bg-primary/15 text-primary rounded-full px-1.5 py-0.5 text-[10px] font-semibold tabular-nums'>
              {activeCount}
            </span>
          )}
        </span>
        <span className='text-muted-foreground inline-flex items-center gap-1 text-[11px]'>
          <span>{mobileExpanded ? '收起' : '展开'}</span>
          {mobileExpanded ? (
            <ChevronUp className='h-3.5 w-3.5' />
          ) : (
            <ChevronDown className='h-3.5 w-3.5' />
          )}
        </span>
      </button>

      {/* 快捷分色药丸栏（桌面端始终显示，手机端仅在展开时显示） */}
      <div
        className={cn(
          'bg-muted/25 flex flex-wrap items-center justify-between gap-1.5 rounded-lg border px-2 py-1.5 max-sm:mt-1.5 max-sm:flex-nowrap max-sm:gap-2',
          !mobileExpanded && 'max-sm:hidden'
        )}
      >
        <div className='flex flex-wrap items-center gap-1.5 max-sm:min-w-0 max-sm:flex-1 max-sm:flex-nowrap max-sm:overflow-x-auto max-sm:pb-0.5'>
          {/* 成本模式 */}
          <PillButton
            active={filters.costMode === 'per_call'}
            activeClass='border-violet-400 bg-violet-600 text-white shadow-xs dark:border-violet-500'
            idleClass='border-violet-200/80 bg-violet-50/70 text-violet-700 hover:bg-violet-100/80 dark:border-violet-900 dark:bg-violet-950/30 dark:text-violet-300'
            onClick={() =>
              onPatchAndApply({
                costMode: filters.costMode === 'per_call' ? undefined : 'per_call',
              })
            }
          >
            按次
          </PillButton>
          <PillButton
            active={filters.costMode === 'per_token'}
            activeClass='border-sky-400 bg-sky-600 text-white shadow-xs dark:border-sky-500'
            idleClass='border-sky-200/80 bg-sky-50/70 text-sky-700 hover:bg-sky-100/80 dark:border-sky-900 dark:bg-sky-950/30 dark:text-sky-300'
            onClick={() =>
              onPatchAndApply({
                costMode: filters.costMode === 'per_token' ? undefined : 'per_token',
              })
            }
          >
            按量
          </PillButton>

          <span className='bg-border mx-0.5 h-3.5 w-px' />

          {/* 利润率档位 */}
          <PillButton
            active={isMarginPreset(undefined, '0')}
            activeClass='border-rose-400 bg-rose-600 text-white shadow-xs'
            idleClass='border-rose-200/80 bg-rose-50/70 text-rose-700 hover:bg-rose-100/80 dark:border-rose-900 dark:bg-rose-950/30 dark:text-rose-300'
            onClick={() => toggleMarginPreset(undefined, '0')}
          >
            亏损 ≤0%
          </PillButton>
          <PillButton
            active={isMarginPreset('0', '20')}
            activeClass='border-amber-400 bg-amber-500 text-white shadow-xs'
            idleClass='border-amber-200/80 bg-amber-50/70 text-amber-700 hover:bg-amber-100/80 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-300'
            onClick={() => toggleMarginPreset('0', '20')}
          >
            0~20% 低毛利
          </PillButton>
          <PillButton
            active={isMarginPreset('20', '50')}
            activeClass='border-teal-400 bg-teal-600 text-white shadow-xs'
            idleClass='border-teal-200/80 bg-teal-50/70 text-teal-700 hover:bg-teal-100/80 dark:border-teal-900 dark:bg-teal-950/30 dark:text-teal-300'
            onClick={() => toggleMarginPreset('20', '50')}
          >
            20~50% 正常
          </PillButton>
          <PillButton
            active={isMarginPreset('50', undefined)}
            activeClass='border-emerald-400 bg-emerald-600 text-white shadow-xs'
            idleClass='border-emerald-200/80 bg-emerald-50/70 text-emerald-700 hover:bg-emerald-100/80 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300'
            onClick={() => toggleMarginPreset('50', undefined)}
          >
            ≥50% 高毛利
          </PillButton>

          <span className='bg-border mx-0.5 h-3.5 w-px' />

          {/* 输入规模 */}
          <PillButton
            active={isTokenPreset(undefined, '15000')}
            activeClass='border-cyan-400 bg-cyan-600 text-white shadow-xs'
            idleClass='border-cyan-200/80 bg-cyan-50/70 text-cyan-700 hover:bg-cyan-100/80 dark:border-cyan-900 dark:bg-cyan-950/30 dark:text-cyan-300'
            onClick={() => toggleTokenPreset(undefined, '15000')}
          >
            ≤15K 小请求
          </PillButton>
          <PillButton
            active={isTokenPreset('50000', undefined)}
            activeClass='border-blue-400 bg-blue-600 text-white shadow-xs'
            idleClass='border-blue-200/80 bg-blue-50/70 text-blue-700 hover:bg-blue-100/80 dark:border-blue-900 dark:bg-blue-950/30 dark:text-blue-300'
            onClick={() => toggleTokenPreset('50000', undefined)}
          >
            ≥50K 大请求
          </PillButton>

          <span className='bg-border mx-0.5 h-3.5 w-px' />

          {/* 诊断状态 */}
          <PillButton
            active={filters.retryStatus === 'retried'}
            activeClass='border-orange-400 bg-orange-500 text-white shadow-xs'
            idleClass='border-orange-200/80 bg-orange-50/70 text-orange-700 hover:bg-orange-100/80 dark:border-orange-900 dark:bg-orange-950/30 dark:text-orange-300'
            onClick={() =>
              onPatchAndApply({
                retryStatus:
                  filters.retryStatus === 'retried' ? undefined : 'retried',
              })
            }
          >
            发生重试
          </PillButton>
          <PillButton
            active={filters.cacheStatus === 'hit'}
            activeClass='border-emerald-500 bg-emerald-600 text-white shadow-xs'
            idleClass='border-emerald-200/80 bg-emerald-50/60 text-emerald-700 hover:bg-emerald-100/80 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300'
            onClick={() =>
              onPatchAndApply({
                cacheStatus: filters.cacheStatus === 'hit' ? undefined : 'hit',
              })
            }
          >
            有缓存
          </PillButton>
          <PillButton
            active={filters.streamStatus === 'client_gone'}
            activeClass='border-slate-500 bg-slate-600 text-white shadow-xs'
            idleClass='border-slate-200 bg-slate-50/80 text-slate-700 hover:bg-slate-100 dark:border-slate-800 dark:bg-slate-900/40 dark:text-slate-300'
            onClick={() =>
              onPatchAndApply({
                streamStatus:
                  filters.streamStatus === 'client_gone'
                    ? undefined
                    : 'client_gone',
              })
            }
          >
            客户端断开
          </PillButton>
          <PillButton
            active={filters.streamStatus === 'block'}
            activeClass='border-pink-500 bg-pink-600 text-white shadow-xs'
            idleClass='border-pink-200/80 bg-pink-50/70 text-pink-700 hover:bg-pink-100/80 dark:border-pink-900 dark:bg-pink-950/30 dark:text-pink-300'
            onClick={() =>
              onPatchAndApply({
                streamStatus:
                  filters.streamStatus === 'block' ? undefined : 'block',
              })
            }
          >
            内容拦截
          </PillButton>
          <PillButton
            active={filters.billingPath === 'local'}
            activeClass='border-yellow-500 bg-yellow-500 text-white shadow-xs'
            idleClass='border-yellow-200/80 bg-yellow-50/70 text-yellow-800 hover:bg-yellow-100/80 dark:border-yellow-900 dark:bg-yellow-950/30 dark:text-yellow-300'
            onClick={() =>
              onPatchAndApply({
                billingPath:
                  filters.billingPath === 'local' ? undefined : 'local',
              })
            }
          >
            local 计费
          </PillButton>
        </div>

        <div className='flex shrink-0 items-center gap-1.5'>
          {activeCount > 0 && (
            <button
              type='button'
              onClick={handleClearAdvanced}
              className='text-muted-foreground hover:text-destructive inline-flex h-7 items-center gap-1 rounded-full px-2 text-xs transition-colors'
            >
              <X className='h-3 w-3' />
              <span>清空 ({activeCount})</span>
            </button>
          )}
          <button
            type='button'
            onClick={() => setOpen((v) => !v)}
            className={cn(
              'inline-flex h-7 items-center gap-1.5 rounded-full border px-3 text-xs font-medium transition-all',
              activeCount > 0
                ? 'border-indigo-300 bg-indigo-50 text-indigo-700 shadow-xs dark:border-indigo-800 dark:bg-indigo-950/60 dark:text-indigo-300'
                : 'border-border bg-background text-foreground hover:bg-muted/70'
            )}
          >
            <SlidersHorizontal className='h-3.5 w-3.5' />
            <span>自定义区间</span>
            {activeCount > 0 && (
              <span className='inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-600 px-1 text-[10px] font-semibold text-white'>
                {activeCount}
              </span>
            )}
            {open ? (
              <ChevronUp className='h-3.5 w-3.5 opacity-70' />
            ) : (
              <ChevronDown className='h-3.5 w-3.5 opacity-70' />
            )}
          </button>
        </div>
      </div>

      {/* 展开态：分色卡片式高级筛选面板 */}
      {open && (
        <div className='bg-card/80 mt-2.5 grid grid-cols-1 gap-2.5 rounded-xl border p-3 shadow-xs md:grid-cols-2 xl:grid-cols-5'>
          {/* 卡片 1：成本模式 */}
          <div className='rounded-lg border border-violet-200/70 bg-violet-50/40 p-2.5 dark:border-violet-900/60 dark:bg-violet-950/20'>
            <div className='mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-violet-700 dark:text-violet-300'>
              <Coins className='h-3.5 w-3.5' />
              <span>成本计费模式</span>
            </div>
            <Select
              items={COST_MODE_ITEMS}
              value={filters.costMode || 'all'}
              onValueChange={(v) =>
                onPatchAndApply({
                  costMode: v && v !== 'all' ? v : undefined,
                })
              }
            >
              <SelectTrigger className='bg-background h-8 w-full text-xs'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {COST_MODE_ITEMS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>

          {/* 卡片 2：利润率百分比 */}
          <div className='rounded-lg border border-emerald-200/70 bg-emerald-50/40 p-2.5 dark:border-emerald-900/60 dark:bg-emerald-950/20'>
            <div className='mb-1.5 flex items-center justify-between text-xs font-semibold text-emerald-700 dark:text-emerald-300'>
              <span className='flex items-center gap-1.5'>
                <TrendingUp className='h-3.5 w-3.5' />
                <span>利润率区间 (%)</span>
              </span>
              <div className='flex items-center gap-1'>
                <button
                  type='button'
                  onClick={() => toggleMarginPreset('20', '50')}
                  className={cn(
                    'rounded px-1 py-0.5 text-[10px] font-medium',
                    isMarginPreset('20', '50')
                      ? 'bg-emerald-600 text-white'
                      : 'text-emerald-700 hover:bg-emerald-100 dark:text-emerald-300 dark:hover:bg-emerald-900/50'
                  )}
                >
                  20~50
                </button>
                <button
                  type='button'
                  onClick={() => toggleMarginPreset(undefined, '0')}
                  className={cn(
                    'rounded px-1 py-0.5 text-[10px] font-medium',
                    isMarginPreset(undefined, '0')
                      ? 'bg-rose-600 text-white'
                      : 'text-rose-600 hover:bg-rose-100 dark:text-rose-400 dark:hover:bg-rose-900/50'
                  )}
                >
                  ≤0
                </button>
              </div>
            </div>
            <div className='flex items-center gap-1.5'>
              <Input
                type='number'
                placeholder='最小%'
                value={filters.minMarginPct ?? ''}
                onChange={(e) =>
                  onChange('minMarginPct', e.target.value || undefined)
                }
                onKeyDown={onKeyDown}
                className='bg-background h-8 px-2 text-xs'
              />
              <span className='text-muted-foreground text-xs'>~</span>
              <Input
                type='number'
                placeholder='最大%'
                value={filters.maxMarginPct ?? ''}
                onChange={(e) =>
                  onChange('maxMarginPct', e.target.value || undefined)
                }
                onKeyDown={onKeyDown}
                className='bg-background h-8 px-2 text-xs'
              />
            </div>
          </div>

          {/* 卡片 3：输入 Token 区间 */}
          <div className='rounded-lg border border-sky-200/70 bg-sky-50/40 p-2.5 dark:border-sky-900/60 dark:bg-sky-950/20'>
            <div className='mb-1.5 flex items-center justify-between text-xs font-semibold text-sky-700 dark:text-sky-300'>
              <span className='flex items-center gap-1.5'>
                <Gauge className='h-3.5 w-3.5' />
                <span>输入 Token</span>
              </span>
              <div className='flex items-center gap-1'>
                <button
                  type='button'
                  onClick={() => toggleTokenPreset(undefined, '15000')}
                  className={cn(
                    'rounded px-1 py-0.5 text-[10px] font-medium',
                    isTokenPreset(undefined, '15000')
                      ? 'bg-sky-600 text-white'
                      : 'text-sky-700 hover:bg-sky-100 dark:text-sky-300 dark:hover:bg-sky-900/50'
                  )}
                >
                  ≤15K
                </button>
                <button
                  type='button'
                  onClick={() => toggleTokenPreset('15000', '50000')}
                  className={cn(
                    'rounded px-1 py-0.5 text-[10px] font-medium',
                    isTokenPreset('15000', '50000')
                      ? 'bg-sky-600 text-white'
                      : 'text-sky-700 hover:bg-sky-100 dark:text-sky-300 dark:hover:bg-sky-900/50'
                  )}
                >
                  15~50K
                </button>
                <button
                  type='button'
                  onClick={() => toggleTokenPreset('50000', undefined)}
                  className={cn(
                    'rounded px-1 py-0.5 text-[10px] font-medium',
                    isTokenPreset('50000', undefined)
                      ? 'bg-sky-600 text-white'
                      : 'text-sky-700 hover:bg-sky-100 dark:text-sky-300 dark:hover:bg-sky-900/50'
                  )}
                >
                  ≥50K
                </button>
              </div>
            </div>
            <div className='flex items-center gap-1.5'>
              <Input
                type='number'
                placeholder='最小'
                value={filters.minInputTokens ?? ''}
                onChange={(e) =>
                  onChange('minInputTokens', e.target.value || undefined)
                }
                onKeyDown={onKeyDown}
                className='bg-background h-8 px-2 text-xs'
              />
              <span className='text-muted-foreground text-xs'>~</span>
              <Input
                type='number'
                placeholder='最大'
                value={filters.maxInputTokens ?? ''}
                onChange={(e) =>
                  onChange('maxInputTokens', e.target.value || undefined)
                }
                onKeyDown={onKeyDown}
                className='bg-background h-8 px-2 text-xs'
              />
            </div>
          </div>

          {/* 卡片 4：缓存与重试 */}
          <div className='rounded-lg border border-amber-200/70 bg-amber-50/40 p-2.5 dark:border-amber-900/60 dark:bg-amber-950/20'>
            <div className='mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-amber-700 dark:text-amber-300'>
              <Database className='h-3.5 w-3.5' />
              <span>缓存与重试</span>
            </div>
            <div className='grid grid-cols-2 gap-1.5'>
              <Select
                items={CACHE_STATUS_ITEMS}
                value={filters.cacheStatus || 'all'}
                onValueChange={(v) =>
                  onPatchAndApply({
                    cacheStatus: v && v !== 'all' ? v : undefined,
                  })
                }
              >
                <SelectTrigger className='bg-background h-8 text-xs'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {CACHE_STATUS_ITEMS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <Select
                items={RETRY_STATUS_ITEMS}
                value={filters.retryStatus || 'all'}
                onValueChange={(v) =>
                  onPatchAndApply({
                    retryStatus: v && v !== 'all' ? v : undefined,
                  })
                }
              >
                <SelectTrigger className='bg-background h-8 text-xs'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {RETRY_STATUS_ITEMS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
          </div>

          {/* 卡片 5：流状态 / 计费路径 + 应用按钮 */}
          <div className='rounded-lg border border-indigo-200/70 bg-indigo-50/40 p-2.5 dark:border-indigo-900/60 dark:bg-indigo-950/20'>
            <div className='mb-1.5 flex items-center justify-between text-xs font-semibold text-indigo-700 dark:text-indigo-300'>
              <span className='flex items-center gap-1.5'>
                <Activity className='h-3.5 w-3.5' />
                <span>状态与计费路径</span>
              </span>
              <div className='flex items-center gap-1'>
                {activeCount > 0 && (
                  <button
                    type='button'
                    onClick={handleClearAdvanced}
                    title='清空全部高级条件'
                    className='text-muted-foreground hover:text-destructive rounded p-0.5 transition-colors'
                  >
                    <RotateCcw className='h-3 w-3' />
                  </button>
                )}
              </div>
            </div>
            <div className='grid grid-cols-2 gap-1.5'>
              <Select
                items={STREAM_STATUS_ITEMS}
                value={filters.streamStatus || 'all'}
                onValueChange={(v) =>
                  onPatchAndApply({
                    streamStatus: v && v !== 'all' ? v : undefined,
                  })
                }
              >
                <SelectTrigger className='bg-background h-8 text-xs'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {STREAM_STATUS_ITEMS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <Select
                items={BILLING_PATH_ITEMS}
                value={filters.billingPath || 'all'}
                onValueChange={(v) =>
                  onPatchAndApply({
                    billingPath: v && v !== 'all' ? v : undefined,
                  })
                }
              >
                <SelectTrigger className='bg-background h-8 text-xs'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {BILLING_PATH_ITEMS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
          </div>

          {/* 底部统一操作栏：区间输入后点应用，或回车直接触发 */}
          <div className='flex items-center justify-between border-t pt-2 md:col-span-2 xl:col-span-5'>
            <span className='text-muted-foreground text-[11px]'>
              下拉与快捷按钮点击即刻生效；手动输入「利润率% / Token」后按回车或点击右侧应用区间。所有条件仅管理员可见，与顶部统计栏实时联动。
            </span>
            <div className='flex items-center gap-2'>
              {activeCount > 0 && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  className='h-7 gap-1 px-2.5 text-xs'
                  onClick={handleClearAdvanced}
                >
                  <X className='h-3 w-3' />
                  清空高级条件
                </Button>
              )}
              <Button
                type='button'
                size='sm'
                className='h-7 bg-indigo-600 px-3 text-xs text-white hover:bg-indigo-700'
                onClick={onApply}
              >
                应用区间筛选
              </Button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
