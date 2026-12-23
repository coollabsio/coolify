<script lang="ts" module>
    export type PresignedUpload = { upload_id: string; url: string; headers: Record<string, string> };
</script>

<script lang="ts">
    // components/static-archive-dropzone.blade.php: uploads a .tar / .tar.gz / .tgz archive in chunks to the staging
    // area of the team (uploadInChunks to the route `upload.static-archive`), or, when the instance has an upload
    // storage, with one presigned PUT straight to that bucket (prepareS3 answers the URL). Then calls onuploaded with
    // the upload ID.
    import UploadDropZone from '@/components/ui/UploadDropZone.svelte';
    import { toast } from '@/lib/toast';
    import { uploadInChunks } from '../../../chunked-upload.js';

    let {
        uploadUrl,
        toS3,
        prepareS3,
        onuploaded,
        applicationUuid = null,
        message = 'Select or drop a .tar, .tar.gz, or .tgz archive here.',
    }: {
        uploadUrl: string;
        toS3: boolean;
        prepareS3: () => Promise<PresignedUpload | null>;
        onuploaded: (uploadId: string) => Promise<void>;
        applicationUuid?: string | null;
        message?: string;
    } = $props();

    let uploading = $state(false);
    let progress = $state(0);

    async function upload(file: File): Promise<void> {
        if (uploading) {
            return;
        }
        uploading = true;
        progress = 0;
        try {
            const uploadId = toS3 ? await uploadToS3(file) : await uploadToServer(file);
            if (uploadId) {
                await onuploaded(uploadId);
            }
        } catch (error) {
            toast('error', 'Error', error instanceof Error ? error.message : 'The upload failed.');
        } finally {
            uploading = false;
        }
    }

    async function uploadToServer(file: File): Promise<string> {
        const { uploadId } = await uploadInChunks(uploadUrl, file, {
            fields: applicationUuid ? { application_uuid: applicationUuid } : {},
            onProgress: (value: number) => (progress = value),
        });

        return uploadId;
    }

    async function uploadToS3(file: File): Promise<string | null> {
        const presigned = await prepareS3();
        if (!presigned) {
            return null;
        }
        await new Promise<void>((resolve, reject) => {
            const request = new XMLHttpRequest();
            request.open('PUT', presigned.url);
            Object.entries(presigned.headers).forEach(([name, value]) => request.setRequestHeader(name, value));
            request.upload.onprogress = (event) => {
                if (event.lengthComputable) {
                    progress = (event.loaded / event.total) * 100;
                }
            };
            request.onload = () => request.status >= 200 && request.status < 300
                ? resolve()
                : reject(new Error(`The S3 storage refused the upload (HTTP ${request.status}).`));
            request.onerror = () => reject(new Error(`The upload to the S3 storage of this instance failed. Ask the instance admin to check the CORS rule of the bucket (PUT from ${window.location.origin}).`));
            request.send(file);
        });

        return presigned.upload_id;
    }
</script>

<div>
    <UploadDropZone onfile={(file) => void upload(file)} busy={uploading} {message} accept=".tar,.gz,.tgz" />
    {#if uploading}
        <div class="mt-3 h-1.5 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
            <div class="h-full rounded-full bg-coollabs dark:bg-brand" style:width="{progress}%"></div>
        </div>
    {/if}
</div>
