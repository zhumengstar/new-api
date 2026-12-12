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
import { type Table } from '@tanstack/react-table'
import { Loader2, Trash2, UserCheck, UserX } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import { deleteUser, manageUser } from '../api'
import { type User } from '../types'
import { useUsers } from './users-provider'

interface DataTableBulkActionsProps {
  table: Table<User>
}

type BulkActionType = 'enable' | 'disable' | 'delete'

const ADMIN_ROLE_THRESHOLD = 10
const BATCH_CONCURRENCY = 5

async function runWithConcurrency<T>(
  items: T[],
  concurrency: number,
  worker: (item: T) => Promise<boolean>
): Promise<{ successCount: number; failCount: number }> {
  let successCount = 0
  let failCount = 0
  const queue = [...items]

  const runWorker = async () => {
    while (queue.length > 0) {
      const item = queue.shift()
      if (!item) break
      try {
        const ok = await worker(item)
        if (ok) {
          successCount += 1
        } else {
          failCount += 1
        }
      } catch {
        failCount += 1
      }
    }
  }

  const workerCount = Math.min(concurrency, items.length)
  if (workerCount > 0) {
    await Promise.all(Array.from({ length: workerCount }, () => runWorker()))
  }
  return { successCount, failCount }
}

export function DataTableBulkActions({ table }: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const { triggerRefresh } = useUsers()
  const [confirmAction, setConfirmAction] = useState<'disable' | 'delete' | null>(
    null
  )
  const [activeAction, setActiveAction] = useState<BulkActionType | null>(null)

  const isBusy = activeAction !== null
  const selectedUsers = table
    .getFilteredSelectedRowModel()
    .rows.map((row) => row.original)
  const manageableUsers = selectedUsers.filter(
    (user) => (user.role ?? 0) < ADMIN_ROLE_THRESHOLD
  )
  const skippedAdminCount = selectedUsers.length - manageableUsers.length

  const handleBatchEnable = async () => {
    if (selectedUsers.length === 0) return
    setActiveAction('enable')
    try {
      const targets = selectedUsers.filter((u) => u.status !== 1)
      if (targets.length === 0) {
        toast.info('所选用户均已处于启用状态')
        return
      }
      const { successCount, failCount } = await runWithConcurrency(
        targets,
        BATCH_CONCURRENCY,
        async (user) => {
          const result = await manageUser(user.id, 'enable')
          return Boolean(result.success)
        }
      )
      if (successCount > 0 && failCount === 0) {
        toast.success(`已启用 ${successCount} 个用户`)
      } else if (successCount > 0 && failCount > 0) {
        toast.warning(`已启用 ${successCount} 个用户，${failCount} 个失败`)
      } else {
        toast.error(`批量启用失败（共 ${failCount} 个）`)
      }
      table.resetRowSelection()
      triggerRefresh()
    } finally {
      setActiveAction(null)
    }
  }

  const handleBatchDisable = async () => {
    if (manageableUsers.length === 0) {
      toast.error(t('所选均为管理员账号，无法批量禁用'))
      setConfirmAction(null)
      return
    }
    setActiveAction('disable')
    try {
      const targets = manageableUsers.filter((u) => u.status !== 2)
      if (targets.length === 0) {
        toast.info('所选普通用户均已处于禁用状态')
        setConfirmAction(null)
        return
      }
      const { successCount, failCount } = await runWithConcurrency(
        targets,
        BATCH_CONCURRENCY,
        async (user) => {
          const result = await manageUser(user.id, 'disable')
          return Boolean(result.success)
        }
      )
      if (successCount > 0 && failCount === 0) {
        toast.success(
          skippedAdminCount > 0
            ? `已禁用 ${successCount} 个用户（已跳过 ${skippedAdminCount} 个管理员账号）`
            : `已禁用 ${successCount} 个用户`
        )
      } else if (successCount > 0 && failCount > 0) {
        toast.warning(`已禁用 ${successCount} 个用户，${failCount} 个失败`)
      } else {
        toast.error(`批量禁用失败（共 ${failCount} 个）`)
      }
      setConfirmAction(null)
      table.resetRowSelection()
      triggerRefresh()
    } finally {
      setActiveAction(null)
    }
  }

  const handleBatchDelete = async () => {
    if (manageableUsers.length === 0) {
      toast.error(t('不能批量删除管理员账号'))
      setConfirmAction(null)
      return
    }

    setActiveAction('delete')
    try {
      const { successCount, failCount } = await runWithConcurrency(
        manageableUsers,
        BATCH_CONCURRENCY,
        async (user) => {
          const result = await deleteUser(user.id)
          return Boolean(result.success)
        }
      )

      if (successCount > 0 && failCount === 0) {
        toast.success(
          skippedAdminCount > 0
            ? `已删除 ${successCount} 个用户（已跳过 ${skippedAdminCount} 个管理员账号）`
            : `已删除 ${successCount} 个用户`
        )
      } else if (successCount > 0 && failCount > 0) {
        toast.warning(`已删除 ${successCount} 个用户，${failCount} 个删除失败`)
      } else {
        toast.error(`批量删除失败（共 ${failCount} 个）`)
      }

      setConfirmAction(null)
      table.resetRowSelection()
      triggerRefresh()
    } finally {
      setActiveAction(null)
    }
  }

  const previewNames = manageableUsers
    .slice(0, 5)
    .map((u) => u.username)
    .join('、')

  const isDeleteConfirm = confirmAction === 'delete'

  return (
    <>
      <BulkActionsToolbar table={table} entityName='user'>
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='outline'
                size='icon'
                className='size-8'
                onClick={handleBatchEnable}
                disabled={isBusy || selectedUsers.length === 0}
                aria-label='批量启用'
              />
            }
          >
            {activeAction === 'enable' ? (
              <Loader2 className='size-4 animate-spin' />
            ) : (
              <UserCheck className='size-4 text-emerald-600' />
            )}
          </TooltipTrigger>
          <TooltipContent>
            <p>批量启用所选用户</p>
          </TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='outline'
                size='icon'
                className='size-8'
                onClick={() => {
                  if (manageableUsers.length === 0) {
                    toast.error(t('所选均为管理员账号，无法批量禁用'))
                    return
                  }
                  setConfirmAction('disable')
                }}
                disabled={isBusy || selectedUsers.length === 0}
                aria-label='批量禁用'
              />
            }
          >
            {activeAction === 'disable' ? (
              <Loader2 className='size-4 animate-spin' />
            ) : (
              <UserX className='size-4 text-amber-600' />
            )}
          </TooltipTrigger>
          <TooltipContent>
            <p>批量禁用所选用户</p>
          </TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='destructive'
                size='icon'
                className='size-8'
                onClick={() => {
                  if (manageableUsers.length === 0) {
                    toast.error(t('所选均为管理员账号，无法批量删除'))
                    return
                  }
                  setConfirmAction('delete')
                }}
                disabled={isBusy || selectedUsers.length === 0}
                aria-label='批量删除'
              />
            }
          >
            {activeAction === 'delete' ? (
              <Loader2 className='size-4 animate-spin' />
            ) : (
              <Trash2 className='size-4' />
            )}
          </TooltipTrigger>
          <TooltipContent>
            <p>批量删除所选用户</p>
          </TooltipContent>
        </Tooltip>
      </BulkActionsToolbar>

      <ConfirmDialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!isBusy && !open) setConfirmAction(null)
        }}
        title={isDeleteConfirm ? '确认批量删除？' : '确认批量禁用？'}
        desc={
          <div className='space-y-1.5'>
            <p>
              {isDeleteConfirm ? '将永久删除选中的 ' : '将禁用选中的 '}
              <span className='font-semibold'>{manageableUsers.length}</span>{' '}
              个用户{isDeleteConfirm ? '，此操作不可撤销。' : '。'}
            </p>
            {previewNames ? (
              <p className='text-muted-foreground text-xs'>
                包含：{previewNames}
                {manageableUsers.length > 5
                  ? ` 等 ${manageableUsers.length} 个用户`
                  : ''}
              </p>
            ) : null}
            {skippedAdminCount > 0 ? (
              <p className='text-xs text-amber-600'>
                已自动跳过 {skippedAdminCount} 个管理员账号。
              </p>
            ) : null}
          </div>
        }
        confirmText={
          isBusy
            ? isDeleteConfirm
              ? '删除中...'
              : '禁用中...'
            : isDeleteConfirm
              ? '确认删除'
              : '确认禁用'
        }
        destructive={isDeleteConfirm}
        isLoading={isBusy}
        handleConfirm={isDeleteConfirm ? handleBatchDelete : handleBatchDisable}
      />
    </>
  )
}
