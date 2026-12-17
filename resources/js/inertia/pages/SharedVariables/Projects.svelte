<script lang="ts">
    // livewire/shared-variables/project/index.blade.php (Livewire\SharedVariables\Project\Index): the projects whose
    // shared variables the user can read, as a grid or a list, with a search.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SharedVariablesLayout from '@/components/shared-variables/SharedVariablesLayout.svelte';
    import ViewControls from '@/components/shared-variables/ViewControls.svelte';
    import { matchesSearch, storedViewMode } from '@/components/shared-variables/search';

    type ProjectRow = { uuid: string; name: string; description: string | null; iconUrl: string | null; variables: number; url: string };

    let { projects, searchItems }: { projects: ProjectRow[]; searchItems: unknown[] } = $props();

    const storageKey = 'shared-variables-projects-view';
    let search = $state('');
    let viewMode = $state(storedViewMode(storageKey));
    const plural = (count: number): string => (count === 1 ? 'variable' : 'variables');
</script>

<SharedVariablesLayout {searchItems}>
    <div class="w-full">
        {#if projects.length === 0}
            <Empty title="No projects" description="Projects that you can read show here. Create a project to add project-wide variables."
                iconName="projects" />
        {:else}
            <ViewControls label="projects" {storageKey} bind:search bind:viewMode />

            {#if viewMode === 'grid'}
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each projects as project (project.uuid)}
                        {#if matchesSearch(search, [project.name, project.description])}
                            <AppLink class="group flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                                href={project.url}>
                                <div class="flex items-start gap-3">
                                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                        {#if project.iconUrl}
                                            <img src={project.iconUrl} alt="{project.name} icon" class="h-full w-full rounded-lg object-cover">
                                        {:else}
                                            <Reicon name="projects" class="size-4" />
                                        {/if}
                                    </div>
                                    <div class="min-w-0 flex-1 self-center">
                                        <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{project.name}</h2>
                                        {#if project.description}
                                            <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">{project.description}</p>
                                        {/if}
                                    </div>
                                </div>
                                <div class="mt-auto pt-4 text-[11px] text-neutral-500 dark:text-fg-dim">
                                    {project.variables} {plural(project.variables)}
                                </div>
                            </AppLink>
                        {/if}
                    {/each}
                </div>
            {:else}
                <div class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    {#each projects as project (project.uuid)}
                        {#if matchesSearch(search, [project.name, project.description])}
                            <AppLink href={project.url}
                                class="flex min-h-14 items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                {#if project.iconUrl}
                                    <img src={project.iconUrl} alt="{project.name} icon" class="size-4 shrink-0 rounded object-cover">
                                {:else}
                                    <Reicon name="projects" class="size-4 shrink-0 text-neutral-500 dark:text-fg-dim" />
                                {/if}
                                <div class="min-w-0 flex-1"><div class="truncate text-[13px] font-medium">{project.name}</div><div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{project.description ?? ''}</div></div>
                                <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">{project.variables} {plural(project.variables)}</span>
                            </AppLink>
                        {/if}
                    {/each}
                </div>
            {/if}
        {/if}
    </div>
</SharedVariablesLayout>
