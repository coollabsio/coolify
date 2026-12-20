import test from 'node:test';
import assert from 'node:assert/strict';
import { uploadPartsToS3 } from './s3-part-upload.js';

/**
 * Replaces XMLHttpRequest with a fake storage that records each PUT and answers with respond(url, attempt).
 */
function fakeStorage(respond = () => 200) {
    const requests = [];
    global.window = { location: { origin: 'http://coolify.test' } };
    global.XMLHttpRequest = class {
        constructor() {
            this.upload = {};
        }

        open(method, url) {
            Object.assign(this, { method, url });
        }

        abort() {
            this.aborted = true;
            queueMicrotask(() => {
                this.onabort?.();
                this.onloadend?.();
            });
        }

        send(blob) {
            const attempt = requests.filter((request) => request.url === this.url).length + 1;
            requests.push({ method: this.method, url: this.url, size: blob.size });
            const answer = respond(this.url, attempt);
            if (answer === 'hang') {
                return;
            }
            setTimeout(() => {
                if (this.aborted) {
                    return;
                }
                if (answer === 'network') {
                    this.onerror?.();
                } else {
                    this.upload.onprogress?.({ loaded: blob.size });
                    this.status = answer;
                    this.onload?.();
                }
                this.onloadend?.();
            });
        }
    };

    return requests;
}

const parts = (count) => Array.from({ length: count }, (_, index) => ({ number: index + 1, url: `https://s3.test/part-${index + 1}` }));

test('puts each part of the file to its presigned URL and reports the progress', async () => {
    const requests = fakeStorage();
    const progress = [];

    await uploadPartsToS3(new File([new Uint8Array(25)], 'backup.sql'), { partSize: 10, parts: parts(3) }, { onProgress: (value) => progress.push(value) });

    assert.deepEqual(requests.map(({ method, url, size }) => [method, url, size]).sort(), [
        ['PUT', 'https://s3.test/part-1', 10],
        ['PUT', 'https://s3.test/part-2', 10],
        ['PUT', 'https://s3.test/part-3', 5],
    ]);
    assert.equal(progress.at(-1), 100);
});

test('tries a failed part again, up to three times', async () => {
    const requests = fakeStorage((url, attempt) => (url.endsWith('part-2') && attempt < 3 ? 500 : 200));

    await uploadPartsToS3(new File([new Uint8Array(20)], 'backup.sql'), { partSize: 10, parts: parts(2) });

    assert.equal(requests.filter((request) => request.url.endsWith('part-2')).length, 3);
});

test('fails with the error of the storage after three attempts and sends no more parts', async () => {
    const requests = fakeStorage((url) => (url.endsWith('part-1') ? 403 : 'hang'));

    await assert.rejects(
        uploadPartsToS3(new File([new Uint8Array(100)], 'backup.sql'), { partSize: 10, parts: parts(10) }),
        { message: 'The storage rejected the upload (HTTP 403).' },
    );

    assert.equal(requests.filter((request) => request.url.endsWith('part-1')).length, 3);
    assert.equal(requests.length, 5);
});

test('names the CORS rule when the browser cannot reach the storage', async () => {
    fakeStorage(() => 'network');

    await assert.rejects(
        uploadPartsToS3(new File([new Uint8Array(5)], 'backup.sql'), { partSize: 10, parts: parts(1) }),
        /CORS rule that allows PUT from http:\/\/coolify\.test/,
    );
});

test('stops all requests when the signal aborts', async () => {
    const requests = fakeStorage(() => 'hang');
    const controller = new AbortController();

    const upload = uploadPartsToS3(new File([new Uint8Array(100)], 'backup.sql'), { partSize: 10, parts: parts(10) }, { signal: controller.signal });
    controller.abort();

    await assert.rejects(upload, { message: 'The upload was cancelled.' });
    assert.equal(requests.length, 3);
});
