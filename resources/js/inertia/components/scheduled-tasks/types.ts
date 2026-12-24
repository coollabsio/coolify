import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** One task of Sections\ScheduledTasksSection::props(). */
export type Task = {
    uuid: string;
    name: string;
    enabled: boolean;
    disabledReason: string | null;
    /** "Hidden (only admins can view)" for users who may not update the resource. */
    command: string;
    frequency: string;
    container: string | null;
    timeout: number;
    useShell: boolean;
    /** The status of the latest execution. */
    status: string | null;
};

/** The sectionProps of components/resource/sections/ScheduledTasks.svelte. */
export type ScheduledTasksProps = {
    type: 'application' | 'service' | 'cluster-application';
    canUpdate: boolean;
    canDelete: boolean;
    isRunning: boolean;
    containerNames: string[];
    serverTimezone: string;
    openTask: string | null;
    logLinesPerPage: number;
    tasks: Task[];
    /** `task` holds the placeholder __TASK__ for the task UUID. */
    urls: { add: string; task: string };
};

/** One execution of ScheduledTasksSection::executions(). */
export type Execution = {
    id: number;
    status: string;
    createdAt: string;
    duration: string | null;
    finishedAgo: string;
    hasOutput: boolean;
};

export type SelectedExecution = { id: number; status: string; lines: string[]; hasOutput: boolean };

/** The badge of a task status or an execution status (all.blade.php, executions.blade.php). */
export function taskStatus(status: string | null, fallback = 'Not run yet'): { label: string; type: StatusBadgeType } {
    switch (status) {
        case 'success':
            return { label: 'Success', type: 'success' };
        case 'failed':
            return { label: 'Failed', type: 'error' };
        case 'running':
            return { label: 'Running', type: 'warning' };
        default:
            return { label: fallback, type: 'neutral' };
    }
}

/** The URL of a task endpoint: urls.task with the UUID, plus the action suffix (toggle, execute, delete, executions). */
export function taskUrl(props: ScheduledTasksProps, uuid: string, suffix = ''): string {
    return props.urls.task.replace('__TASK__', encodeURIComponent(uuid)) + (suffix ? `/${suffix}` : '');
}
