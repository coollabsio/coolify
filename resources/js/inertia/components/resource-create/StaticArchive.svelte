<script lang="ts">
    // livewire/project/new/static-archive.blade.php (Livewire\Project\New\StaticArchive): the upload of the archive,
    // then ResourceCreateController creates the site and opens its deployment.
    import StaticArchiveUpload, { type PresignedUpload } from '@/components/static-archive/StaticArchiveUpload.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import { openPage, pageDestination, post } from './api';

    let { flow, urls }: { flow: { toS3: boolean }; urls: Record<string, string> } = $props();

    let creating = $state(false);

    async function prepareS3(): Promise<PresignedUpload | null> {
        const answer = await post<Partial<PresignedUpload>>(urls.staticArchivePrepareS3, {});
        return answer.ok && answer.upload_id ? (answer as PresignedUpload) : null;
    }

    async function create(uploadId: string): Promise<void> {
        creating = true;
        const answer = await post(urls.storeApplication, { flow: 'static-archive', uploadId, destination: pageDestination() });
        if (answer.redirect) {
            openPage(answer.redirect);
            return;
        }
        creating = false;
    }
</script>

<div class="mt-8 w-full max-w-none lg:mt-3">
    <section class="application-settings-section">
        <div class="application-settings-section-header">
            <div>
                <h2>Static Site (Upload)</h2>
                <p>Upload the built files of a static site. Coolify creates the application and deploys the files with nginx.</p>
            </div>
        </div>
        <div class="application-settings-section-body flex flex-col gap-3">
            <StaticArchiveUpload uploadUrl={urls.staticArchiveUpload} toS3={flow.toS3} {prepareS3} onuploaded={create} />
            <p class="text-xs text-neutral-500 dark:text-fg-dim">The archive can have the files at the top level or in one folder. Links and special files are not allowed. The maximum size is 1 GiB.</p>
            {#if creating}
                <Loading text="Creating the application..." />
            {/if}
        </div>
    </section>
</div>
