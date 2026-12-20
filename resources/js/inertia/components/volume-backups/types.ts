import type { ListboxOption } from '@/components/ui/Listbox.svelte';
import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** One schedule row of the backups index (VolumeBackupRows::scheduleRow() / databaseScheduleRow()). */
export type ScheduleRow = {
    key: string;
    uuid: string;
    kind: 'storage' | 'database';
    name: string;
    /** A database that is no longer in the Compose file (its backups are disabled). */
    removedFromCompose?: boolean;
    type: string;
    frequency: string;
    enabled: boolean;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    lastRunAt: number;
    lastRun: string;
    saveS3: boolean;
    s3Names: string[];
    s3Tooltip: string;
    executions: number;
    canBackup: boolean;
    backupTitle: string | null;
    /** The schedule page (application backups). */
    href?: string;
};

/** The "New scheduled backup" dialog (VolumeBackupController::createProps()). */
export type CreateProps = {
    targets: ListboxOption[];
    existing: Record<string, { frequency: string; url: string }>;
    url: string;
};

/** The settings of a schedule, in the keys of SaveVolumeBackupSchedule::RULES. */
export type ScheduleFields = {
    frequency: string;
    enabled: boolean;
    saveToS3: boolean;
    disableLocalBackup: boolean;
    stopDuringBackup: boolean;
    s3StorageIds: number[];
    retentionAmountLocally: number;
    retentionDaysLocally: number;
    retentionMaxStorageLocally: number;
    retentionAmountS3: number;
    retentionDaysS3: number;
    retentionMaxStorageS3: number;
    timeout: number;
    missingBackupNotificationDays: number;
};

/** One execution row (VolumeBackupRows::executionRow()). */
export type ExecutionRow = {
    id: number;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    filename: string | null;
    title: string;
    runningFor: string | null;
    finishedAt: string | null;
    finishedAgo: string | null;
    duration: string | null;
    size: string;
    localDeleted: boolean;
    replicas: { id: number; label: string; status: string | null; type: StatusBadgeType; title: string | null }[];
    legacyS3: { status: string; type: StatusBadgeType } | null;
    recoveryPending: boolean;
    recoveryNeedsAttention: boolean;
    recoveryErrorLabel: string;
    recoveryTitle: string | null;
    downloadable: boolean;
    deleteActions: string[];
    deleteCheckboxes: { id: string; label: string }[];
    message: string | null;
};

export type ExecutionsPage = { total: number; page: number; lastPage: number; perPage: number; from: number; to: number; executions: ExecutionRow[] };

/** A schedule with its settings and endpoints (VolumeBackupController::scheduleProps()). */
export type ScheduleProps = {
    uuid: string;
    targetType: string;
    targetName: string;
    timezone: string;
    s3Storages: ListboxOption[];
    fields: ScheduleFields;
    canUpdate: boolean;
    canDelete: boolean;
    s3Downloads: boolean;
    executions: ExecutionsPage | null;
    urls: {
        save: string;
        toggle: string;
        toggleS3: string;
        run: string;
        destroy: string;
        cleanupFailed: string;
        cleanupDeleted: string;
        retry: string;
        deleteExecution: string;
        download: string;
        executions: string;
        downloadStatus: string;
        storages: string;
    };
};

/** One row of the service executions list (ServiceBackupExecutions::page()). */
export type ServiceExecutionRow = {
    id: string;
    uuid: string;
    target: string;
    type: string;
    schedule: string;
    s3Tooltip: string | null;
    status: string;
    statusLabel: string;
    statusType: StatusBadgeType;
    title: string;
    started: string;
    startedAgo: string;
    runningFor: string | null;
    finishedAt: string;
    finishedAgo: string;
    duration: string;
    size: string;
    filename: string | null;
    message: string | null;
    downloadUrl: string | null;
};

export type ServiceExecutionsPage = {
    total: number;
    page: number;
    lastPage: number;
    perPage: number;
    from: number;
    to: number;
    sort: string;
    s3Downloads: boolean;
    executions: ServiceExecutionRow[];
};
