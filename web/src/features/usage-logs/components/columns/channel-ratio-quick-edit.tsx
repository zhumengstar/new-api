import { useQueryClient } from '@tanstack/react-query'
import { Check, DollarSign, Globe, Loader2, Pencil, Percent, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { updateChannel, updateChannelGroupRatio } from '@/features/channels/api'
import { channelsQueryKeys } from '@/features/channels/lib'
import { updateChannelSource } from '@/features/exclusive-channels/api'
import type {
  SourceModelCostRule,
  UpstreamSourceDTO,
} from '@/features/exclusive-channels/types'
import { cn } from '@/lib/utils'

interface ChannelRatioQuickEditProps {
  channelId: number
  channelName?: string
  group?: string
  modelName?: string
  source?: UpstreamSourceDTO
  currentRatio: number | null
  badgeLabel?: string
  badgeMode?: 'self' | 'per_call' | 'per_token' | 'ratio'
  perCallPrice?: number | null
  tooltipDetail?: string
  isAdmin: boolean
}

export function ChannelRatioQuickEdit({
  channelId,
  channelName,
  group,
  modelName,
  source,
  currentRatio,
  badgeLabel,
  badgeMode = 'ratio',
  perCallPrice,
  tooltipDetail,
  isAdmin,
}: ChannelRatioQuickEditProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const [open, setOpen] = useState(false)
  const isInitialPerCall =
    badgeMode === 'per_call' || (perCallPrice != null && perCallPrice > 0)
  const [costMode, setCostMode] = useState<'ratio' | 'per_call'>(
    isInitialPerCall ? 'per_call' : 'ratio'
  )
  const [scope, setScope] = useState<'group' | 'channel' | 'source'>('channel')

  const [localRatio, setLocalRatio] = useState<number | null>(currentRatio)
  const [localPerCall, setLocalPerCall] = useState<number | null>(
    perCallPrice ?? null
  )

  const [draftRatio, setDraftRatio] = useState<string>(
    currentRatio != null && currentRatio >= 0 ? String(currentRatio) : ''
  )
  const [draftPerCall, setDraftPerCall] = useState<string>(
    perCallPrice != null && perCallPrice > 0 ? String(perCallPrice) : ''
  )

  const [isSaving, setIsSaving] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    setLocalRatio(currentRatio)
    setLocalPerCall(perCallPrice ?? null)
    if (!open) {
      const isPerCall =
        badgeMode === 'per_call' || (perCallPrice != null && perCallPrice > 0)
      setCostMode(isPerCall ? 'per_call' : 'ratio')
      setDraftRatio(
        currentRatio != null && currentRatio >= 0 ? String(currentRatio) : ''
      )
      setDraftPerCall(
        perCallPrice != null && perCallPrice > 0 ? String(perCallPrice) : ''
      )
      setScope('channel')
    }
  }, [currentRatio, perCallPrice, badgeMode, open, group])

  useEffect(() => {
    if (open) {
      const timer = setTimeout(() => {
        inputRef.current?.focus()
        inputRef.current?.select()
      }, 50)
      return () => clearTimeout(timer)
    }
  }, [open, costMode])

  const handleSave = async () => {
    if (isSaving || !channelId) return

    setIsSaving(true)
    try {
      if (costMode === 'ratio') {
        // --- 按量倍率配置 ---
        const normalized = draftRatio.trim().replace(',', '.')
        let nextRatio: number | null = null
        if (normalized !== '') {
          const parsed = Number(normalized)
          if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1_000_000) {
            toast.error('按量成本倍率不能为负数；若要清除并继承默认，请清空输入框')
            setIsSaving(false)
            return
          }
          nextRatio = parsed
        }

        // 1. 如果选择了【同来源全局同步】
        if (scope === 'source' && source?.base_url) {
          await updateChannel(channelId, { channel_ratio: nextRatio })
          if (Array.isArray(source.channels)) {
            for (const ch of source.channels) {
              if (ch.id && ch.id !== channelId) {
                try {
                  await updateChannel(ch.id, { channel_ratio: nextRatio })
                } catch {
                  // ignore
                }
              }
            }
          }
          await updateChannelSource({
            base_url: source.base_url,
            default_cost_ratio: nextRatio ?? undefined,
            channel_cost_ratios: {},
          })
          toast.success(
            nextRatio != null
              ? `来源「${source.display_base_url || source.base_url}」所有渠道倍率已全局更新为 ${nextRatio}x`
              : `来源「${source.display_base_url || source.base_url}」倍率已清除`
          )
        } else if (scope === 'group' && group) {
          // 2. 如果选择了【当前分组全局更新】且存在 group
          await updateChannelGroupRatio({
            group,
            channel_ratio: nextRatio,
          })
          // 确保当前渠道也写入
          await updateChannel(channelId, { channel_ratio: nextRatio })

          // 同步清理可能残留的按次规则
          if (source?.base_url) {
            const chGroupKey = `ch#${channelId}`
            const targetModel = modelName ? modelName.trim() : '*'
            const currentRules = source.model_cost_rules || []
            const cleanedRules = currentRules.filter(
              (r) =>
                !(
                  r.group === chGroupKey &&
                  (targetModel === '*' || r.models?.includes(targetModel))
                )
            )
            await updateChannelSource({
              base_url: source.base_url,
              model_cost_rules: cleanedRules,
            })
          }

          toast.success(
            nextRatio != null
              ? `分组「${group}」所有渠道与日志倍率已全局更新为 ${nextRatio}x`
              : `分组「${group}」倍率已清除 (使用默认)`
          )
        } else {
          // 3. 仅当前渠道更新
          await updateChannel(channelId, { channel_ratio: nextRatio })

          if (source?.base_url) {
            const updatedChRatios = {
              ...(source.channel_cost_ratios || {}),
            }
            if (nextRatio !== null) {
              updatedChRatios[channelId] = nextRatio
            } else {
              delete updatedChRatios[channelId]
            }

            const chGroupKey = `ch#${channelId}`
            const targetModel = modelName ? modelName.trim() : '*'
            const currentRules = source.model_cost_rules || []
            const cleanedRules = currentRules.filter(
              (r) =>
                !(
                  r.group === chGroupKey &&
                  (targetModel === '*' || r.models?.includes(targetModel))
                )
            )

            await updateChannelSource({
              base_url: source.base_url,
              channel_cost_ratios: updatedChRatios,
              model_cost_rules: cleanedRules,
            })
          }

          toast.success(
            nextRatio != null
              ? `渠道 #${channelId} 独立倍率已更新为 ${nextRatio}x`
              : `渠道 #${channelId} 独立倍率已清除 (使用默认)`
          )
        }

        setLocalRatio(nextRatio)
        setLocalPerCall(null)
        setCostMode('ratio')
        setOpen(false)
      } else {
        // --- 按次模式：针对当前渠道当前模型配置固定单价 ---
        const normalized = draftPerCall.trim().replace(',', '.')
        if (normalized === '') {
          toast.error('请输入有效的按次单价')
          setIsSaving(false)
          return
        }
        const unitPrice = Number(normalized)
        if (!Number.isFinite(unitPrice) || unitPrice < 0) {
          toast.error('按次单价不能为负数')
          setIsSaving(false)
          return
        }

        if (!source?.base_url) {
          toast.error('未找到该渠道所属的上游来源配置，无法保存按次规则')
          setIsSaving(false)
          return
        }

        const chGroupKey = `ch#${channelId}`
        const targetModel = modelName ? modelName.trim() : '*'
        const existingRules: SourceModelCostRule[] = [
          ...(source.model_cost_rules || []),
        ]

        const ruleIdx = existingRules.findIndex(
          (r) =>
            r.group === chGroupKey &&
            (targetModel === '*' || r.models?.includes(targetModel))
        )

        if (ruleIdx >= 0) {
          existingRules[ruleIdx] = {
            ...existingRules[ruleIdx],
            mode: 'per_call',
            price: unitPrice,
            models:
              targetModel !== '*' && !existingRules[ruleIdx].models.includes(targetModel)
                ? [...existingRules[ruleIdx].models, targetModel]
                : existingRules[ruleIdx].models,
          }
        } else {
          existingRules.push({
            group: chGroupKey,
            models: [targetModel],
            mode: 'per_call',
            price: unitPrice,
          })
        }

        await updateChannelSource({
          base_url: source.base_url,
          model_cost_rules: existingRules,
        })

        // 关键：按次规则设置后，若渠道自身还配置了倍率，将渠道倍率清除，避免倍率继续抢占展示
        try {
          await updateChannel(channelId, { channel_ratio: null })
        } catch {
          // ignore
        }

        setLocalPerCall(unitPrice)
        setLocalRatio(null)
        setCostMode('per_call')
        setOpen(false)

        toast.success(
          `渠道 #${channelId} 的模型「${targetModel}」按次成本已更新为 $${unitPrice}/次`
        )
      }

      // 全局刷新所有相关缓存：渠道列表、来源档案、日志列表
      void queryClient.invalidateQueries({
        queryKey: ['channel-sources-list'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['logs'],
      })
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Failed to update channel')
      )
    } finally {
      setIsSaving(false)
    }
  }

  // 渲染当前的徽章文本：严格根据当前模式展示，绝不让按量倍率与按次单价混淆或抢占
  let displayLabel = badgeLabel || '1x'
  if (costMode === 'per_call') {
    if (localPerCall != null) {
      displayLabel = `$${Number(localPerCall.toFixed(6))}/次`
    } else if (badgeLabel && badgeLabel.includes('/次')) {
      displayLabel = badgeLabel
    }
  } else {
    if (localRatio != null) {
      displayLabel = `${localRatio}x`
    } else if (badgeLabel && badgeLabel.endsWith('x')) {
      displayLabel = badgeLabel
    }
  }

  if (!isAdmin || !channelId) {
    if (!badgeLabel) return null
    return (
      <span
        className={cn(
          'inline-flex h-4 items-center rounded border px-1 font-mono text-[10.5px] leading-none font-medium tabular-nums whitespace-nowrap shrink-0',
          badgeMode === 'self'
            ? 'border-teal-500/20 bg-teal-500/10 text-teal-700 dark:text-teal-300'
            : badgeMode === 'per_call'
              ? 'border-amber-500/25 bg-amber-500/10 text-amber-700 dark:text-amber-300'
              : 'border-violet-500/20 bg-violet-500/10 text-violet-700 dark:text-violet-300'
        )}
      >
        {displayLabel}
      </span>
    )
  }

  const ratioPresets = [0, 0.038, 0.05, 0.07, 0.1, 0.11, 0.13, 0.2, 0.22, 1.0]
  const perCallPresets = [0.005, 0.01, 0.015, 0.038, 0.05, 0.15]

  const popoverContent = (
    <PopoverContent
      side='top'
      align='start'
      sideOffset={6}
      className='w-80 p-3.5 text-xs shadow-xl'
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation()
        if (e.key === 'Enter') {
          e.preventDefault()
          void handleSave()
        } else if (e.key === 'Escape') {
          setOpen(false)
        }
      }}
    >
      {/* 头部 */}
      <div className='flex items-center justify-between pb-2 border-b mb-2.5'>
        <div className='flex items-center gap-1.5 font-semibold text-foreground text-xs'>
          <Pencil className='size-3.5 text-primary' />
          <span>配置渠道成本价格</span>
        </div>
        <span className='font-mono text-[11px] text-muted-foreground'>
          #{channelId}
        </span>
      </div>

      {/* 渠道/分组/模型元信息 */}
      <div className='bg-muted/40 rounded p-2 mb-2.5 space-y-1 text-[11px] leading-tight'>
        <div className='flex items-center justify-between'>
          <span className='text-muted-foreground'>当前渠道:</span>
          <span className='font-mono font-medium text-foreground truncate max-w-[170px]'>
            #{channelId} {channelName ? `(${channelName})` : ''}
          </span>
        </div>
        {group && (
          <div className='flex items-center justify-between'>
            <span className='text-muted-foreground'>所属分组:</span>
            <span className='font-mono font-medium text-primary truncate max-w-[170px]'>
              {group}
            </span>
          </div>
        )}
        {modelName && (
          <div className='flex items-center justify-between'>
            <span className='text-muted-foreground'>当前模型:</span>
            <span className='font-mono text-foreground truncate max-w-[170px]'>
              {modelName}
            </span>
          </div>
        )}
      </div>

      {/* 模式选择 Segmented Control */}
      <div className='grid grid-cols-2 p-0.5 bg-muted rounded-md mb-2.5'>
        <button
          type='button'
          className={cn(
            'flex items-center justify-center gap-1 py-1 text-xs font-medium rounded transition-all cursor-pointer',
            costMode === 'ratio'
              ? 'bg-background text-foreground shadow-xs font-semibold'
              : 'text-muted-foreground hover:text-foreground'
          )}
          onClick={() => setCostMode('ratio')}
        >
          <Percent className='size-3 text-violet-500' />
          <span>按量 (倍率)</span>
        </button>
        <button
          type='button'
          className={cn(
            'flex items-center justify-center gap-1 py-1 text-xs font-medium rounded transition-all cursor-pointer',
            costMode === 'per_call'
              ? 'bg-background text-foreground shadow-xs font-semibold'
              : 'text-muted-foreground hover:text-foreground'
          )}
          onClick={() => setCostMode('per_call')}
        >
          <DollarSign className='size-3 text-amber-500' />
          <span>按次 (当前渠道+模型)</span>
        </button>
      </div>

      {/* 生效范围单选：按量模式下支持全局/同来源/单渠道更新 */}
      {costMode === 'ratio' && (
        <div className='mb-2.5 space-y-1'>
          <span className='text-[10px] text-muted-foreground block font-medium'>
            生效范围：
          </span>
          <div className='flex flex-col gap-1.5 bg-muted/20 p-2 rounded border border-border/50'>
            {source?.base_url && (
              <label className='flex items-start gap-1.5 text-[11px] cursor-pointer'>
                <input
                  type='radio'
                  name='editScope'
                  checked={scope === 'source'}
                  onChange={() => setScope('source')}
                  className='mt-0.5 text-primary'
                />
                <span className='leading-snug'>
                  <strong className='text-primary font-medium flex items-center gap-1'>
                    <Globe className='size-3 text-primary' />
                    同来源全局同步
                  </strong>
                  <span className='text-muted-foreground block text-[10px] mt-0.5'>
                    更新来源默认倍率，并同步所有引用「{source.display_base_url || source.base_url}」的渠道
                  </span>
                </span>
              </label>
            )}
            {group && (
              <label className='flex items-start gap-1.5 text-[11px] cursor-pointer'>
                <input
                  type='radio'
                  name='editScope'
                  checked={scope === 'group'}
                  onChange={() => setScope('group')}
                  className='mt-0.5 text-primary'
                />
                <span className='leading-snug'>
                  <strong className='text-primary font-medium flex items-center gap-1'>
                    <Globe className='size-3 text-primary' />
                    当前分组全局同步更新
                  </strong>
                  <span className='text-muted-foreground block text-[10px] mt-0.5'>
                    渠道列表与通用日志中属于「{group}」的全部渠道一并更新
                  </span>
                </span>
              </label>
            )}
            <label className='flex items-center gap-1.5 text-[11px] cursor-pointer'>
              <input
                type='radio'
                name='editScope'
                checked={scope === 'channel'}
                onChange={() => setScope('channel')}
                className='text-primary'
              />
              <span className='text-muted-foreground'>
                仅当前渠道（#{channelId} 独立覆盖）
              </span>
            </label>
          </div>
        </div>
      )}

      {/* 输入与预设 */}
      {costMode === 'ratio' ? (
        <div className='space-y-2 mb-3'>
          <div className='space-y-1'>
            <div className='flex items-center justify-between'>
              <span className='text-muted-foreground text-[11px]'>
                倍率数值 (channel_ratio)
              </span>
              {localRatio != null && (
                <span className='text-muted-foreground text-[10px] font-mono'>
                  当前: {localRatio}x
                </span>
              )}
            </div>
            <Input
              ref={inputRef}
              type='text'
              inputMode='decimal'
              placeholder='输入 0 为免成本倍率，例如 0、0.11 或留空'
              value={draftRatio}
              disabled={isSaving}
              className='h-7 text-xs font-mono'
              onChange={(e) => {
                const val = e.target.value
                if (/^\d*(?:[.,]\d*)?$/.test(val)) {
                  setDraftRatio(val)
                }
              }}
            />
          </div>

          <div className='space-y-1'>
            <span className='text-[10px] text-muted-foreground block'>
              快捷选择：
            </span>
            <div className='flex flex-wrap gap-1'>
              {ratioPresets.map((preset) => (
                <button
                  key={preset}
                  type='button'
                  disabled={isSaving}
                  className={cn(
                    'px-1.5 py-0.5 rounded text-[10.5px] font-mono border transition-colors cursor-pointer',
                    draftRatio === String(preset)
                      ? 'bg-primary text-primary-foreground border-primary font-medium'
                      : 'bg-muted/60 hover:bg-muted text-foreground border-transparent'
                  )}
                  onClick={() => setDraftRatio(String(preset))}
                >
                  {preset}x
                </button>
              ))}
              <button
                type='button'
                disabled={isSaving}
                className='px-1.5 py-0.5 rounded text-[10.5px] text-muted-foreground hover:text-foreground border border-dashed border-border hover:bg-muted/50 transition-colors cursor-pointer'
                onClick={() => setDraftRatio('')}
              >
                清除独立倍率
              </button>
            </div>
          </div>
        </div>
      ) : (
        <div className='space-y-2 mb-3'>
          <div className='space-y-1'>
            <div className='flex items-center justify-between'>
              <span className='text-muted-foreground text-[11px]'>
                按次固定单价 (USD / 次)
              </span>
              {localPerCall != null && (
                <span className='text-muted-foreground text-[10px] font-mono'>
                  当前: ${localPerCall}/次
                </span>
              )}
            </div>
            <div className='relative'>
              <span className='absolute left-2.5 top-1.5 text-xs text-muted-foreground font-mono'>
                $
              </span>
              <Input
                ref={inputRef}
                type='text'
                inputMode='decimal'
                placeholder='例如 0.015 或 0.15'
                value={draftPerCall}
                disabled={isSaving}
                className='h-7 pl-6 text-xs font-mono'
                onChange={(e) => {
                  const val = e.target.value
                  if (/^\d*(?:[.,]\d*)?$/.test(val)) {
                    setDraftPerCall(val)
                  }
                }}
              />
            </div>
          </div>

          <div className='space-y-1'>
            <span className='text-[10px] text-muted-foreground block'>
              常用单价快捷选择：
            </span>
            <div className='flex flex-wrap gap-1'>
              {perCallPresets.map((preset) => (
                <button
                  key={preset}
                  type='button'
                  disabled={isSaving}
                  className={cn(
                    'px-1.5 py-0.5 rounded text-[10.5px] font-mono border transition-colors cursor-pointer',
                    draftPerCall === String(preset)
                      ? 'bg-amber-500 text-white border-amber-600 font-medium'
                      : 'bg-muted/60 hover:bg-muted text-foreground border-transparent'
                  )}
                  onClick={() => setDraftPerCall(String(preset))}
                >
                  ${preset}
                </button>
              ))}
            </div>
          </div>
        </div>
      )}

      {/* 底部按钮 */}
      <div className='flex items-center justify-end gap-1.5 pt-2 border-t'>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          className='h-7 px-2 text-[11px]'
          disabled={isSaving}
          onClick={() => setOpen(false)}
        >
          <X className='size-3 mr-1' />
          取消
        </Button>
        <Button
          type='button'
          variant='default'
          size='sm'
          className='h-7 px-3 text-[11px]'
          disabled={isSaving}
          onClick={() => void handleSave()}
        >
          {isSaving ? (
            <Loader2 className='size-3 animate-spin mr-1' />
          ) : (
            <Check className='size-3 mr-1' />
          )}
          确认保存并全局生效
        </Button>
      </div>
    </PopoverContent>
  )

  if (!badgeLabel) {
    return (
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          render={
            <button
              type='button'
              onClick={(e) => {
                e.stopPropagation()
              }}
              title={`点击配置渠道 #${channelId} 成本`}
              className='inline-flex h-4 items-center gap-0.5 rounded border border-dashed border-border/80 px-1 font-mono text-[10px] text-muted-foreground hover:text-foreground hover:border-primary/50 transition-colors cursor-pointer shrink-0'
            />
          }
        >
          <Pencil className='size-2.5 opacity-60' />
          <span>成本</span>
        </PopoverTrigger>
        {popoverContent}
      </Popover>
    )
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type='button'
            onClick={(e) => {
              e.stopPropagation()
            }}
            title={
              tooltipDetail
                ? `${tooltipDetail} (点击快速配置当前渠道按次/按量成本)`
                : `点击编辑渠道 #${channelId} 成本价格`
            }
            className={cn(
              'group/ratio-badge inline-flex h-4 items-center gap-0.5 rounded border px-1 font-mono text-[10.5px] leading-none font-medium tabular-nums whitespace-nowrap shrink-0 transition-all cursor-pointer hover:ring-1 hover:brightness-110 active:scale-95 select-none',
              badgeMode === 'self'
                ? 'border-teal-500/25 bg-teal-500/10 text-teal-700 hover:border-teal-500/50 dark:text-teal-300'
                : badgeMode === 'per_call'
                  ? 'border-amber-500/30 bg-amber-500/10 text-amber-700 hover:border-amber-500/60 dark:text-amber-300'
                  : 'border-violet-500/25 bg-violet-500/10 text-violet-700 hover:border-violet-500/50 dark:text-violet-300'
            )}
          />
        }
      >
        <span>{displayLabel}</span>
        <Pencil className='size-2.5 opacity-40 group-hover/ratio-badge:opacity-100 transition-opacity' />
      </PopoverTrigger>
      {popoverContent}
    </Popover>
  )
}
