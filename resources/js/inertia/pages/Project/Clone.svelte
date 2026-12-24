<script lang="ts">
    // livewire/project/clone-me.blade.php (Livewire\Project\CloneMe; App\Http\Controllers\Web\Project\
    // EnvironmentCloneController): the new name, the destination, and the resources that the clone copies.
    // Like Livewire, a failed clone is an error toast; a clone opens the new environment.
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { toast } from '@/lib/toast';

    type CloneType = 'environment' | 'project';

    let props: {
        project: { name: string };
        environment: { name: string };
        newName: string;
        destinations: { uuid: string; name: string; serverName: string }[];
        resources: { name: string; type: 'Application' | 'Database' | 'Service'; description: string | null }[];
        /** "<resource> / <source>": the secret manager sources whose token does not allow a new environment. */
        omittedSources: string[];
        cloneUrl: string;
    } = $props();

    // svelte-ignore state_referenced_locally (the random suggestion when the page opened)
    let newName = $state(props.newName);
    let cloneVolumeData = $state(false);
    let selectedDestination = $state<string | null>(null);
    let cloning = $state<CloneType | null>(null);

    const plural = (count: number, word: string): string => `${count} ${count === 1 ? word : `${word}s`}`;
    const cloneTypes: [CloneType, string][] = [['environment', 'Clone to environment'], ['project', 'Clone to project']];

    /** Livewire selectServer(): a click on the selected row clears the selection. */
    function select(uuid: string): void {
        selectedDestination = selectedDestination === uuid ? null : uuid;
    }

    /** Livewire clone($type). */
    async function clone(type: CloneType): Promise<true> {
        cloning = type;
        try {
            const response = await fetch(props.cloneUrl, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify({ type, newName, selectedDestination, cloneVolumeData }),
            });
            const body = (await response.json().catch(() => ({}))) as { redirect?: string; message?: string };
            if (response.ok && body.redirect) {
                router.visit(body.redirect);
            } else {
                toast('error', 'Error', body.message ?? 'Something went wrong.');
            }
        } catch {
            toast('error', 'Error', 'Something went wrong.');
        } finally {
            cloning = null;
        }
        return true;
    }
</script>

<div>
    <div class="w-full max-w-none">
        <header class="mb-5">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{props.environment.name}</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                Clone this environment inside {props.project.name}
            </p>
        </header>

        <div class="flex flex-col gap-6">
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Clone environment</h2>
                    <p>Copy every resource from {props.environment.name} to a new project or environment.</p>
                </div>
            </div>
            <div class="application-settings-section-body">
                {#if props.omittedSources.length > 0}
                    <Callout type="warning" title="The clone will omit these secret manager sources" class="mb-4">
                        <ul class="list-disc pl-4">
                            {#each props.omittedSources as source (source)}
                                <li>{source}</li>
                            {/each}
                        </ul>
                        The clone keeps the variable references. Link replacement sources before deployment.
                    </Callout>
                {/if}
                <div class="max-w-md">
                    <Input required id="newName" label="New name" bind:value={newName} disabled={cloning !== null} />
                </div>
                <div class="mt-4 max-w-md">
                    <Checkbox id="cloneVolumeData" label="Clone volume data" bind:checked={cloneVolumeData}
                        helper="Copies the data of the persistent volumes to the clones. Running source resources are stopped while the data is copied and started again afterwards." />
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Destination</h2>
                    <p>Choose the server and Docker network that will receive the cloned resources.</p>
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                <div class="data-table">
                    <div class="data-table-header clone-destinations-table-grid">
                        <span><span class="sr-only">Selected</span></span>
                        <span>Server</span>
                        <span>Network</span>
                    </div>
                    {#each props.destinations as destination (destination.uuid)}
                        {@const selected = selectedDestination === destination.uuid}
                        <button type="button" onclick={() => select(destination.uuid)}
                            class={[
                                'data-table-row clone-destinations-table-grid w-full border-b border-neutral-200 text-left last:border-b-0 dark:border-white/[0.06]',
                                selected && 'bg-coollabs/5 dark:bg-brand/[0.08]',
                            ]}>
                            <span class={[
                                'flex size-4 items-center justify-center rounded-full border',
                                selected ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white' : 'border-neutral-300 dark:border-white/[0.15]',
                            ]}>
                                {#if selected}
                                    <span class="size-1.5 rounded-full bg-current"></span>
                                {/if}
                            </span>
                            <span class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                {destination.serverName}
                            </span>
                            <span class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">
                                {destination.name}
                            </span>
                        </button>
                    {/each}
                    <div
                        class="flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                        {plural(props.destinations.length, 'destination')}
                    </div>
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Resources</h2>
                    <p>{plural(props.resources.length, 'resource')} will be cloned.</p>
                </div>
            </div>
            <div class="application-settings-section-body p-0!">
                <div class="data-table">
                    <div class="data-table-header clone-resources-table-grid">
                        <span>Name</span>
                        <span>Type</span>
                        <span>Description</span>
                    </div>
                    {#each props.resources as resource, index (index)}
                        <div
                            class="data-table-row clone-resources-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.06]">
                            <div class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                {resource.name}
                            </div>
                            <div><StatusBadge status={resource.type} type="neutral" /></div>
                            <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                {resource.description || '-'}
                            </div>
                        </div>
                    {/each}
                    <div
                        class="flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                        {plural(props.resources.length, 'resource')}
                    </div>
                </div>
                <div
                    class="flex flex-col gap-2 border-t border-neutral-200 p-4 sm:flex-row sm:justify-end dark:border-white/[0.06]">
                    {#if cloneVolumeData}
                        {#each cloneTypes as [cloneType, cloneLabel] (cloneType)}
                            <div>
                                <ModalConfirmation title="Clone with volume data?" confirmWithText={false} confirmWithPassword={false}
                                    step2ButtonText={cloneLabel}
                                    warningMessage="Running source resources are unavailable while their volume data is copied."
                                    actions={[
                                        'Running source resources are stopped while their volume data is copied.',
                                        'They are started again after the copy, also when the copy fails.',
                                    ]}
                                    onsubmit={() => clone(cloneType)}>
                                    {#snippet trigger()}
                                        <Button isHighlighted disabled={!selectedDestination} loading={cloning === cloneType}>
                                            {cloneLabel}
                                        </Button>
                                    {/snippet}
                                </ModalConfirmation>
                            </div>
                        {/each}
                    {:else}
                        {#each cloneTypes as [cloneType, cloneLabel] (cloneType)}
                            <Button isHighlighted onclick={() => clone(cloneType)} disabled={!selectedDestination || cloning !== null}
                                loading={cloning === cloneType}>
                                {cloneLabel}
                            </Button>
                        {/each}
                    {/if}
                </div>
            </div>
        </section>
        </div>
    </div>
</div>
