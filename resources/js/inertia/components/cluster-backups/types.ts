import type { ScheduleRow } from '@/components/volume-backups/types';
import type { ListboxOption } from '@/components/ui/Listbox.svelte';
import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

/** The "New scheduled backup" dialog of ClusterBackupsSection. `volumes` is null for a database schedule. */
export type CreateSchedule = {
    url: string;
    volumes: ListboxOption[] | null;
    s3Options: ListboxOption[];
    s3StorageId: string | null;
};

export type DatabaseScheduleRow = {
    uuid: string;
    href: string;
    frequency: string;
    content: string;
    enabled: boolean;
    statusLabel: string;
    statusType: StatusBadgeType;
    lastRun: string | null;
    s3: string | null;
    executions: number;
};

/** ClusterDatabaseImport::data() with the endpoints of the dialog. */
export type ImportProps = {
    importActive: boolean;
    upload: { filename: string; summary: string } | null;
    nodeSupportsImport: boolean;
    nodeSupportsHostFile: boolean;
    canUseServerFile: boolean;
    hasDatabases: boolean;
    isPostgres: boolean;
    typeLabel: string;
    accepted: string;
    s3Storages: ListboxOption[];
    urls: { upload: string; uploaded: string; discard: string; checkS3: string; checkServer: string; start: string };
};

export type DatabaseList = {
    supportsDumps: boolean;
    enabled: number;
    executions: number;
    schedules: DatabaseScheduleRow[];
    create: CreateSchedule | null;
    import: ImportProps | null;
};

export type VolumeList = {
    enabled: number;
    executions: number;
    schedules: ScheduleRow[];
    addStorageUrl: string | null;
    create: CreateSchedule | null;
};

export type Execution = {
    id: number;
    running: boolean;
    statusLabel: string;
    statusType: StatusBadgeType;
    database: string | null;
    filename: string | null;
    sha256: string | null;
    runningFor: string | null;
    finishedAt: string | null;
    finishedAgo: string | null;
    size: string;
    replicas: { id: number; label: string; status: string | null; type: StatusBadgeType }[];
    canRestore: boolean;
    inS3: boolean;
    confirmationText: string;
    message: string | null;
};

export type ScheduleForm = {
    frequency: string;
    s3StorageId: string;
    retentionAmountS3: number;
    retentionDaysS3: number;
    retentionMaxStorageS3: number;
    timeout: number;
    missingBackupNotificationDays: number;
    /** A database schedule. */
    databasesToBackup?: string;
    dumpAll?: boolean;
    /** A volume schedule. */
    stopDuringBackup?: boolean;
};

export type Schedule = {
    kind: 'database' | 'volume';
    uuid: string;
    title: string;
    deleteConfirmation: string;
    databaseName: string;
    enabled: boolean;
    nodeSupportsBackups: boolean;
    hasDatabases: boolean;
    target: { type: string; summary: string } | null;
    form: ScheduleForm;
    timezone: string;
    s3Options: ListboxOption[];
    executions: { total: number; page: number; lastPage: number; from: number; to: number; rows: Execution[] };
    urls: { save: string; toggle: string; run: string; delete: string; deleteExecution: string; restore: string | null };
};

/** Sections\ClusterBackupsSection::props(). */
export type ClusterBackupsProps = {
    isDatabase: boolean;
    canUpdate: boolean;
    canDelete: boolean;
    callouts: { type: string; title: string; text: string; error: string | null }[];
    databases: DatabaseList | null;
    volumes: VolumeList | null;
    schedule: Schedule | null;
    urls: { index: string; s3Storages: string };
};
