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
import { flexRender, type Row } from '@tanstack/react-table'
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupBadge } from '@/components/group-badge'
import { ROLE } from '@/lib/roles'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { CHANNEL_STATUS } from '../constants'
import { isTagAggregateRow, parseGroupsList, sortGroupsByRatio } from '../lib'
import type { Channel } from '../types'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'
import { useChannels } from './channels-provider'

const SENSITIVE_MASK = '••••'

/**
 * Bespoke channel card for the card view. Reuses every column's existing cell
 * renderer via `flexRender`, so the table's information and interactions are
 * preserved: row selection, provider/multi-key/IO.NET type badge, id,
 * name/remark + warning icons, status (with tooltips), groups, inline
 * priority/weight spinners, balance refresh, response/test times, tag
 * expand-collapse, and the per-row (or per-tag) actions menu.
 */
function ChannelCardComponent({
  row,
  isSelected,
  groupRatio,
}: {
  row: Row<Channel>
  isSelected: boolean
  groupRatio: Record<string, number>
}) {
  const { t } = useTranslation()
  const { sensitiveVisible, setCurrentEditGroup, setOpen } = useChannels()
  const currentUser = useAuthStore((s) => s.auth.user)
  const isAdmin = (currentUser?.role ?? 0) >= ROLE.ADMIN
  const isTagRow = isTagAggregateRow(row.original)
  const cells = row.getAllCells()

  const renderCell = (id: string) => {
    const cell = cells.find((c) => c.column.id === id)
    if (!cell || !cell.column.columnDef.cell) {
      return null
    }
    return flexRender(cell.column.columnDef.cell, cell.getContext())
  }

  const fieldLabels: Record<string, string> = {
    used_quota: t('Used Quota'),
    channel_ratio: t('Channel Ratio'),
    balance: t('Site Balance'),
    response_time: t('Response'),
    test_time: t('Last Tested'),
  }

  const groups = sortGroupsByRatio(
    parseGroupsList(row.original.group ?? ''),
    groupRatio
  )

  const selectCell = renderCell('select')
  const typeCell = renderCell('type')
  const nameCell = renderCell('name')
  const statusCell = renderCell('status')
  const actionsCell = renderCell('actions')
  const priorityCell = renderCell('priority')
  const weightCell = renderCell('weight')
  const usedQuotaCell = renderCell('used_quota')
  const channelRatioCell = renderCell('channel_ratio')
  const balanceCell = renderCell('balance')
  const responseCell = renderCell('response_time')
  const testCell = renderCell('test_time')

  const labelClass = 'text-muted-foreground text-[11px] font-medium select-none'

  // In card view the enable/disable state is already conveyed by the inline
  // power toggle, so the plain "Enabled"/"Disabled" badge is redundant. Keep
  // only the informative states (e.g. auto-disabled, unknown) and tag rows.
  const showStatusBadge =
    isTagRow ||
    (row.original.status !== CHANNEL_STATUS.ENABLED &&
      row.original.status !== CHANNEL_STATUS.MANUAL_DISABLED)

  return (
    <ChannelRowActionsLayoutContext.Provider value='card'>
      <div
        data-state={isSelected ? 'selected' : undefined}
        className='flex flex-col gap-3'
      >
        {/* Row 1: selection + type, with status badge + actions menu */}
        <div className='flex items-center justify-between gap-2'>
          <div className='flex min-w-0 flex-1 items-center gap-2'>
            {!isTagRow && selectCell && (
              <span className='shrink-0'>{selectCell}</span>
            )}
            <div className='min-w-0 overflow-hidden'>{typeCell}</div>
          </div>
          <div className='flex shrink-0 items-center gap-1.5'>
            {showStatusBadge && statusCell}
            {actionsCell}
          </div>
        </div>

        {/* Body: on mobile stack name full-width above a clean 2-col metrics grid;
          on sm+ keep the classic two-column split layout. */}
        <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
          {/* Left column (full width on mobile) */}
          <div className='flex min-w-0 flex-1 flex-col gap-2.5 overflow-hidden'>
            <div className='min-w-0 text-sm'>
              {!isTagRow && (
                <div className={labelClass}>
                  #{sensitiveVisible ? row.original.id : SENSITIVE_MASK}
                </div>
              )}
              <div className='break-words'>{nameCell}</div>
            </div>
            <div className='grid grid-cols-2 gap-x-3 gap-y-2.5 sm:flex sm:flex-col sm:gap-3'>
              <div className='min-w-0'>
                <div className={cn('mb-0.5 sm:mb-1', labelClass)}>
                  {fieldLabels.used_quota}
                </div>
                <div className='min-w-0 overflow-hidden text-sm'>
                  {usedQuotaCell ?? (
                    <span className='text-muted-foreground'>-</span>
                  )}
                </div>
              </div>
              <div className='min-w-0'>
                <div className={cn('mb-0.5 sm:mb-1', labelClass)}>
                  {fieldLabels.channel_ratio}
                </div>
                <div className='min-w-0 overflow-hidden text-sm'>
                  {channelRatioCell ?? (
                    <span className='text-muted-foreground'>-</span>
                  )}
                </div>
              </div>
              <div className='col-span-2 min-w-0 sm:col-span-1'>
                <div className={cn('mb-0.5 sm:mb-1', labelClass)}>
                  {fieldLabels.balance}
                </div>
                <div className='min-w-0 overflow-hidden text-sm'>
                  {balanceCell ?? (
                    <span className='text-muted-foreground'>-</span>
                  )}
                </div>
              </div>
            </div>
          </div>

          {/* Right column: clean 2-col metrics grid on mobile (full width, easy to tap),
            compact auto-sized grid on sm+. */}
          <div className='bg-muted/20 grid shrink-0 grid-cols-2 items-center gap-x-3 gap-y-1.5 rounded-lg border border-border/50 p-2.5 sm:grid-cols-[auto_auto] sm:gap-y-1 sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0'>
            <span className={labelClass}>{t('Priority')}</span>
            <span className={labelClass}>{t('Weight')}</span>
            <div className='flex justify-start'>{priorityCell}</div>
            <div className='flex justify-start'>{weightCell}</div>
            <span className={cn('mt-1.5 sm:mt-2', labelClass)}>
              {fieldLabels.response_time}
            </span>
            <span className={cn('mt-1.5 sm:mt-2', labelClass)}>
              {fieldLabels.test_time}
            </span>
            <div className='overflow-hidden text-sm'>
              {responseCell ?? <span className='text-muted-foreground'>-</span>}
            </div>
            <div className='overflow-hidden text-sm'>
              {testCell ?? <span className='text-muted-foreground'>-</span>}
            </div>
          </div>
        </div>

        {/* Last row: wrap groups cleanly on mobile to save vertical space */}
        <div className='min-w-0'>
          {groups.length > 0 ? (
            <div className='flex flex-row flex-wrap items-start gap-1.5 sm:flex-col'>
              {groups.map((g) => {
                const isAuto = g === 'auto'
                const canEdit = isAdmin && !isAuto
                const badge = (
                  <GroupBadge
                    group={g}
                    label={sensitiveVisible ? undefined : SENSITIVE_MASK}
                    ratio={groupRatio[g]}
                    size='sm'
                    containerClassName='max-w-full'
                    className={cn(
                      'max-w-none whitespace-normal break-words text-left',
                      canEdit && 'cursor-pointer hover:opacity-85 transition-opacity'
                    )}
                  />
                )

                if (!canEdit) {
                  return <span key={g}>{badge}</span>
                }

                return (
                  <button
                    key={g}
                    type='button'
                    onClick={(e) => {
                      e.stopPropagation()
                      setCurrentEditGroup(g)
                      setOpen('edit-group')
                    }}
                    title={t('Click to edit group name and default ratio')}
                    className='group/gbtn text-left max-w-full focus:outline-none focus-visible:ring-1 focus-visible:ring-ring rounded-md transition-transform hover:scale-[1.02]'
                  >
                    {badge}
                  </button>
                )
              })}
            </div>
          ) : (
            <span className='text-muted-foreground text-sm'>-</span>
          )}
        </div>
      </div>
    </ChannelRowActionsLayoutContext.Provider>
  )
}

/**
 * Memoized so each card only re-renders when its own react-table row reference
 * changes, instead of every card re-rendering whenever the parent table state
 * (filters, pagination, sensitive toggle, etc.) updates.
 */
export const ChannelCard = memo(ChannelCardComponent)
