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
import { ChevronDown } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { cn } from '@/lib/utils'

type DataTableMobileFilterPanelProps = {
  children: ReactNode
  actions: ReactNode
  compact?: boolean
  className?: string
}

export function DataTableMobileFilterPanel(
  props: DataTableMobileFilterPanelProps
) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(true)

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className={cn(
        'bg-card/50 flex min-w-0 flex-col rounded-lg border p-2',
        open && 'gap-2',
        props.className
      )}
    >
      <CollapsibleContent>{props.children}</CollapsibleContent>
      <div className='flex min-w-0 flex-nowrap items-center gap-1.5'>
        <CollapsibleTrigger
          aria-label={open ? t('Collapse') : t('Expand')}
          render={
            <Button
              variant='ghost'
              size='icon'
              className='text-muted-foreground hover:text-foreground size-8 shrink-0'
            />
          }
        >
          <ChevronDown
            aria-hidden='true'
            className={cn(
              'size-4 transition-transform duration-200',
              open && 'rotate-180'
            )}
          />
        </CollapsibleTrigger>
        <div
          role='group'
          aria-label={t('Actions')}
          className='flex min-w-0 flex-1 flex-nowrap items-center gap-1.5 overflow-x-auto'
        >
          {props.actions}
        </div>
      </div>
    </Collapsible>
  )
}
