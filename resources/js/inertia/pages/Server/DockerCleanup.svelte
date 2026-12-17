<script lang="ts" module>
    /** The fields of UpdateDockerCleanupSettings::RULES (the Livewire properties of Livewire\Server\DockerCleanup). */
    export type DockerCleanupForm = {
        dockerCleanupFrequency: string | null;
        dockerCleanupThreshold: number | string | null;
        forceDockerCleanup: boolean | string | null;
        deleteUnusedVolumes: boolean | string | null;
        deleteUnusedNetworks: boolean | string | null;
        disableApplicationImageRetention: boolean | string | null;
    };
</script>

<script lang="ts">
    // livewire/server/docker-cleanup.blade.php (Livewire\Server\DockerCleanup). Save posts the whole form (submit());
    // each listbox posts it at once (instantSave()). The server answers with the page, whose `form` prop is the form
    // after the request, like the Livewire properties. The executions list is DockerCleanupExecutions.svelte.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import DockerCleanupExecutions, { type DockerCleanupExecutionRow } from '@/components/server/maintenance/DockerCleanupExecutions.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { serverLayout, canUpdate, isCloud, cleanupStatus, form: serverForm, executions, urls, errors = {} }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        isCloud: boolean;
        cleanupStatus: { isCleanupStale: boolean; lastExecutionTime: string | null; isSchedulerHealthy: boolean };
        form: DockerCleanupForm;
        executions: DockerCleanupExecutionRow[];
        urls: { update: string; run: string; executions: string; download: string };
        errors?: Partial<Record<keyof DockerCleanupForm, string>>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<DockerCleanupForm>({ ...serverForm });
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<DockerCleanupForm>({ ...serverForm });
    let saving = $state(false);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof DockerCleanupForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    // The bar watches the cron and threshold fields only; the listboxes save at once.
    const formDirty = $derived(isDirty('dockerCleanupFrequency') || isDirty('dockerCleanupThreshold'));
    const isTrue = (value: boolean | string | null): boolean => value === true || value === 'true' || value === '1';

    function post(): Promise<void> {
        const sent = { ...form };
        snapshot = sent;
        saving = true;

        return new Promise((resolve) => {
            router.post(urls.update, sent, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => {
                    saving = false;
                    resolve();
                },
            });
        });
    }
    function choose(field: 'forceDockerCleanup' | 'deleteUnusedVolumes' | 'deleteUnusedNetworks' | 'disableApplicationImageRetention') {
        return (value: ListboxValue): Promise<void> => {
            form[field] = value === 'true';
            return post();
        };
    }

    const booleanOptions = (falseLabel: string, trueLabel: string): ListboxOption[] => [
        { value: 'false', label: falseLabel },
        { value: 'true', label: trueLabel },
    ];
</script>

<ServerLayout {serverLayout} activeMenu="docker-cleanup">
    <div class="application-settings-form flex w-full flex-col gap-6">
        <form onsubmit={(event) => { event.preventDefault(); post(); }} class="contents">
            <UnsavedBar dirty={formDirty} {saving} onsave={post} />

            <SettingsSection id="docker-cleanup-overview-section" title="Docker cleanup"
                helper="Remove unused Docker data and keep disk usage under control.">
                {#snippet actions()}
                    {#if canUpdate}
                        <ModalConfirmation title="Confirm Docker Cleanup?" buttonTitle="Run cleanup" isHighlightedButton
                            actions={[
                                'Deletes stopped containers managed by Coolify.',
                                'Deletes unused images and clears the build cache.',
                                'Removes old Coolify helper images.',
                                'May delete unused volumes or networks when those options are enabled.',
                            ]}
                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Run Docker Cleanup"
                            onsubmit={(payload) => submitConfirmation(urls.run, payload, { only: ['executions', 'cleanupStatus'] })} />
                    {/if}
                {/snippet}

                {#if !isCloud && cleanupStatus.isCleanupStale}
                    <Callout type="warning" title="Docker cleanup may be stalled">
                        The last cleanup ran {cleanupStatus.lastExecutionTime ?? 'at an unknown time'}.
                        {#if !cleanupStatus.isSchedulerHealthy}
                            The scheduled job manager also appears inactive.
                        {/if}
                        Run
                        <code class="rounded bg-black/10 px-1 dark:bg-white/10">php artisan cleanup:redis --clear-locks</code>
                        on the Coolify instance to clear stale locks.
                    </Callout>
                {:else}
                    <div class="flex items-start gap-3">
                        <div
                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="storages" class="size-4" />
                        </div>
                        <div>
                            <p class="text-sm font-medium text-neutral-950 dark:text-fg">Scheduled maintenance</p>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                Cleanup runs automatically using the schedule and threshold configured below.
                            </p>
                        </div>
                    </div>
                {/if}
                <SettingsSubsection id="docker-cleanup-configuration-section" title="Schedule"
                    helper="Choose when cleanup runs and whether it should wait for a disk threshold.">
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input id="dockerCleanupFrequency" label="Cleanup frequency" placeholder="0 0 * * *" required disabled={!canUpdate}
                            helper="Cron expression or preset such as hourly, daily, weekly, monthly, or yearly."
                            bind:value={form.dockerCleanupFrequency} dirty={isDirty('dockerCleanupFrequency')} error={errors.dockerCleanupFrequency} />
                        <Listbox id="forceDockerCleanup" label="Cleanup trigger"
                            helper="Forced cleanup runs on every schedule without waiting for the threshold."
                            options={booleanOptions('Only above disk threshold', 'Run on every schedule')}
                            value={isTrue(form.forceDockerCleanup) ? 'true' : 'false'} onchange={choose('forceDockerCleanup')}
                            error={errors.forceDockerCleanup} />
                        {#if !isTrue(form.forceDockerCleanup)}
                            <Input id="dockerCleanupThreshold" type="number" min="1" max="99" label="Disk threshold" required disabled={!canUpdate}
                                helper="Run cleanup after disk usage exceeds this percentage."
                                bind:value={form.dockerCleanupThreshold} dirty={isDirty('dockerCleanupThreshold')} error={errors.dockerCleanupThreshold} />
                        {/if}
                    </div>
                </SettingsSubsection>
                <SettingsSubsection id="docker-cleanup-advanced-section" title="Advanced cleanup"
                    helper="Control destructive cleanup behavior and application image retention.">
                    <Callout type="warning" title="These options can remove recoverable data">
                        Unused volumes may contain data from stopped containers, while removing retained images
                        disables rollback to older application versions.
                    </Callout>

                    <div class="mt-4 grid gap-4 lg:grid-cols-3">
                        <Listbox id="deleteUnusedVolumes" label="Unused volumes"
                            helper="Permanently remove volumes not attached to running containers."
                            options={booleanOptions('Keep unused volumes', 'Delete unused volumes')}
                            value={isTrue(form.deleteUnusedVolumes) ? 'true' : 'false'} onchange={choose('deleteUnusedVolumes')}
                            error={errors.deleteUnusedVolumes} />
                        <Listbox id="deleteUnusedNetworks" label="Unused networks"
                            helper="Remove Docker networks not attached to running containers."
                            options={booleanOptions('Keep unused networks', 'Delete unused networks')}
                            value={isTrue(form.deleteUnusedNetworks) ? 'true' : 'false'} onchange={choose('deleteUnusedNetworks')}
                            error={errors.deleteUnusedNetworks} />
                        <Listbox id="disableApplicationImageRetention" label="Application images"
                            helper="Choose Keep retained images to follow each application’s Images to keep setting under Rollback. Delete all old images ignores that setting and keeps only the running image."
                            options={booleanOptions('Keep retained images', 'Delete all old images')}
                            value={isTrue(form.disableApplicationImageRetention) ? 'true' : 'false'} onchange={choose('disableApplicationImageRetention')}
                            error={errors.disableApplicationImageRetention} />
                    </div>
                </SettingsSubsection>
            </SettingsSection>
        </form>

        <SettingsSection id="docker-cleanup-executions-section" title="Recent executions"
            helper="Review cleanup status, duration, and command output." flush>
            <DockerCleanupExecutions {executions} {urls} />
        </SettingsSection>
    </div>
</ServerLayout>
