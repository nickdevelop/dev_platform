// Task status and type helpers for UI display
import type { RunStatus, ScheduleType, TaskStatus, TaskType } from '../../api/tasks'
import { formatListTime } from '../../shared/format'

export function getTaskTypeLabel(type: TaskType): string {
  switch (type) {
    case 'flow':
      return '流程任务'
    case 'standard':
    default:
      return '普通任务'
  }
}

export function getScheduleTypeLabel(type: ScheduleType): string {
  switch (type) {
    case 'once':
      return '定时执行'
    case 'cron':
      return '周期执行'
    case 'manual':
    default:
      return '手动执行'
  }
}

// The el-tag palette is the platform's only status vocabulary (§1.3): running
// reads as `primary`, a finished run as `success` / `danger`, an idle one as
// `info`. Hand-tinted `bg-amber-50 dark:bg-amber-950/40` chips are not allowed.
export function getRunStatusTagType(
  status?: RunStatus | string,
): 'primary' | 'success' | 'danger' | 'info' {
  switch (status) {
    case 'running':
      return 'primary'
    case 'success':
      return 'success'
    case 'failed':
      return 'danger'
    default:
      return 'info'
  }
}

export function getRunStatusLabel(status?: RunStatus | string): string {
  switch (status) {
    case 'running':
      return '运行中'
    case 'success':
      return '执行成功'
    case 'failed':
      return '执行失败'
    default:
      return '未执行'
  }
}

// The one list-time writing shared with every other table column (§1.1).
export function formatDateTime(dateStr?: string): string {
  return formatListTime(dateStr)
}
