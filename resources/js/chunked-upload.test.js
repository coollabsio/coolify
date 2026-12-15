import test from 'node:test';
import assert from 'node:assert/strict';
import { uploadInChunks } from './chunked-upload.js';

const MB = 1_000_000;

/**
 * Replaces XMLHttpRequest with a fake that records each request and answers with respond(form, index).
 */
function fakeServer(respond = () => ({ status: 200, body: { status: true } })) {
    const requests = [];
    global.document = { querySelector: () => ({ getAttribute: () => 'csrf-token' }) };
    global.XMLHttpRequest = class {
        constructor() {
            this.headers = {};
            this.upload = {};
        }

        open(method, url) {
            Object.assign(this, { method, url });
        }

        setRequestHeader(name, value) {
            this.headers[name] = value;
        }

        abort() {
            this.aborted = true;
            queueMicrotask(() => {
                this.onabort?.();
                this.onloadend?.();
            });
        }

        send(form) {
            const index = requests.length;
            requests.push({ form, headers: this.headers, method: this.method, url: this.url });
            const answer = respond(form, index);
            if (answer === 'hang') {
                return;
            }
            setTimeout(() => {
                if (this.aborted) {
                    return;
                }
                this.upload.onprogress?.({ loaded: form.get('file').size });
                this.status = answer.status;
                this.responseText = 'raw' in answer ? answer.raw : JSON.stringify(answer.body);
                this.onload?.();
                this.onloadend?.();
            });
        }
    };

    return requests;
}

const fields = (request) => Object.fromEntries(['dzuuid', 'dzchunkindex', 'dztotalfilesize', 'dzchunksize', 'dztotalchunkcount', 'dzchunkbyteoffset']
    .map((name) => [name, request.form.get(name)]));

test('sends a file in 10 MB chunks with the Dropzone chunk fields', async () => {
    const requests = fakeServer((form, index) => (index === 2 ? { status: 200, body: { mime_type: 'text-plain' } } : { status: 200, body: { done: 33 } }));
    const progress = [];

    const result = await uploadInChunks('/upload/backup/db', new File([new Uint8Array(25 * MB)], 'big.sql'), {
        fields: { application_uuid: 'app' },
        onProgress: (value) => progress.push(value),
    });

    assert.equal(requests.length, 3);
    assert.match(result.uploadId, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    assert.deepEqual(result.response, { mime_type: 'text-plain' });
    assert.deepEqual(requests.map(fields), [0, 1, 2].map((index) => ({
        dzuuid: result.uploadId,
        dzchunkindex: String(index),
        dztotalfilesize: String(25 * MB),
        dzchunksize: String(10 * MB),
        dztotalchunkcount: '3',
        dzchunkbyteoffset: String(index * 10 * MB),
    })));
    assert.deepEqual(requests.map((request) => request.form.get('file').size), [10 * MB, 10 * MB, 5 * MB]);
    assert.deepEqual(requests.map((request) => request.form.get('file').name), ['big.sql', 'big.sql', 'big.sql']);
    assert.ok(requests.every((request) => request.method === 'POST' && request.url === '/upload/backup/db'));
    assert.ok(requests.every((request) => request.form.get('application_uuid') === 'app'));
    assert.ok(requests.every((request) => request.headers['X-CSRF-TOKEN'] === 'csrf-token' && request.headers.Accept === 'application/json'));
    assert.deepEqual(progress, [40, 80, 100, 100]);
});

test('sends a small file as one chunk, so the server always gets the total size', async () => {
    const requests = fakeServer();

    await uploadInChunks('/upload', new File(['SELECT 1;\n'], 'small.sql'));

    assert.equal(requests.length, 1);
    assert.equal(requests[0].form.get('dztotalfilesize'), '10');
    assert.equal(requests[0].form.get('dztotalchunkcount'), '1');
});

test('stops at the first refused chunk and reports the message of the server', async (t) => {
    for (const [name, body, message] of [
        ['error field', { error: 'File exceeds maximum allowed size of 10 GiB.' }, 'File exceeds maximum allowed size of 10 GiB.'],
        ['validation errors', { message: 'Validation failed.', errors: { file: ['The archive is larger than 1 GiB.'] } }, 'The archive is larger than 1 GiB.'],
    ]) {
        await t.test(name, async () => {
            const requests = fakeServer(() => ({ status: 422, body }));

            await assert.rejects(uploadInChunks('/upload', new File([new Uint8Array(25 * MB)], 'big.sql')), { message });
            assert.equal(requests.length, 1);
        });
    }
});

test('stops the upload when it is cancelled', async () => {
    const controller = new AbortController();
    const requests = fakeServer((form, index) => {
        if (index === 1) {
            setTimeout(() => controller.abort());

            return 'hang';
        }

        return { status: 200, body: { done: 33 } };
    });

    await assert.rejects(
        uploadInChunks('/upload', new File([new Uint8Array(25 * MB)], 'big.sql'), { signal: controller.signal }),
        { message: 'The upload was cancelled.' },
    );
    assert.equal(requests.length, 2);
});

test('accepts an empty response and rejects a response that is not JSON', async () => {
    fakeServer(() => ({ status: 200, raw: '' }));
    assert.deepEqual(await uploadInChunks('/upload', new File(['x'], 'small.sql')).then((result) => result.response), null);

    const requests = fakeServer(() => ({ status: 200, raw: '<html>Login</html>' }));
    await assert.rejects(
        uploadInChunks('/upload', new File([new Uint8Array(25 * MB)], 'big.sql')),
        { message: 'The upload failed: the response of Coolify is not valid JSON (HTTP 200).' },
    );
    assert.equal(requests.length, 1);
});
