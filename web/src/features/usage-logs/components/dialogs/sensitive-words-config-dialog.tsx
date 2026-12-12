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
  BadgeDollarSign,
  Check,
  CheckCheck,
  FileText,
  Layers,
  Loader2,
  RefreshCw,
  Shield,
  ShieldAlert,
  XCircle,
  Zap,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { MultiSelect, type Option } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getSystemOptions, updateSystemOption } from '@/features/system-settings/api'
import { getGroups } from '@/features/users/api'
import { requireServerSuccess } from '@/lib/server-error-message'

interface SensitiveWordsConfigDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function SensitiveWordsConfigDialog({
  open,
  onOpenChange,
}: SensitiveWordsConfigDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const [saving, setSaving] = useState(false)
  const [chargePrompt, setChargePrompt] = useState(false)
  const [filterEnabled, setFilterEnabled] = useState(true)
  const [checkPrompt, setCheckPrompt] = useState(true)
  const [stopOnSensitive, setStopOnSensitive] = useState(true)
  const [sensitiveWords, setSensitiveWords] = useState('')
  const [selectedGroups, setSelectedGroups] = useState<string[]>([])

  // 获取全部系统可用分组
  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    enabled: open,
  })

  // 获取全局配置
  const {
    data: optionsData,
    isLoading,
    refetch,
    isFetching,
  } = useQuery({
    queryKey: ['system-options-sensitive'],
    queryFn: async () => {
      const res = await getSystemOptions()
      return res.data || []
    },
    enabled: open,
    staleTime: 5000,
  })

  // 当选项加载或打开时同步表单状态
  useEffect(() => {
    if (optionsData && optionsData.length > 0) {
      const optionMap = new Map<string, string>()
      optionsData.forEach((item) => optionMap.set(item.key, item.value))

      setChargePrompt(optionMap.get('ChargeSensitiveWordsPromptEnabled') === 'true')
      setFilterEnabled(optionMap.get('CheckSensitiveEnabled') !== 'false')
      setCheckPrompt(optionMap.get('CheckSensitiveOnPromptEnabled') !== 'false')
      setStopOnSensitive(optionMap.get('StopOnSensitiveEnabled') !== 'false')
      setSensitiveWords(optionMap.get('SensitiveWords') || '')

      const rawGroups = optionMap.get('CheckSensitiveGroups') || ''
      try {
        if (rawGroups.startsWith('[') && rawGroups.endsWith(']')) {
          const parsed = JSON.parse(rawGroups)
          if (Array.isArray(parsed)) {
            setSelectedGroups(parsed.map(String).map((s) => s.trim()).filter(Boolean))
          }
        } else if (rawGroups.trim() !== '') {
          setSelectedGroups(
            rawGroups
              .split(/[,，]+/)
              .map((s) => s.trim())
              .filter(Boolean)
          )
        } else {
          setSelectedGroups([])
        }
      } catch {
        setSelectedGroups([])
      }
    }
  }, [optionsData, open])

  // 整理分组下拉候选列表
  const groupOptions: Option[] = useMemo(() => {
    const list = groupsData?.data || []
    const allSet = new Set<string>()

    for (const g of list) {
      if (typeof g === 'string') {
        for (const item of g.split(/[,，]+/)) {
          const trimmed = item.trim()
          if (trimmed) allSet.add(trimmed)
        }
      }
    }
    for (const item of selectedGroups) {
      if (item && item.trim()) {
        allSet.add(item.trim())
      }
    }

    const allGroups = Array.from(allSet).filter(Boolean)
    const selectedSet = new Set(selectedGroups)

    allGroups.sort((a, b) => {
      const aSel = selectedSet.has(a)
      const bSel = selectedSet.has(b)
      if (aSel && !bSel) return -1
      if (!aSel && bSel) return 1
      return a.localeCompare(b, 'zh-CN')
    })

    return allGroups.map((g) => ({
      value: g,
      label: g,
    }))
  }, [groupsData, selectedGroups])

  const wordCount = useMemo(() => {
    return sensitiveWords
      .split('\n')
      .map((w) => w.trim())
      .filter(Boolean).length
  }, [sensitiveWords])

  const handleSelectAllGroups = () => {
    const all = groupOptions.map((opt) => opt.value)
    setSelectedGroups(all)
  }

  const handleClearGroups = () => {
    setSelectedGroups([])
  }

  const handleSave = async () => {
    try {
      setSaving(true)
      const updates = [
        { key: 'ChargeSensitiveWordsPromptEnabled', value: String(chargePrompt) },
        { key: 'CheckSensitiveEnabled', value: String(filterEnabled) },
        { key: 'CheckSensitiveOnPromptEnabled', value: String(checkPrompt) },
        { key: 'StopOnSensitiveEnabled', value: String(stopOnSensitive) },
        { key: 'SensitiveWords', value: sensitiveWords },
        { key: 'CheckSensitiveGroups', value: JSON.stringify(selectedGroups) },
      ]

      for (const item of updates) {
        await updateSystemOption(item)
      }

      await queryClient.invalidateQueries({ queryKey: ['system-options-sensitive'] })
      await queryClient.invalidateQueries({ queryKey: ['system-options'] })
      toast.success(
        t('Sensitive words and billing settings updated successfully', '敏感词与计费设置保存成功，已即时生效！')
      )
      onOpenChange(false)
    } catch (err: any) {
      toast.error(err?.message || t('Failed to save settings', '保存配置失败，请重试'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[90vh] overflow-y-auto sm:max-w-xl'>
        <DialogHeader>
          <div className='flex items-center gap-2.5'>
            <div className='flex size-9 items-center justify-center rounded-lg bg-amber-500/10 text-amber-500'>
              <ShieldAlert className='size-5' />
            </div>
            <div>
              <DialogTitle className='text-base font-semibold'>
                {t('Sensitive Words & Billing Settings', '敏感词与违规计费设置')}
              </DialogTitle>
              <DialogDescription className='text-xs text-muted-foreground'>
                {t(
                  'Manage sensitive keywords filtering, prompt inspection, group-level detection scope, and billing rules when blocked.',
                  '设置关键词过滤、输入预检、检测生效分组以及触发违规拦截时的费用收取规则'
                )}
              </DialogDescription>
            </div>
          </div>
        </DialogHeader>

        {isLoading ? (
          <div className='flex h-48 items-center justify-center'>
            <Loader2 className='size-6 animate-spin text-muted-foreground' />
          </div>
        ) : (
          <div className='space-y-4 py-2 text-sm'>
            {/* 核心功能：敏感词收取输入费用 */}
            <div className='rounded-lg border-2 border-amber-500/30 bg-amber-500/5 p-3.5 dark:bg-amber-500/10'>
              <div className='flex items-start justify-between gap-3'>
                <div className='space-y-1'>
                  <div className='flex items-center gap-1.5'>
                    <BadgeDollarSign className='size-4 text-amber-600 dark:text-amber-400' />
                    <Label
                      htmlFor='charge-prompt-switch'
                      className='text-sm font-semibold text-amber-900 dark:text-amber-200 cursor-pointer'
                    >
                      {t('Charge Prompt Tokens on Sensitive Block', '拦截敏感词时开启收取输入费用')}
                    </Label>
                    <Badge
                      variant={chargePrompt ? 'default' : 'secondary'}
                      className={
                        chargePrompt
                          ? 'bg-amber-600 text-white hover:bg-amber-700 h-4 text-[10px]'
                          : 'h-4 text-[10px]'
                      }
                    >
                      {chargePrompt ? t('Active', '已启用扣费') : t('Free/Refund', '不扣费/退款')}
                    </Badge>
                  </div>
                  <p className='text-xs leading-relaxed text-amber-800/80 dark:text-amber-300/80'>
                    {t(
                      'When enabled, requests blocked by sensitive words or upstream content safety filters (e.g. PROHIBITED_CONTENT) will still be charged by actual prompt tokens. This avoids abusive free usage of tokens and quota.',
                      '开启后，当请求触发本地敏感词或上游安全审核拦截（如 Gemini PROHIBITED_CONTENT、OpenAI content_filter 等）时，按实际输入（Prompt Tokens）扣除用户配额并记录消费日志；若关闭则直接返回错误并退还全部额度（费用显示为 $0）。'
                    )}
                  </p>
                </div>
                <Switch
                  id='charge-prompt-switch'
                  checked={chargePrompt}
                  onCheckedChange={setChargePrompt}
                  className='shrink-0 data-[state=checked]:bg-amber-600'
                />
              </div>
            </div>

            {/* 新增：生效分组多选设置（未选择的不检测） */}
            <div className='rounded-lg border bg-card p-3.5 space-y-2.5'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <div className='flex items-center gap-1.5'>
                  <Layers className='size-4 text-primary' />
                  <Label className='text-xs font-semibold'>
                    {t('Enforcement Groups', '检测生效分组')}
                  </Label>
                  {selectedGroups.length === 0 ? (
                    <Badge
                      variant='outline'
                      className='border-amber-500/40 text-amber-600 bg-amber-50 dark:bg-amber-950/30 text-[10px]'
                    >
                      {t('None Selected (No Detection)', '未选择任何分组（完全不检测）')}
                    </Badge>
                  ) : (
                    <Badge
                      variant='outline'
                      className='border-emerald-500/40 text-emerald-600 bg-emerald-50 dark:bg-emerald-950/30 text-[10px]'
                    >
                      {t('Enabled for {{count}} group(s)', '已选择 {{count}} 个分组生效', {
                        count: selectedGroups.length,
                      })}
                    </Badge>
                  )}
                </div>

                <div className='flex items-center gap-1.5'>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={handleSelectAllGroups}
                    className='h-6 px-2 text-[11px] text-muted-foreground hover:text-foreground'
                  >
                    <CheckCheck className='mr-1 size-3' />
                    {t('Select All', '全选')}
                  </Button>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={handleClearGroups}
                    className='h-6 px-2 text-[11px] text-muted-foreground hover:text-destructive'
                  >
                    <XCircle className='mr-1 size-3' />
                    {t('Clear', '清空')}
                  </Button>
                </div>
              </div>

              <MultiSelect
                options={groupOptions}
                selected={selectedGroups}
                onChange={setSelectedGroups}
                allowCreate={true}
                placeholder={t(
                  'Select groups to check sensitive words (unselected groups will bypass check)...',
                  '选择需要检测敏感词的分组（未选择的分组将直接放行，不检测）...'
                )}
                className='text-xs'
              />

              <p className='text-[11px] leading-relaxed text-muted-foreground'>
                {t(
                  'Only requests routed through the selected groups will be scanned for sensitive words. Unselected groups bypass detection completely (no blocking, no penalty fees).',
                  '仅对勾选的分组执行敏感词过滤与违规拦截；未选择的分组直接放行跳过检测，不拦截，不收费。'
                )}
              </p>
            </div>

            {/* 其它控制开关 */}
            <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
              {/* 过滤总开关 */}
              <div className='flex flex-col justify-between rounded-lg border bg-card p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <div className='flex items-center gap-1.5 text-xs font-medium'>
                    <Shield className='size-3.5 text-primary' />
                    <span>{t('Enable Filtering', '敏感词过滤')}</span>
                  </div>
                  <Switch
                    checked={filterEnabled}
                    onCheckedChange={setFilterEnabled}
                    size='sm'
                  />
                </div>
                <span className='mt-1 text-[11px] text-muted-foreground'>
                  {t('Global sensitive word scanning', '全局词库扫描总开关')}
                </span>
              </div>

              {/* 用户输入预检 */}
              <div className='flex flex-col justify-between rounded-lg border bg-card p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <div className='flex items-center gap-1.5 text-xs font-medium'>
                    <FileText className='size-3.5 text-primary' />
                    <span>{t('Check Prompts', '用户输入预检')}</span>
                  </div>
                  <Switch
                    checked={checkPrompt}
                    onCheckedChange={setCheckPrompt}
                    size='sm'
                  />
                </div>
                <span className='mt-1 text-[11px] text-muted-foreground'>
                  {t('Scan prompt before sending', '发送上游前扫描 Prompt')}
                </span>
              </div>

              {/* 立即停止生成 */}
              <div className='flex flex-col justify-between rounded-lg border bg-card p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <div className='flex items-center gap-1.5 text-xs font-medium'>
                    <Zap className='size-3.5 text-primary' />
                    <span>{t('Stop on Detection', '命中立即截断')}</span>
                  </div>
                  <Switch
                    checked={stopOnSensitive}
                    onCheckedChange={setStopOnSensitive}
                    size='sm'
                  />
                </div>
                <span className='mt-1 text-[11px] text-muted-foreground'>
                  {t('Immediately abort generation', '检测到敏感词立即停止')}
                </span>
              </div>
            </div>

            {/* 敏感词词库文本域 */}
            <div className='space-y-1.5'>
              <div className='flex items-center justify-between'>
                <Label htmlFor='sensitive-words-input' className='text-xs font-medium'>
                  {t('Blocked Keywords List', '敏感词词库列表')}
                </Label>
                <span className='text-[11px] text-muted-foreground'>
                  {t('Total keywords: {{count}}', '共计 {{count}} 个敏感词', { count: wordCount })}
                </span>
              </div>
              <Textarea
                id='sensitive-words-input'
                rows={8}
                placeholder={t(
                  'Enter one keyword per line, e.g.\nword1\nword2\n...',
                  '每行输入一个敏感词，无需分隔符，如：\nword1\nword2\n...'
                )}
                className='font-mono text-xs leading-relaxed resize-none'
                value={sensitiveWords}
                onChange={(e) => setSensitiveWords(e.target.value)}
              />
              <p className='text-[11px] text-muted-foreground'>
                {t(
                  'Each line represents a sensitive keyword. Case-insensitive matching is supported.',
                  '每一行代表一个敏感词，系统采用高性能 AC 自动机多模式串匹配。'
                )}
              </p>
            </div>
          </div>
        )}

        <DialogFooter className='gap-2 sm:gap-0'>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={() => refetch()}
            disabled={isLoading || isFetching || saving}
            className='mr-auto text-xs'
          >
            <RefreshCw className={`mr-1.5 size-3.5 ${isFetching ? 'animate-spin' : ''}`} />
            {t('Reload', '重新加载')}
          </Button>

          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => onOpenChange(false)}
            disabled={saving}
          >
            {t('Cancel', '取消')}
          </Button>

          <Button
            type='button'
            size='sm'
            onClick={handleSave}
            disabled={saving || isLoading}
            className='bg-amber-600 hover:bg-amber-700 text-white font-medium'
          >
            {saving ? (
              <Loader2 className='mr-1.5 size-3.5 animate-spin' />
            ) : (
              <Check className='mr-1.5 size-3.5' />
            )}
            {t('Save Configuration', '保存配置')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
