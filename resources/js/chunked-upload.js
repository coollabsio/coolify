const CHUNK_SIZE = 10_000_000;

/**
 * A random UUID v4. crypto.randomUUID() exists only in secure contexts, and Coolify often runs on plain HTTP.
 */
function randomUuid() {
    const bytes = crypto.getRandomValues(new Uint8Array(16));
    bytes[6] = (bytes[6] & 0x0f) | 0x40;
    bytes[8] = (bytes[8] & 0x3f) | 0x80;
    const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');

    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

function errorMessage(request) {
    try {
        const body = JSON.parse(request.responseText);
        const firstError = Object.values(body.errors ?? {}).flat()[0];

        return body.error ?? firstError ?? body.message ?? `The upload failed (HTTP ${request.status}).`;
    } catch {
        return `The upload failed (HTTP ${request.status}).`;
    }
}

function sendChunk(url, form, onProgress, signal) {
    return new Promise((resolve, reject) => {
        const request = new XMLHttpRequest();
        const abort = () => request.abort();
        request.open('POST', url);
        request.setRequestHeader('Accept', 'application/json');
        request.setRequestHeader('X-CSRF-TOKEN', document.querySelector('meta[name=csrf-token]').getAttribute('content'));
        request.upload.onprogress = (event) => onProgress(event.loaded);
        request.onload = () => {
            if (request.status < 200 || request.status >= 300) {
                reject(new Error(errorMessage(request)));

                return;
            }
            try {
                resolve(request.responseText ? JSON.parse(request.responseText) : null);
            } catch {
                reject(new Error(`The upload failed: the response of Coolify is not valid JSON (HTTP ${request.status}).`));
            }
        };
        request.onerror = () => reject(new Error('The browser could not reach Coolify. Check the connection and try again.'));
        request.onabort = () => reject(new Error('The upload was cancelled.'));
        request.onloadend = () => signal?.removeEventListener('abort', abort);
        signal?.addEventListener('abort', abort, { once: true });
        request.send(form);
    });
}

/**
 * Uploads a file to a Coolify upload endpoint in 10 MB parts, one after the other. The parts use the field names
 * of the Dropzone chunk protocol (dzuuid, dzchunkindex, ...), which the server and the Coolify CLI use.
 *
 * @returns {Promise<{uploadId: string, response: object|null}>} the ID of the upload and the response to the last part
 */
export async function uploadInChunks(url, file, { fields = {}, onProgress = () => {}, signal } = {}) {
    const uploadId = randomUuid();
    const chunkCount = Math.max(1, Math.ceil(file.size / CHUNK_SIZE));
    let response = null;
    for (let index = 0; index < chunkCount; index++) {
        if (signal?.aborted) {
            throw new Error('The upload was cancelled.');
        }
        const offset = index * CHUNK_SIZE;
        const form = new FormData();
        Object.entries(fields).forEach(([name, value]) => form.append(name, value));
        form.append('dzuuid', uploadId);
        form.append('dzchunkindex', index);
        form.append('dztotalfilesize', file.size);
        form.append('dzchunksize', CHUNK_SIZE);
        form.append('dztotalchunkcount', chunkCount);
        form.append('dzchunkbyteoffset', offset);
        form.append('file', file.slice(offset, offset + CHUNK_SIZE), file.name);
        response = await sendChunk(url, form, (loaded) => onProgress(Math.min(100, Math.floor((offset + loaded) / Math.max(1, file.size) * 100))), signal);
    }
    onProgress(100);

    return { uploadId, response };
}
