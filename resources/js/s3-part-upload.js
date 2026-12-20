const PARALLEL_PARTS = 3;
const ATTEMPTS = 3;

function putPart(url, blob, requests, onProgress) {
    return new Promise((resolve, reject) => {
        const request = new XMLHttpRequest();
        requests.add(request);
        request.open('PUT', url);
        request.upload.onprogress = (event) => onProgress(event.loaded);
        request.onload = () => request.status >= 200 && request.status < 300
            ? resolve()
            : reject(new Error(`The storage rejected the upload (HTTP ${request.status}).`));
        request.onerror = () => reject(new Error(`The browser could not upload to the upload storage. Its bucket probably needs a CORS rule that allows PUT from ${window.location.origin}, or the storage is not reachable from this browser. Ask the administrator of this Coolify instance to check the storage.`));
        request.onabort = () => reject(new Error('The upload was cancelled.'));
        request.onloadend = () => requests.delete(request);
        request.send(blob);
    });
}

/**
 * Uploads a file to the presigned part URLs of an S3 multipart upload that Coolify started (database imports), three
 * parts at a time. A failed part is tried again up to three times. Aborting the signal stops all requests.
 *
 * @param {{partSize: number, parts: Array<{number: number, url: string}>}} upload the answer of the start endpoint
 */
export async function uploadPartsToS3(file, { partSize, parts }, { onProgress = () => {}, signal } = {}) {
    const requests = new Set();
    let failed = false;
    const stopped = () => failed || signal?.aborted === true;
    const abortAll = () => requests.forEach((request) => request.abort());
    signal?.addEventListener('abort', abortAll, { once: true });

    const loaded = parts.map(() => 0);
    const report = (index, bytes) => {
        loaded[index] = bytes;
        onProgress(Math.min(100, Math.floor(loaded.reduce((sum, value) => sum + value, 0) / Math.max(1, file.size) * 100)));
    };
    const sendPart = async (index) => {
        const offset = (parts[index].number - 1) * partSize;
        const blob = file.slice(offset, offset + partSize);
        for (let attempt = 1; ; attempt++) {
            try {
                await putPart(parts[index].url, blob, requests, (bytes) => report(index, bytes));
                report(index, blob.size);

                return;
            } catch (error) {
                if (attempt >= ATTEMPTS || stopped()) {
                    throw error;
                }
                report(index, 0);
            }
        }
    };

    let next = 0;
    const worker = async () => {
        while (!stopped() && next < parts.length) {
            await sendPart(next++);
        }
    };
    try {
        await Promise.all(Array.from({ length: Math.min(PARALLEL_PARTS, parts.length) }, worker));
    } catch (error) {
        failed = true;
        abortAll();

        throw error;
    } finally {
        signal?.removeEventListener('abort', abortAll);
    }
    if (stopped()) {
        throw new Error('The upload was cancelled.');
    }
}
