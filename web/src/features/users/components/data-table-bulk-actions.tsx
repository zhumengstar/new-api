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
import { Loader2, Trash2 } from 'lucide-react'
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

import { deleteUser } from '../api'
import { type User } from '../types'
import { useUsers } from './users-provider'

interface DataTableBulkActionsProps {
  table: Table<User>
}

const ADMIN_ROLE_THRESHOLD = 10
const DELETE_CONCURRENCY = 5

export function DataTableBulkActions({ table }: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const { triggerRefresh } = useUsers()
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const [isDeleting, setIsDeleting] = useState(false)

  const selectedUsers = table
    .getFilteredSelectedRowModel()
    .rows.map((row) => row.original)
  const deletableUsers = selectedUsers.filter(
    (user) => (user.role ?? 0) < ADMIN_ROLE_THRESHOLD
  )
  const skippedAdminCount = selectedUsers.length - deletableUsers.length

  const handleBatchDelete = async () => {
    if (deletableUsers.length === 0) {
      toast.error(t('不能批量删除管理员账号'))
      setShowDeleteConfirm(false)
      return
    }

    setIsDeleting(true)
    let successCount = 0
    let failCount = 0
    const queue = [...deletableUsers]

    const runWorker = async () => {
      while (queue.length > 0) {
        const user = queue.shift()
        if (!user) break
        try {
          const result = await deleteUser(user.id)
          if (result.success) {
            successCount += 1
          } else {
            failCount += 1
          }
        } catch {
          failCount += 1
        }
      }
    }

    try {
      const workerCount = Math.min(DELETE_CONCURRENCY, deletableUsers.length)
      await Promise.all(Array.from({ length: workerCount }, () => runWorker()))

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

      setShowDeleteConfirm(false)
      table.resetRowSelection()
      triggerRefresh()
    } finally {
      setIsDeleting(false)
    }
  }

  const previewNames = deletableUsers
    .slice(0, 5)
    .map((u) => u.username)
    .join('、')

  return (
    <>
      <BulkActionsToolbar table={table} entityName='user'>
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='destructive'
                size='icon'
                className='size-8'
                onClick={() => {
                  if (deletableUsers.length === 0) {
                    toast.error(t('所选均为管理员账号，无法批量删除'))
                    return
                  }
                  setShowDeleteConfirm(true)
                }}
                disabled={isDeleting || selectedUsers.length === 0}
                aria-label={t('Delete selected users')}
              />
            }
          >
            {isDeleting ? (
              <Loader2 className='size-4 animate-spin' />
            ) : (
              <Trash2 className='size-4' />
            )}
          </TooltipTrigger>
          <TooltipContent>
            <p>{t('Delete selected users')}</p>
          </TooltipContent>
        </Tooltip>
      </BulkActionsToolbar>

      <ConfirmDialog
        open={showDeleteConfirm}
        onOpenChange={(open) => {
          if (!isDeleting) setShowDeleteConfirm(open)
        }}
        title={t('Are you sure?')}
        desc={
          <div className='space-y-1.5'>
            <p>
              将永久删除选中的{' '}
              <span className='font-semibold'>{deletableUsers.length}</span>{' '}
              个用户，此操作不可撤销。
            </p>
            {previewNames ? (
              <p className='text-muted-foreground text-xs'>
                包含：{previewNames}
                {deletableUsers.length > 5
                  ? ` 等 ${deletableUsers.length} 个用户`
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
        confirmText={isDeleting ? t('Deleting...') : t('Delete')}
        destructive
        isLoading={isDeleting}
        handleConfirm={handleBatchDelete}
      />
    </>
  )
}
