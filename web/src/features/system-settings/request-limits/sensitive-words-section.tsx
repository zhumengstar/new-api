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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { CheckCheck, Layers, XCircle } from 'lucide-react'
import { useEffect, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { MultiSelect, type Option } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getGroups } from '@/features/users/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const sensitiveSchema = z.object({
  CheckSensitiveEnabled: z.boolean(),
  CheckSensitiveOnPromptEnabled: z.boolean(),
  ChargeSensitiveWordsPromptEnabled: z.boolean().optional(),
  CheckSensitiveGroups: z.string().optional(),
  SensitiveWords: z.string().optional(),
})

type SensitiveFormValues = z.infer<typeof sensitiveSchema>

type SensitiveWordsSectionProps = {
  defaultValues: SensitiveFormValues
}

export function SensitiveWordsSection({
  defaultValues,
}: SensitiveWordsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const form = useForm<SensitiveFormValues>({
    resolver: zodResolver(sensitiveSchema),
    defaultValues,
  })

  useEffect(() => {
    form.reset(defaultValues)
  }, [defaultValues, form])

  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
  })

  const rawGroupsStr = form.watch('CheckSensitiveGroups') || ''
  const selectedGroups = useMemo(() => {
    try {
      if (rawGroupsStr.startsWith('[') && rawGroupsStr.endsWith(']')) {
        const parsed = JSON.parse(rawGroupsStr)
        if (Array.isArray(parsed)) {
          return parsed.map(String).map((s) => s.trim()).filter(Boolean)
        }
      } else if (rawGroupsStr.trim() !== '') {
        return rawGroupsStr
          .split(/[,，]+/)
          .map((s) => s.trim())
          .filter(Boolean)
      }
    } catch {
      // ignore
    }
    return []
  }, [rawGroupsStr])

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

  const onSubmit = async (values: SensitiveFormValues) => {
    const updates = Object.entries(values).filter(
      ([key, value]) =>
        value !== defaultValues[key as keyof SensitiveFormValues]
    )

    for (const [key, value] of updates) {
      await updateOption.mutateAsync({ key, value: String(value ?? '') })
    }
  }

  return (
    <SettingsSection title={t('Sensitive Words')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
            saveLabel='Save sensitive words'
          />
          <div className='space-y-4'>
            <FormField
              control={form.control}
              name='CheckSensitiveEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enable filtering')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Blocks messages when sensitive keywords are detected.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='CheckSensitiveOnPromptEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Inspect user prompts')}</FormLabel>
                    <FormDescription>
                      {t(
                        'When enabled, prompts are scanned before reaching upstream models.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='ChargeSensitiveWordsPromptEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Charge prompt tokens on sensitive block', '拦截敏感词时开启收取输入费用')}</FormLabel>
                    <FormDescription>
                      {t(
                        'When enabled, requests blocked by sensitive words or upstream content safety filters will still charge user prompt tokens to avoid abuse.',
                        '开启后，触发敏感词或上游安全审核拦截时，按实际输入 Prompt Token 扣除用户配额并记录日志。'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={!!field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </div>

          {/* 生效分组配置 */}
          <div className='rounded-lg border bg-card p-4 space-y-3'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex items-center gap-2'>
                <Layers className='size-4 text-primary' />
                <FormLabel className='text-sm font-semibold'>
                  {t('Enforcement Groups', '检测生效分组')}
                </FormLabel>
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
                  onClick={() => {
                    const all = groupOptions.map((opt) => opt.value)
                    form.setValue('CheckSensitiveGroups', JSON.stringify(all), { shouldDirty: true })
                  }}
                  className='h-7 px-2 text-xs text-muted-foreground hover:text-foreground'
                >
                  <CheckCheck className='mr-1 size-3.5' />
                  {t('Select All', '全选')}
                </Button>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={() => {
                    form.setValue('CheckSensitiveGroups', '[]', { shouldDirty: true })
                  }}
                  className='h-7 px-2 text-xs text-muted-foreground hover:text-destructive'
                >
                  <XCircle className='mr-1 size-3.5' />
                  {t('Clear', '清空')}
                </Button>
              </div>
            </div>

            <MultiSelect
              options={groupOptions}
              selected={selectedGroups}
              onChange={(nextGroups) => {
                form.setValue('CheckSensitiveGroups', JSON.stringify(nextGroups), { shouldDirty: true })
              }}
              allowCreate={true}
              placeholder={t(
                'Select groups to check sensitive words (unselected groups will bypass check)...',
                '选择需要检测敏感词的分组（未选择的分组将直接放行，不检测）...'
              )}
            />

            <p className='text-xs text-muted-foreground'>
              {t(
                'Only requests routed through the selected groups will be scanned for sensitive words. Unselected groups bypass detection completely (no blocking, no penalty fees).',
                '仅对勾选的分组执行敏感词过滤与违规拦截；未选择的分组直接放行跳过检测，不拦截，不收费。'
              )}
            </p>
          </div>

          <FormField
            control={form.control}
            name='SensitiveWords'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Blocked keywords')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={12}
                    placeholder={t('Enter one keyword per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Each line represents one keyword. Leave blank to disable the list but keep the switch states.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
