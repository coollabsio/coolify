<script lang="ts">
    // livewire/project/environment-edit.blade.php (Livewire\Project\EnvironmentEdit) with
    // livewire/project/delete-environment.blade.php (App\Http\Controllers\Web\Project\EnvironmentEditController).
    // Like Livewire, a failed save is an error toast; a saved change reloads the page.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import SyncBadge, { type ConfigSyncStatus } from '@/components/project-config/SyncBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    type Fields = { name: string; description: string | null };

    let { project, environment, values, canUpdate, canDelete, cloneUrl, urls, configStatus, configUrl }: {
        project: { uuid: string; name: string };
        environment: Fields & { uuid: string };
        /** The submitted values after a failed save (the Livewire properties keep them). */
        values: Partial<Record<keyof Fields, unknown>> | null;
        canUpdate: boolean;
        canDelete: boolean;
        cloneUrl: string | null;
        urls: { update: string; destroy: string };
        /** ConfigSyncStatus::forEnvironment(): null when no coolify.json is connected. */
        configStatus: ConfigSyncStatus | null;
        /** null without read access on the environment. */
        configUrl: string | null;
    } = $props();

    const fieldsOf = (source: Fields): Fields => ({ name: source.name, description: source.description });
    // svelte-ignore state_referenced_locally
    let form = $state(fieldsOf(environment));
    // svelte-ignore state_referenced_locally
    let synced = $state({ ...form });
    let busy = $state(false);
    const isDirty = (field: keyof Fields): boolean => (form[field] ?? '') !== (synced[field] ?? '');
    const dirty = $derived(isDirty('name') || isDirty('description'));

    // svelte-ignore state_referenced_locally
    let lastEnvironment = environment;
    // svelte-ignore state_referenced_locally
    let lastValues = values;
    $effect.pre(() => {
        if (environment === lastEnvironment && values === lastValues) {
            return;
        }
        lastEnvironment = environment;
        lastValues = values;
        const next = untrack(() => (values ? { ...form, ...normalize(values) } : fieldsOf(environment)));
        form = next;
        synced = { ...next };
    });

    function normalize(input: Partial<Record<keyof Fields, unknown>>): Partial<Fields> {
        const result: Partial<Fields> = {};
        if (typeof input.name === 'string') {
            result.name = input.name;
        }
        if (input.description === null || typeof input.description === 'string') {
            result.description = input.description;
        }
        return result;
    }

    function submit(): void {
        busy = true;
        synced = { ...form };
        router.post(urls.update, { ...form }, { preserveScroll: true, preserveState: true, onFinish: () => (busy = false) });
    }
</script>

<div>
    <div class="w-full max-w-none">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{environment.name}</h1>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    Environment settings in {project.name}
                </p>
            </div>
            {#if cloneUrl}
                <div class="flex w-fit shrink-0 items-center gap-2">
                    <AppLink class="button whitespace-nowrap" href={cloneUrl}>
                        <Reicon name="layers" class="size-3.5 opacity-70" />
                        Clone environment
                    </AppLink>
                </div>
            {/if}
        </header>

        <div class="flex flex-col gap-6">
        <form onsubmit={(event) => { event.preventDefault(); submit(); }}>
            <UnsavedBar {dirty} saving={busy} onsave={submit} />
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Environment details</h2>
                        <p>Name and describe this environment inside {project.name}.</p>
                    </div>
                </div>
                <div class="application-settings-section-body grid gap-4 sm:grid-cols-2">
                    <Input label="Name" id="name" disabled={!canUpdate || busy} bind:value={form.name} dirty={isDirty('name')} />
                    <Input label="Description" id="description" disabled={!canUpdate || busy} bind:value={form.description} dirty={isDirty('description')} />
                </div>
            </section>
        </form>

        <SettingsSection title="Config as code"
            helper="Manage the resources of this environment with a coolify.json file in a git repository.">
            {#snippet badges()}<ExperimentalBadge />{/snippet}
            {#snippet actions()}
                {#if configUrl}
                    <AppLink href={configUrl} class="button">{configStatus ? 'Open' : 'Set Up'}</AppLink>
                {/if}
            {/snippet}
            <div class="flex items-center gap-3 text-[13px]">
                {#if configStatus}
                    <SyncBadge status={configStatus} />
                    <span class="text-neutral-500 dark:text-fg-dim">Settings managed by the file are read-only in Coolify.</span>
                {:else}
                    <StatusBadge label="Not connected" />
                    <span class="text-neutral-500 dark:text-fg-dim">Every setting is edited in Coolify.</span>
                {/if}
            </div>
        </SettingsSection>

        {#if canDelete}
            <section
                class="overflow-hidden rounded-[10px] border border-red-300 bg-red-50/80 dark:border-red-500/25 dark:bg-red-500/[0.06]">
                <div class="flex flex-col gap-4 px-5 py-4 sm:flex-row sm:items-start sm:justify-between">
                    <div class="min-w-0">
                        <h2 class="text-sm font-semibold text-red-800 dark:text-red-300">Delete environment</h2>
                        <p class="mt-1 max-w-2xl text-sm text-red-700/80 dark:text-red-200/70">
                            Remove every resource before permanently deleting this environment.
                        </p>
                    </div>
                    <div class="shrink-0 sm:pt-0.5">
                        <ModalConfirmation title="Confirm Environment Deletion?" buttonTitle="Delete" isErrorButton
                            actions={['This will delete the selected environment.']}
                            confirmationLabel="Please confirm the execution of the actions by entering the Environment Name below"
                            shortConfirmationLabel="Environment Name" confirmationText={environment.name} confirmWithPassword={false}
                            step2ButtonText="Permanently Delete"
                            onsubmit={(payload) => submitConfirmation(urls.destroy, payload, { method: 'DELETE' })} />
                    </div>
                </div>
            </section>
        {/if}
        </div>
    </div>
</div>
