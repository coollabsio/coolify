/** The props of Sections\ClusterStorageSection (App\Support\ClusterStorage and ClusterFileMounts). */

export type ClusterVolume = {
    uuid: string;
    name: string;
    mountPath: string;
    /** The volume backup page; null without an enabled schedule. */
    backupUrl: string | null;
    server: string | null;
    detached: boolean;
    status: 'ready' | 'missing' | 'not created' | 'unknown';
    receiving: boolean;
    readOnly: boolean;
    /** The other services that mount a volume of the stack; null for a volume of the application. */
    sharedWith: string[] | null;
};

export type ClusterVolumeCopy = {
    uuid: string;
    volume: string;
    mountPath: string;
    server: string | null;
    deleteAfter: { title: string; text: string } | null;
};

/** The content is empty when the user cannot view it. */
export type ClusterFileMount = { key: string; path: string; content: string; mode: string; compose: boolean };

export type ClusterFiles = {
    supported: boolean;
    capability: string;
    canViewContent: boolean;
    composeFromGit: boolean;
    writesCompose: boolean;
    rows: ClusterFileMount[];
};

export type ClusterStorageUrls = Record<
    'addVolume' | 'removeVolume' | 'deleteVolumeData' | 'deleteVolumeCopy' | 'addFile' | 'saveFile' | 'removeFile', string
>;
