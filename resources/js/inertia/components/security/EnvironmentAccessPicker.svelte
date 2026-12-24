<script lang="ts" module>
    export type EnvironmentProject = { uuid: string; name: string; environments: { uuid: string; name: string }[] };

    /** A resource that uses the token now, from IntegrationToken::resourcesWithAccess(). */
    export type ResourceWithAccess = { environmentUuid: string; label: string };

    /** The state of the picker. The selected environments stay while `All team environments` is chosen. */
    export type EnvironmentSelection = { restricted: boolean; uuids: string[] };

    /** The access value of the server: a list of environment UUIDs, or null for all team environments. */
    export const selectionOf = (access: string[] | null): EnvironmentSelection => ({ restricted: access !== null, uuids: [...(access ?? [])] });

    export const accessOf = (selection: EnvironmentSelection): string[] | null => (selection.restricted ? selection.uuids : null);
</script>

<script lang="ts">
    // livewire/security/secret-manager-environments.blade.php: which environments can use a secret manager token.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { id, projects, selection = $bindable(), resourcesWithAccess = [], error }: {
        id: string;
        projects: EnvironmentProject[];
        selection: EnvironmentSelection;
        resourcesWithAccess?: ResourceWithAccess[];
        error?: string;
    } = $props();

    let search = $state('');

    // The rows that the search shows. `Select all` and `Clear all` change only these rows.
    const shownProjects = $derived.by(() => {
        const needle = search.trim().toLowerCase();
        return projects
            .map((project) => ({
                ...project,
                environments: project.environments.filter(({ name }) => [project.name, name].some((text) => text.toLowerCase().includes(needle))),
            }))
            .filter((project) => project.environments.length > 0);
    });
    const affectedResources = $derived(resourcesWithAccess.filter(({ environmentUuid }) => !selection.uuids.includes(environmentUuid)));

    function setSelected(environments: { uuid: string }[], selected: boolean): void {
        const changed = environments.map(({ uuid }) => uuid);
        const others = selection.uuids.filter((uuid) => !changed.includes(uuid));
        selection = { ...selection, uuids: selected ? [...others, ...changed] : others };
    }
</script>

<div class="space-y-3">
    <Listbox {id} label="Environment access"
        helper="Use separate provider tokens for production and staging. Limit each token to the secrets it needs at the provider."
        options={[
            { value: 'all', label: 'All team environments' },
            { value: 'selected', label: 'Selected environments' },
        ]}
        bind:value={() => (selection.restricted ? 'selected' : 'all'), (value) => (selection = { ...selection, restricted: value === 'selected' })} />

    {#if selection.restricted}
        <div class="overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]">
            <div class="flex items-center gap-3 border-b border-neutral-200 p-2 dark:border-white/[0.08]">
                <div class="relative min-w-0 flex-1">
                    <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input type="search" class="input h-8! w-full pl-8! text-[12px]!" name="environmentSearch" bind:value={search}
                        onkeydown={(event) => event.key === 'Enter' && event.preventDefault()}
                        aria-label="Search projects and environments" placeholder="Search projects and environments" />
                </div>
                <span class="shrink-0 pr-1 text-[11px] text-neutral-500 dark:text-fg-dim">{selection.uuids.length} selected</span>
            </div>
            <div class="max-h-56 divide-y divide-neutral-200 overflow-y-auto dark:divide-white/[0.06]">
                {#each shownProjects as project (project.uuid)}
                    <div class="p-1">
                        <div class="flex items-center gap-2 py-1 pr-1 pl-2.5">
                            <Reicon name="folder" class="size-3.5 shrink-0 text-neutral-500 dark:text-fg-dim" />
                            <span class="min-w-0 flex-1 truncate text-[12px] font-semibold text-black dark:text-fg" title={project.name}>{project.name}</span>
                            <Button class="h-7! px-2.5! text-[11px]!" onclick={() => setSelected(project.environments, true)}>Select all</Button>
                            <Button class="h-7! px-2.5! text-[11px]!" onclick={() => setSelected(project.environments, false)}>Clear all</Button>
                        </div>
                        {#each project.environments as environment (environment.uuid)}
                            <Checkbox id="environment-{environment.uuid}" label={environment.name} domValue={environment.uuid} fullWidth
                                checked={selection.uuids.includes(environment.uuid)} onchange={(checked) => setSelected([environment], checked)} />
                        {/each}
                    </div>
                {/each}
                {#if projects.length === 0}
                    <p class="p-3 text-xs text-neutral-500 dark:text-fg-dim">No environments available.</p>
                {/if}
            </div>
        </div>

        {#if affectedResources.length > 0}
            <Callout type="warning" title="These resources will lose access when you save">
                <ul class="max-h-32 list-disc overflow-y-auto pl-4">
                    {#each affectedResources as resource, index (index)}
                        <li>{resource.label}</li>
                    {/each}
                </ul>
                Their next deployment can fail.
            </Callout>
        {/if}
        {#if selection.uuids.length === 0}
            <p class="text-xs text-warning">No environments selected. This blocks all access to this token.</p>
        {/if}
        <p class="text-[11px] text-neutral-500 dark:text-fg-dim">Removing access blocks future secret reads. Running containers keep their existing values.</p>
    {/if}
    {#if error}
        <p class="text-xs text-danger">{error}</p>
    {/if}
</div>
