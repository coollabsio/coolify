import type { CreateProps } from '@/components/volume-backups/types';

/** One volume row (ListResourceVolumes forms + PersistentStorageSection::block()). */
export type VolumeRow = {
    id: number;
    name: string;
    mountPath: string;
    isPreviewSuffixEnabled: boolean;
    isReadOnly: boolean;
    isShared: boolean;
    /** An existing Docker volume (or an external Compose volume): its name never changes. */
    isExternal: boolean;
    canDeleteStale: boolean;
    canDeleteToApplyDriverOptions: boolean;
    replacedExternalVolume: string | null;
    replacedHostPath: string | null;
    ignoresDriverOptions: boolean;
    usedByContainers: string[];
    hostPath: string | null;
    sqlite: { name: string; href: string } | null;
    backup: { enabled: boolean; s3: boolean; url: string | null };
};

export type VolumeTable = {
    supportsPreviewSuffix: boolean;
    showActionsColumn: boolean;
    showBackupAction: boolean;
    isComposeOrService: boolean;
    hasSourcePaths: boolean;
    /** method_exists($resource, 'isBackupSolutionAvailable') && $resource->isBackupSolutionAvailable(): the database schedule dialog. */
    isBackupSolutionAvailable: boolean;
    databaseBackupUrl: string | null;
    rows: VolumeRow[];
};

/** One file or directory mount (Livewire FileStorage, PersistentStorageSection::fileMount()). */
export type FileMount = {
    id: number;
    fsPath: string;
    /** $fs_path of FileStorage: the confirmation text of its dialogs. */
    confirmationPath: string;
    mountPath: string;
    isDirectory: boolean;
    isHostFile: boolean;
    isTooLarge: boolean;
    isBinary: boolean;
    isBasedOnGit: boolean;
    isPreviewSuffixEnabled: boolean;
    isReadOnly: boolean;
    /** The Docker Compose file does not mount it anymore: only its record can be deleted. */
    isDetachedFromCompose: boolean;
    isPreserveRepository: boolean;
    /** Null for users who may not update the resource (the content can contain secrets). */
    content: string | null;
    variableFsPath: string | null;
    /** The source path as the table shows it: `./…` inside a content directory of the resource. */
    displaySourcePath: string;
    /** It keeps its host path while its Compose source gives another one ("Kept path"). */
    keepsHostPath: boolean;
    newHostPath: string | null;
    /** FileStorageMount::savedVersion() of the shown values; a save stops when the record changed after it. */
    loadedVersion: string;
    hasEnabledBackup: boolean;
    backupUrl: string | null;
    deletionActions: string[];
    deletionCheckboxes: { id: string; label: string }[];
    isYamlFile: boolean;
};

export type ExternalVolume = { key: string; dockerName: string; service: string; mountPaths: string[] };

/** One Livewire Storage component (PersistentStorageSection::block()). */
export type StorageBlock = {
    target: string;
    key: string;
    uuid: string;
    title: string;
    sectionId: string;
    isApplicationOrDatabase: boolean;
    /** An Application (directory backups exist for applications only). */
    isApplication: boolean;
    isGitBased: boolean;
    isCompose: boolean;
    /** The PR suffix column of the file and directory tables. */
    filePreviewSuffix: boolean;
    canUpdate: boolean;
    canAdd: boolean;
    volumeUnavailableReason: string | null;
    hostPath: string | null;
    defaultVolumeName: string;
    defaultDirectorySource: string;
    directoryPlaceholder: string;
    counts: { volumes: number; files: number; directories: number };
    defaultTab: StorageTab;
    volumes: VolumeTable;
    files: FileMount[];
    directories: FileMount[];
    externalVolumes: ExternalVolume[];
    backupCreate: CreateProps | null;
};

export type StorageTab = 'volumes' | 'files' | 'directories';

export type StorageUrls = {
    addVolume: string;
    addFile: string;
    addHostFile: string;
    addDirectory: string;
    updateVolume: string;
    previewSuffix: string;
    deleteVolume: string;
    existingVolumes: string;
    volumeUsage?: string;
    saveFile: string;
    fileSettings: string;
    convertFile: string;
    loadFile: string;
    deleteFile: string;
    useVariablePath: string;
};
