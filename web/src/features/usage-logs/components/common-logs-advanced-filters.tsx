import { useState } from 'react'
import { ChevronDown, ChevronUp, SlidersHorizontal, X } from 'lucide-react'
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
  { value: 'all', label: '成本模式: 全部' },
  { value: 'per_call', label: '按次' },
  { value: 'per_token', label: '按量' },
  { value: 'ratio', label: '独立倍率 / 渠道倍率' },
]

const CACHE_STATUS_ITEMS = [
  { value: 'all', label: '缓存: 全部' },
  { value: 'hit', label: '有缓存命中' },
  { value: 'miss', label: '无缓存命中' },
]

const RETRY_STATUS_ITEMS = [
  { value: 'all', label: '重试: 全部' },
  { value: 'single', label: '单次直达' },
  { value: 'retried', label: '发生过重试' },
]

const STREAM_STATUS_ITEMS = [
  { value: 'all', label: '状态/拦截: 全部' },
  { value: 'eof', label: '正常 EOF/Done' },
  { value: 'client_gone', label: '客户端断开' },
  { value: 'error', label: '上游流异常' },
  { value: 'block', label: '内容拦截 (block)' },
]

const BILLING_PATH_ITEMS = [
  { value: 'all', label: '计费路径: 全部' },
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

export function CommonLogsAdvancedFilters({
  filters,
  onPatchAndApply,
  onChange,
  onApply,
  onKeyDown,
}: AdvancedFiltersProps) {
  const activeCount = countActiveAdvancedFilters(filters)
  const [open, setOpen] = useState(activeCount > 0)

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

  return (
    <div className='w-full'>
      <div className='flex flex-wrap items-center gap-2'>
        <Button
          type='button'
          variant={activeCount > 0 ? 'secondary' : 'outline'}
          size='sm'
          className={cn(
            'h-7 gap-1.5 text-xs',
            activeCount > 0 && 'border-primary/40 text-primary'
          )}
          onClick={() => setOpen((v) => !v)}
        >
          <SlidersHorizontal className='h-3.5 w-3.5' />
          <span>高级筛选</span>
          {activeCount > 0 && (
            <span className='bg-primary text-primary-foreground inline-flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] font-medium'>
              {activeCount}
            </span>
          )}
          {open ? (
            <ChevronUp className='h-3.5 w-3.5 opacity-70' />
          ) : (
            <ChevronDown className='h-3.5 w-3.5 opacity-70' />
          )}
        </Button>

        {/* 高频快捷按钮：即使折叠也能一键切换按次/按量/亏损 */}
        <Button
          type='button'
          variant={filters.costMode === 'per_call' ? 'default' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply({
              costMode: filters.costMode === 'per_call' ? undefined : 'per_call',
            })
          }
        >
          按次
        </Button>
        <Button
          type='button'
          variant={filters.costMode === 'per_token' ? 'default' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply({
              costMode: filters.costMode === 'per_token' ? undefined : 'per_token',
            })
          }
        >
          按量
        </Button>
        <Button
          type='button'
          variant={isMarginPreset(undefined, '0') ? 'destructive' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply(
              isMarginPreset(undefined, '0')
                ? { minMarginPct: undefined, maxMarginPct: undefined }
                : { minMarginPct: undefined, maxMarginPct: '0' }
            )
          }
        >
          利润 ≤ 0%
        </Button>
        <Button
          type='button'
          variant={isMarginPreset('0', '20') ? 'secondary' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply(
              isMarginPreset('0', '20')
                ? { minMarginPct: undefined, maxMarginPct: undefined }
                : { minMarginPct: '0', maxMarginPct: '20' }
            )
          }
        >
          0~20% 低毛利
        </Button>
        <Button
          type='button'
          variant={filters.retryStatus === 'retried' ? 'secondary' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply({
              retryStatus: filters.retryStatus === 'retried' ? undefined : 'retried',
            })
          }
        >
          发生重试
        </Button>
        <Button
          type='button'
          variant={filters.cacheStatus === 'hit' ? 'secondary' : 'outline'}
          size='sm'
          className='h-7 px-2.5 text-xs'
          onClick={() =>
            onPatchAndApply({
              cacheStatus: filters.cacheStatus === 'hit' ? undefined : 'hit',
            })
          }
        >
          有缓存命中
        </Button>

        {activeCount > 0 && (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            className='text-muted-foreground hover:text-foreground h-7 gap-1 px-2 text-xs'
            onClick={handleClearAdvanced}
          >
            <X className='h-3 w-3' />
            清空高级条件
          </Button>
        )}
      </div>

      {open && (
        <div className='bg-muted/30 mt-2 flex flex-wrap items-center gap-2 rounded-md border p-2.5'>
          {/* 成本模式 */}
          <Select
            items={COST_MODE_ITEMS}
            value={filters.costMode || 'all'}
            onValueChange={(v) =>
              onPatchAndApply({
                costMode: v && v !== 'all' ? v : undefined,
              })
            }
          >
            <SelectTrigger className='h-8 w-[145px] text-xs'>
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

          {/* 利润率百分比区间 */}
          <div className='flex items-center gap-1'>
            <span className='text-muted-foreground text-xs whitespace-nowrap'>
              利润率%
            </span>
            <Input
              type='number'
              placeholder='最小%'
              value={filters.minMarginPct ?? ''}
              onChange={(e) =>
                onChange('minMarginPct', e.target.value || undefined)
              }
              onKeyDown={onKeyDown}
              className='h-8 w-[76px] px-2 text-xs'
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
              className='h-8 w-[76px] px-2 text-xs'
            />
            <Button
              type='button'
              variant={isMarginPreset('20', '50') ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-1.5 text-[11px]'
              onClick={() =>
                onPatchAndApply({ minMarginPct: '20', maxMarginPct: '50' })
              }
            >
              20~50
            </Button>
            <Button
              type='button'
              variant={isMarginPreset('50', undefined) ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-1.5 text-[11px]'
              onClick={() =>
                onPatchAndApply({ minMarginPct: '50', maxMarginPct: undefined })
              }
            >
              ≥50%
            </Button>
          </div>

          {/* 输入 Token 区间 */}
          <div className='flex items-center gap-1'>
            <span className='text-muted-foreground text-xs whitespace-nowrap'>
              输入Token
            </span>
            <Input
              type='number'
              placeholder='最小'
              value={filters.minInputTokens ?? ''}
              onChange={(e) =>
                onChange('minInputTokens', e.target.value || undefined)
              }
              onKeyDown={onKeyDown}
              className='h-8 w-[84px] px-2 text-xs'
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
              className='h-8 w-[84px] px-2 text-xs'
            />
            <Button
              type='button'
              variant={isTokenPreset(undefined, '15000') ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-1.5 text-[11px]'
              onClick={() =>
                onPatchAndApply({
                  minInputTokens: undefined,
                  maxInputTokens: '15000',
                })
              }
            >
              ≤15K
            </Button>
            <Button
              type='button'
              variant={isTokenPreset('50000', undefined) ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-1.5 text-[11px]'
              onClick={() =>
                onPatchAndApply({
                  minInputTokens: '50000',
                  maxInputTokens: undefined,
                })
              }
            >
              ≥50K
            </Button>
          </div>

          {/* 缓存命中 */}
          <Select
            items={CACHE_STATUS_ITEMS}
            value={filters.cacheStatus || 'all'}
            onValueChange={(v) =>
              onPatchAndApply({
                cacheStatus: v && v !== 'all' ? v : undefined,
              })
            }
          >
            <SelectTrigger className='h-8 w-[122px] text-xs'>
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

          {/* 重试状态 */}
          <Select
            items={RETRY_STATUS_ITEMS}
            value={filters.retryStatus || 'all'}
            onValueChange={(v) =>
              onPatchAndApply({
                retryStatus: v && v !== 'all' ? v : undefined,
              })
            }
          >
            <SelectTrigger className='h-8 w-[122px] text-xs'>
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

          {/* 流状态/拦截原因 */}
          <Select
            items={STREAM_STATUS_ITEMS}
            value={filters.streamStatus || 'all'}
            onValueChange={(v) =>
              onPatchAndApply({
                streamStatus: v && v !== 'all' ? v : undefined,
              })
            }
          >
            <SelectTrigger className='h-8 w-[148px] text-xs'>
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

          {/* 计费路径 */}
          <Select
            items={BILLING_PATH_ITEMS}
            value={filters.billingPath || 'all'}
            onValueChange={(v) =>
              onPatchAndApply({
                billingPath: v && v !== 'all' ? v : undefined,
              })
            }
          >
            <SelectTrigger className='h-8 w-[148px] text-xs'>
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

          <Button
            type='button'
            size='sm'
            className='h-8 px-3 text-xs'
            onClick={onApply}
          >
            应用区间
          </Button>
        </div>
      )}
    </div>
  )
}
