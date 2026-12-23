<script lang="ts" module>
    export type SiteArchiveUploadProps = {
        applicationUuid: string;
        toS3: boolean;
        uploadUrl: string;
        prepareS3Url: string;
        deployUrl: string;
    };
</script>

<script lang="ts">
    // The upload of a new version on the General page of an archive site (Livewire Project\Application\General:
    // x-static-archive-dropzone with prepareS3ArchiveUpload() and deployUpload()). After the deployment is queued, the
    // deployment page opens.
    import { sectionRequest } from '@/components/resource/section';
    import { openPage } from '@/lib/shell.svelte';
    import StaticArchiveUpload, { type PresignedUpload } from './StaticArchiveUpload.svelte';

    let { upload }: { upload: SiteArchiveUploadProps } = $props();

    async function prepareS3(): Promise<PresignedUpload | null> {
        const result = await sectionRequest<Partial<PresignedUpload>>(upload.prepareS3Url, {}, { reload: [] });
        return result.ok && result.body?.upload_id ? (result.body as PresignedUpload) : null;
    }

    async function deploy(uploadId: string): Promise<void> {
        const result = await sectionRequest<{ redirect?: string }>(upload.deployUrl, { uploadId }, { reload: [] });
        if (result.ok && result.body?.redirect) {
            openPage(result.body.redirect);
        }
    }
</script>

<StaticArchiveUpload uploadUrl={upload.uploadUrl} toS3={upload.toS3} applicationUuid={upload.applicationUuid} {prepareS3}
    onuploaded={deploy} message="Drop a new .tar / .tar.gz / .tgz to deploy" />
