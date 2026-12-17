/**
 * The chunked backup upload of the Livewire import form (Dropzone with `chunking: true`, chunkSize 10 MB, one chunk at
 * a time), for App\Http\Controllers\UploadController (route `upload.backup`): the same form fields as Dropzone, so the
 * server reads them with its DropZoneUploadHandler. A file up to one chunk goes in one request without chunk fields,
 * like Dropzone.
 */
export const CHUNK_SIZE = 10_000_000;

export type UploadCallbacks = {
    /** Percent of the file sent (0-100). */
    onprogress?: (percent: number) => void;
};

/** The error of a failed upload: the `error` of the JSON answer, like Dropzone's `message.error`. */
export class UploadError extends Error {}

function csrfToken(): string {
    return document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
}

function randomUuid(): string {
    return typeof crypto.randomUUID === 'function'
        ? crypto.randomUUID()
        : 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
              const r = (Math.random() * 16) | 0;
              return (c === 'x' ? r : (r & 0x3) | 0x8).toString(16);
          });
}

/** The form data of one request: Dropzone's fields (dzuuid, dzchunkindex, ...) for a chunked upload. */
export function chunkFields(file: { name: string; size: number }, index: number, uuid: string): { fields: Record<string, string>; start: number; end: number; chunked: boolean } {
    const chunked = file.size > CHUNK_SIZE;
    if (!chunked) {
        return { fields: {}, start: 0, end: file.size, chunked };
    }
    const total = Math.ceil(file.size / CHUNK_SIZE);
    const start = index * CHUNK_SIZE;
    const end = Math.min(start + CHUNK_SIZE, file.size);

    return {
        fields: {
            dzuuid: uuid,
            dzchunkindex: String(index),
            dztotalfilesize: String(file.size),
            dzchunksize: String(CHUNK_SIZE),
            dztotalchunkcount: String(total),
            dzchunkbyteoffset: String(start),
        },
        start,
        end,
        chunked,
    };
}

function send(url: string, body: FormData, onprogress: (loaded: number) => void): Promise<void> {
    return new Promise((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open('POST', url, true);
        xhr.withCredentials = true;
        xhr.setRequestHeader('Accept', 'application/json');
        xhr.setRequestHeader('X-Requested-With', 'XMLHttpRequest');
        xhr.upload.onprogress = (event) => onprogress(event.loaded);
        xhr.onload = () => {
            if (xhr.status >= 200 && xhr.status < 300) {
                resolve();
                return;
            }
            let message = `Server responded with ${xhr.status} code.`;
            try {
                const parsed = JSON.parse(xhr.responseText) as { error?: string; message?: string };
                message = parsed.error ?? parsed.message ?? message;
            } catch {
                // Not JSON: keep the status message.
            }
            reject(new UploadError(message));
        };
        xhr.onerror = () => reject(new UploadError('Upload failed.'));
        xhr.send(body);
    });
}

/** Uploads the file to `url`, one chunk after the other. Rejects with an UploadError. */
export async function uploadBackup(url: string, file: File, { onprogress }: UploadCallbacks = {}): Promise<void> {
    const uuid = randomUuid();
    const total = file.size > CHUNK_SIZE ? Math.ceil(file.size / CHUNK_SIZE) : 1;
    for (let index = 0; index < total; index++) {
        const { fields, start, end } = chunkFields(file, index, uuid);
        const body = new FormData();
        body.append('_token', csrfToken());
        for (const [key, value] of Object.entries(fields)) {
            body.append(key, value);
        }
        body.append('file', file.slice(start, end), file.name);
        await send(url, body, (loaded) => onprogress?.(file.size ? Math.min(100, ((start + loaded) / file.size) * 100) : 100));
    }
    onprogress?.(100);
}
