<script lang="ts">
    // livewire/project/application/rollback.blade.php (Sections\RollbackSection): the images an application can roll
    // back to, loaded after the page renders, and how many images Coolify keeps.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SkeletonList from '@/components/ui/skeleton/List.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Image = { tag: string; date: string | null; ago: string; isCurrent: boolean; isRollbackable: boolean; isRegistry: boolean };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canView: boolean;
            canUpdate: boolean;
            canDeploy: boolean;
            dockerImagesToKeep: number;
            serverRetentionDisabled: boolean;
            urls: { images: string; settings: string; rollback: string };
        };
    } = $props();

    let images = $state<Image[]>([]);
    let loading = $state(true);
    let rollingBack = $state<string | null>(null);
    let saved = $state<string | number>(sectionProps.dockerImagesToKeep);
    let dockerImagesToKeep = $state<string | number>(sectionProps.dockerImagesToKeep);
    let error = $state<string | null>(null);
    let saving = $state(false);
    const dirty = $derived(String(dockerImagesToKeep) !== String(saved));

    async function loadImages(showToast = false): Promise<void> {
        loading = true;
        const result = await sectionRequest<{ images: Image[] }>(sectionProps.urls.images, { showToast }, { reload: [] });
        images = result.body?.images ?? [];
        loading = false;
    }

    // x-init="$wire.loadImages"
    $effect(() => {
        loadImages();
    });

    async function saveSettings(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        const result = await sectionRequest(sectionProps.urls.settings, { dockerImagesToKeep }, { reload: [] });
        saving = false;
        error = result.errors.dockerImagesToKeep ?? null;
        if (result.ok) {
            saved = dockerImagesToKeep;
        }
    }

    async function rollback(tag: string): Promise<void> {
        rollingBack = tag;
        const result = await sectionRequest<{ redirect?: string }>(sectionProps.urls.rollback, { commit: tag }, { reload: [] });
        if (result.body?.redirect) {
            // The deployment page is a Livewire page: a full page load.
            window.location.assign(keepSvelteUi(result.body.redirect));
            return;
        }
        rollingBack = null;
    }
</script>

<div class="flex flex-col gap-6">
    <SettingsSection title="Rollback images"
        helper="Keep previously built Docker images available for fast rollbacks. Rollback uses an existing image without rebuilding the application. Images in the Docker registry are pulled to the server first." flush>
        {#snippet actions()}
            {#if sectionProps.canView}
                <Button onclick={() => loadImages(true)} loading={loading}>
                    Reload images
                </Button>
            {/if}
        {/snippet}

        <form onsubmit={saveSettings}
            class="flex flex-col gap-4 border-b border-neutral-200 px-4 py-3.5 dark:border-white/[0.07]">
            <UnsavedBar {dirty} {saving} onsave={() => saveSettings()} onreset={() => (dockerImagesToKeep = saved)} />
            {#if sectionProps.serverRetentionDisabled}
                <Callout type="warning" title="Disabled by the server">
                    Image retention is disabled at the server level. This setting has no effect until a server
                    administrator enables it.
                </Callout>
            {/if}

            <div class="max-w-sm">
                <Input id="dockerImagesToKeep" type="number" min="0" max="100" label="Images to keep" {error} {dirty}
                    helper="Set to 0 to keep only the running image. Pull request images are always removed during cleanup."
                    bind:value={dockerImagesToKeep} disabled={!sectionProps.canUpdate || sectionProps.serverRetentionDisabled} />
            </div>
        </form>

        {#if loading}
            <div class="w-full">
                <SkeletonList rows={3} label="Loading available images" />
            </div>
        {:else}
            <div>
                {#each images as image (image.tag)}
                    <div
                        class="flex flex-col gap-3 border-b border-neutral-200 px-4 py-3.5 last:border-b-0 sm:flex-row sm:items-center dark:border-white/[0.07]">
                        <div
                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                            <Reicon name="layers" class="size-[18px]" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="flex flex-wrap items-center gap-2">
                                <code class="truncate font-mono text-[13px] font-semibold text-black dark:text-fg">
                                    {image.tag}
                                </code>
                                {#if image.isCurrent}
                                    <StatusBadge status="Running image" type="success" />
                                {:else if !image.isRollbackable}
                                    <StatusBadge status="Rollback unavailable" type="neutral" />
                                {/if}
                                {#if image.isRegistry}
                                    <StatusBadge status="In registry" type="neutral" />
                                {/if}
                            </div>
                            <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                {image.isRegistry ? 'Deployed' : 'Built'} {image.ago}
                                <span class="mx-1 text-neutral-300 dark:text-fg-faint">·</span>
                                {image.date}
                            </p>
                        </div>
                        {#if sectionProps.canDeploy}
                            {#if image.isCurrent}
                                <Button disabled tooltip="This image is currently running.">
                                    Rollback
                                </Button>
                            {:else if !image.isRollbackable}
                                <Button disabled tooltip="Only commit and pull-request image tags support rollback.">
                                    Rollback
                                </Button>
                            {:else}
                                <Button onclick={() => rollback(image.tag)} loading={rollingBack === image.tag}>
                                    Roll back to this image
                                </Button>
                            {/if}
                        {/if}
                    </div>
                {:else}
                    <Empty title="No rollback images"
                        description="No previous application images are stored on this server or in the Docker registry."
                        iconName="layers" />
                {/each}
            </div>
        {/if}
    </SettingsSection>
</div>
