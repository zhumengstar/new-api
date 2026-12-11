import { useQueryClient } from '@tanstack/react-query'
import { DollarSign, Loader2, Plus, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { MultiSelect } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'

import { updateChannelModelCostRules } from '../api'
import { channelsQueryKeys } from '../lib'
import type { ChannelModelCostRule } from '../types'

interface ChannelModelCostRulesEditorProps {
  channelId: number
  availableModels: string[]
  initialRules?: ChannelModelCostRule[]
  channelRatio?: number | null
}

export function ChannelModelCostRulesEditor({
  channelId,
  availableModels,
  initialRules,
  channelRatio,
}: ChannelModelCostRulesEditorProps) {
  const queryClient = useQueryClient()
  const [rules, setRules] = useState<ChannelModelCostRule[]>(initialRules ?? [])
  const [applyAllModels, setApplyAllModels] = useState(true)
  const [selectedModels, setSelectedModels] = useState<string[]>([])
  const [mode, setMode] = useState<'per_call' | 'per_token' | 'ratio'>(
    'per_call'
  )
  const [priceStr, setPriceStr] = useState('')
  const [minInputTokensStr, setMinInputTokensStr] = useState('')
  const [strictMinInput, setStrictMinInput] = useState(false)
  const [inputPriceStr, setInputPriceStr] = useState('')
  const [outputPriceStr, setOutputPriceStr] = useState('')
  const [ratioStr, setRatioStr] = useState('')
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setRules(initialRules ?? [])
  }, [channelId, initialRules])

  const modelOptions = availableModels.map((m) => ({
    value: m,
    label: m,
  }))

  const persistRules = async (nextRules: ChannelModelCostRule[]) => {
    setSaving(true)
    try {
      const res = await updateChannelModelCostRules(channelId, nextRules)
      if (!res.success) {
        throw new Error(res.message || '保存失败')
      }
      const saved = res.data ?? nextRules
      setRules(saved)
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.detail(channelId),
      })
      queryClient.invalidateQueries({ queryKey: ['channel-sources'] })
      queryClient.invalidateQueries({ queryKey: ['channel-sources-list'] })
      toast.success('模型成本单价已保存（已覆盖渠道倍率）')
    } catch (err) {
      handleServerError(err, '保存模型成本单价失败')
    } finally {
      setSaving(false)
    }
  }

  const handleAddRule = async () => {
    const targetModels = applyAllModels
      ? ['*']
      : selectedModels.map((m) => m.trim()).filter(Boolean)

    if (targetModels.length === 0) {
      toast.error('请先选择模型，或开启「全部模型 (*)」')
      return
    }

    const newRule: ChannelModelCostRule = {
      group: `ch#${channelId}`,
      models: targetModels,
      mode,
    }

    if (mode === 'per_call') {
      const p = Number(priceStr)
      if (!Number.isFinite(p) || p < 0) {
        toast.error('请输入有效的按次单价（$/次）')
        return
      }
      newRule.price = p
      const minTok = Number(minInputTokensStr.trim() || '0')
      if (!Number.isFinite(minTok) || minTok < 0) {
        toast.error('请输入有效的输入 Token 阈值（非负整数）')
        return
      }
      if (minTok > 0) {
        newRule.min_input_tokens = Math.round(minTok)
        if (strictMinInput) {
          newRule.strict_min_input = true
        }
      }
    } else if (mode === 'per_token') {
      const ip = Number(inputPriceStr || '0')
      const op = Number(outputPriceStr || '0')
      if (!Number.isFinite(ip) || !Number.isFinite(op) || (ip <= 0 && op <= 0)) {
        toast.error('请输入有效的输入或输出单价（$/1M tokens）')
        return
      }
      newRule.input_price = ip
      newRule.output_price = op
    } else {
      const r = Number(ratioStr)
      if (!Number.isFinite(r) || r < 0) {
        toast.error('请输入有效的独立成本倍率（x）')
        return
      }
      newRule.cost_ratio = r
    }

    // Remove overlapping targets in existing rules so the newest rule cleanly overrides
    const targetSet = new Set(targetModels)
    const nextRules = rules
      .map((r) => {
        if (targetSet.has('*')) {
          return r.models.includes('*') ? null : r
        }
        const remaining = r.models.filter((m) => !targetSet.has(m))
        return remaining.length > 0 ? { ...r, models: remaining } : null
      })
      .filter((r): r is ChannelModelCostRule => Boolean(r))

    nextRules.push(newRule)
    await persistRules(nextRules)
    if (!applyAllModels) {
      setSelectedModels([])
    }
  }

  const handleDeleteRule = async (index: number) => {
    const nextRules = rules.filter((_, i) => i !== index)
    await persistRules(nextRules)
  }

  return (
    <div className='rounded-lg border border-sky-500/25 bg-sky-500/[0.03] p-3.5 space-y-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <DollarSign className='size-4 text-sky-600 dark:text-sky-400' />
          <span className='text-sm font-medium'>
            模型成本单价设置（直接覆盖渠道倍率）
          </span>
        </div>
        <span className='text-muted-foreground text-xs'>
          当前渠道倍率:{' '}
          {typeof channelRatio === 'number' ? `${channelRatio}x` : '继承分组/来源'}
        </span>
      </div>

      {/* Scope: All models (*) or specific models */}
      <div className='space-y-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            size='sm'
            variant={applyAllModels ? 'default' : 'outline'}
            onClick={() => setApplyAllModels(true)}
            className='h-7 px-2.5 text-xs'
          >
            全部模型 (*)
          </Button>
          <Button
            type='button'
            size='sm'
            variant={!applyAllModels ? 'default' : 'outline'}
            onClick={() => setApplyAllModels(false)}
            className='h-7 px-2.5 text-xs'
          >
            指定模型 ({availableModels.length})
          </Button>
        </div>

        {!applyAllModels && (
          <MultiSelect
            options={modelOptions}
            selected={selectedModels}
            onChange={setSelectedModels}
            placeholder='选择需要覆盖成本的模型，支持手动输入...'
            allowCreate
            maxVisibleChips={6}
          />
        )}
      </div>

      {/* Mode & value inputs */}
      <div className='flex flex-wrap items-end gap-2'>
        <div className='flex rounded-md border bg-background p-0.5'>
          <button
            type='button'
            onClick={() => setMode('per_call')}
            className={`rounded px-2.5 py-1 text-xs font-medium transition-colors ${
              mode === 'per_call'
                ? 'bg-primary text-primary-foreground'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            按次单价 ($/次)
          </button>
          <button
            type='button'
            onClick={() => setMode('per_token')}
            className={`rounded px-2.5 py-1 text-xs font-medium transition-colors ${
              mode === 'per_token'
                ? 'bg-primary text-primary-foreground'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            按量单价 ($/M)
          </button>
          <button
            type='button'
            onClick={() => setMode('ratio')}
            className={`rounded px-2.5 py-1 text-xs font-medium transition-colors ${
              mode === 'ratio'
                ? 'bg-primary text-primary-foreground'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            独立倍率 (x)
          </button>
        </div>

        {mode === 'per_call' && (
          <>
            <div className='flex-1 min-w-[130px]'>
              <Label className='text-xs text-muted-foreground mb-1 block'>
                每次请求成本 ($/次)
              </Label>
              <Input
                type='number'
                step='0.0001'
                min='0'
                placeholder='如 0.03 或 0.005'
                value={priceStr}
                onChange={(e) => setPriceStr(e.target.value)}
                className='h-8 text-xs'
              />
            </div>
            <div className='flex-1 min-w-[155px]'>
              <Label className='text-xs text-muted-foreground mb-1 block'>
                优先按次输入阈值 (tokens)
              </Label>
              <Input
                type='number'
                step='1000'
                min='0'
                placeholder='可选，如 55000'
                value={minInputTokensStr}
                onChange={(e) => setMinInputTokensStr(e.target.value)}
                className='h-8 text-xs'
              />
            </div>
            <label className='flex items-center gap-1.5 h-8 px-2 rounded border bg-background text-xs cursor-pointer select-none'>
              <input
                type='checkbox'
                checked={strictMinInput}
                onChange={(e) => setStrictMinInput(e.target.checked)}
                className='accent-primary'
              />
              <span>严格阈值（不参与小单兜底）</span>
            </label>
          </>
        )}

        {mode === 'per_token' && (
          <>
            <div className='flex-1 min-w-[110px]'>
              <Label className='text-xs text-muted-foreground mb-1 block'>
                输入 ($/1M)
              </Label>
              <Input
                type='number'
                step='0.01'
                min='0'
                placeholder='如 1.2'
                value={inputPriceStr}
                onChange={(e) => setInputPriceStr(e.target.value)}
                className='h-8 text-xs'
              />
            </div>
            <div className='flex-1 min-w-[110px]'>
              <Label className='text-xs text-muted-foreground mb-1 block'>
                输出 ($/1M)
              </Label>
              <Input
                type='number'
                step='0.01'
                min='0'
                placeholder='如 4.8'
                value={outputPriceStr}
                onChange={(e) => setOutputPriceStr(e.target.value)}
                className='h-8 text-xs'
              />
            </div>
          </>
        )}

        {mode === 'ratio' && (
          <div className='flex-1 min-w-[140px]'>
            <Label className='text-xs text-muted-foreground mb-1 block'>
              模型成本倍率 (x)
            </Label>
            <Input
              type='number'
              step='0.01'
              min='0'
              placeholder='如 0.15'
              value={ratioStr}
              onChange={(e) => setRatioStr(e.target.value)}
              className='h-8 text-xs'
            />
          </div>
        )}

        <Button
          type='button'
          size='sm'
          onClick={handleAddRule}
          disabled={saving}
          className='h-8 gap-1 text-xs'
        >
          {saving ? (
            <Loader2 className='size-3.5 animate-spin' />
          ) : (
            <Plus className='size-3.5' />
          )}
          保存覆盖规则
        </Button>
      </div>

      {/* Existing rules list */}
      {rules.length > 0 && (
        <div className='space-y-1.5 pt-1'>
          <div className='text-xs text-muted-foreground'>
            已生效的渠道模型成本覆盖规则（优先级高于渠道倍率）：
          </div>
          <div className='space-y-1.5'>
            {rules.map((r, idx) => (
              <div
                key={`${r.group}-${r.mode}-${idx}`}
                className='flex items-center justify-between gap-2 rounded-md border bg-background px-2.5 py-1.5 text-xs'
              >
                <div className='flex flex-wrap items-center gap-1.5 min-w-0'>
                  <Badge variant='secondary' className='font-mono text-[11px]'>
                    {r.models.includes('*')
                      ? '全部模型 (*)'
                      : r.models.join(', ')}
                  </Badge>
                  <span className='font-medium text-sky-700 dark:text-sky-300'>
                    {r.mode === 'per_call' && `按次 $${r.price ?? 0}/次`}
                    {r.mode === 'per_token' &&
                      `按量 $${r.input_price ?? 0} / $${r.output_price ?? 0} per M`}
                    {r.mode === 'ratio' && `独立倍率 ${r.cost_ratio ?? 0}x`}
                  </span>
                  {r.mode === 'per_call' && (r.min_input_tokens ?? 0) > 0 && (
                    <Badge
                      variant='outline'
                      className='border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300 text-[11px] font-mono'
                    >
                      输入 &gt;= {r.min_input_tokens?.toLocaleString()} tokens{' '}
                      {r.strict_min_input ? '严格限定' : '优先按次'}
                    </Badge>
                  )}
                </div>
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-sm'
                  onClick={() => handleDeleteRule(idx)}
                  disabled={saving}
                  aria-label='删除成本规则'
                  className='h-6 w-6 text-muted-foreground hover:text-destructive'
                >
                  <Trash2 className='size-3.5' />
                </Button>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}
