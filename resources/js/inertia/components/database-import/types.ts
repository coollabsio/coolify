/** The answer of App\Http\Controllers\Web\Database\DatabaseImportController::state(). */
export type DatabaseImportState = {
    unsupported: boolean;
    running: boolean;
    form: DatabaseImportForm | null;
};

export type DatabaseImportStorage = { id: number; name: string | null; description: string | null };

export type DatabaseImportForm = {
    /** ImportForm::$resourceDbType, for example `standalone-postgresql`. */
    dbType: string;
    canUpdate: boolean;
    sqliteFiles: string[];
    sqliteDatabase: string | null;
    storages: DatabaseImportStorage[];
    /** True when the instance has an upload storage: the browser uploads there instead of to Coolify. */
    uploadsToS3: boolean;
    /** The restore script with the default options. */
    command: string;
    urls: {
        upload: string;
        command: string;
        checkFile: string;
        selectUpload: string;
        checkS3: string;
        s3UploadStart: string;
        s3UploadComplete: string;
        s3UploadAbort: string;
        run: string;
        /** Ends with /0: the client replaces it with the activity id. */
        activity: string;
    };
};

export type DatabaseImportOptions = {
    dumpAll: boolean;
    replaceExisting: boolean;
    keepOwners: boolean;
    restoreMysqlUsers: boolean;
    postgresDatabase: string | null;
    createDatabase: boolean;
    sqliteDatabase: string | null;
};
