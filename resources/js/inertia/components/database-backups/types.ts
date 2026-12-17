import type { BackupScheduleProps } from '@/components/settings/backup/BackupSchedule.svelte';
import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** The props of App\Http\Controllers\Web\Database\DatabaseBackupsController::render(). */
export type DatabaseBackupsDatabase = { name: string; uuid: string; isRunning: boolean; needsCustomType: boolean };

export type DatabaseBackupsCan = { update: boolean; manageBackups: boolean; delete: boolean };

/** One row of DatabaseBackupsController::schedules() (livewire/project/database/scheduled-backups.blade.php). */
export type ScheduleRow = {
    uuid: string;
    frequency: string;
    enabled: boolean;
    hasLatest: boolean;
    statusLabel: string;
    statusType: StatusBadgeType;
    s3: { enabled: boolean; names: string[]; tooltip: string | null };
    lastRun: string;
    executionsCount: number;
};

/** One row of DatabaseBackupsController::executionsPage() (ExecutionHistory::formatExecution()). */
export type ExecutionRow = {
    id: number;
    uuid: string;
    schedule: string;
    s3Names: string[];
    s3Tooltip: string | null;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    startedAt: string;
    startedAgo: string;
    finishedAt: string;
    finishedAgo: string;
    duration: string | null;
    runningFor: string | null;
    size: string;
    message: string | null;
    filename: string | null;
    localStorageDeleted: boolean;
    hasLiveS3Copies: boolean;
    downloadUrl: string | null;
};

export type ExecutionsPage = {
    rows: ExecutionRow[];
    total: number;
    from: number;
    to: number;
    currentPage: number;
    lastPage: number;
    perPage: number;
    sort: string;
    s3Downloads: boolean;
};

/** The schedule dialog (BackupEdit) of DatabaseBackupsController::scheduleDialog(). */
export type ScheduleDialogProps = BackupScheduleProps & {
    selection: { kind: 'list' | 'input'; label: string; helper: string } | null;
    deleteCheckboxes: { id: string; label: string }[];
    urls: { schedule: string; toggle: string; toggleS3: string; backupNow: string; delete: string; storages: string };
};

export type DatabaseBackupsUrls = {
    create: string;
    customType: string;
    backupNow: string;
    executions: string;
    deleteExecution: string;
    download: string;
    downloadStatus: string;
    cleanupFailed: string;
    cleanupDeleted: string;
};

/** The state endpoint of components/database-import/DatabaseImport.svelte. */
export type ImportState = { url: string };
