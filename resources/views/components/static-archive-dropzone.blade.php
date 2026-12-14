@props([
    'action',
    'prepareS3Action' => null,
    'applicationUuid' => null,
    'message' => 'Select or drop a .tar, .tar.gz, or .tgz archive here.',
])
@php
    $toS3 = $prepareS3Action && App\Services\UploadStorageService::configuredStorage() !== null;
@endphp
{{-- Uploads the archive in chunks to the team staging area (window.uploadInChunks), or, when the instance has an upload storage, with one
     presigned PUT straight to that bucket ($prepareS3Action returns the URL). Then calls the Livewire $action with the upload ID. --}}
<div x-data="{
    uploading: false,
    progress: 0,
    toS3: @js($toS3),
    async upload(file) {
        if (! file || this.uploading) {
            return;
        }
        const wire = this.$wire;
        this.uploading = true;
        this.progress = 0;
        try {
            const uploadId = this.toS3 ? await this.uploadToS3(file) : await this.uploadToServer(file);
            if (uploadId) {
                await wire.call(@js($action), uploadId);
            }
        } catch (error) {
            wire.$dispatch('error', error.message);
        } finally {
            this.uploading = false;
        }
    },
    async uploadToServer(file) {
        const fields = @js($applicationUuid) ? { application_uuid: @js($applicationUuid) } : {};
        const { uploadId } = await window.uploadInChunks(@js(route('upload.static-archive')), file, {
            fields,
            onProgress: (progress) => this.progress = progress,
        });

        return uploadId;
    },
    async uploadToS3(file) {
        const upload = await this.$wire.call(@js($prepareS3Action));
        if (! upload) {
            return null;
        }
        await new Promise((resolve, reject) => {
            const xhr = new XMLHttpRequest();
            xhr.open('PUT', upload.url);
            Object.entries(upload.headers).forEach(([name, value]) => xhr.setRequestHeader(name, value));
            xhr.upload.onprogress = (event) => {
                if (event.lengthComputable) {
                    this.progress = event.loaded / event.total * 100;
                }
            };
            xhr.onload = () => xhr.status >= 200 && xhr.status < 300
                ? resolve()
                : reject(new Error(`The S3 storage refused the upload (HTTP ${xhr.status}).`));
            xhr.onerror = () => reject(new Error(`The upload to the S3 storage of this instance failed. Ask the instance admin to check the CORS rule of the bucket (PUT from ${window.location.origin}).`));
            xhr.send(file);
        });

        return upload.upload_id;
    },
}" {{ $attributes }}>
    <x-upload-drop-zone onFile="upload" busy="uploading" :message="$message" accept=".tar,.gz,.tgz" />
    <div x-cloak x-show="uploading" class="mt-3 h-1.5 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
        <div class="h-full rounded-full bg-coollabs dark:bg-brand" :style="`width: ${progress}%`"></div>
    </div>
</div>
