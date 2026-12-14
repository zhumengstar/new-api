import { createFileRoute, redirect } from '@tanstack/react-router'

import { ScheduledTasksPage } from '@/features/scheduled-tasks'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute('/_authenticated/scheduled-tasks/')({
  beforeLoad: () => {
    const { auth } = useAuthStore.getState()

    if (!auth.user || auth.user.role < ROLE.ADMIN) {
      throw redirect({
        to: '/403',
      })
    }
  },
  component: ScheduledTasksPage,
})
