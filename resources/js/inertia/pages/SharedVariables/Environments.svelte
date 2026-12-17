<script lang="ts">
    // livewire/shared-variables/environment/index.blade.php (Livewire\SharedVariables\Environment\Index): per project,
    // the environments whose shared variables the user can read, as a grid or a list, with a search.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SectionHeading from '@/components/ui/SectionHeading.svelte';
    import SharedVariablesLayout from '@/components/shared-variables/SharedVariablesLayout.svelte';
    import ViewControls from '@/components/shared-variables/ViewControls.svelte';
    import { matchesSearch, storedViewMode } from '@/components/shared-variables/search';

    type EnvironmentRow = { uuid: string; name: string; description: string | null; url: string };
    type ProjectRow = { uuid: string; name: string; description: string | null; environments: EnvironmentRow[] };

    let { projects, searchItems }: { projects: ProjectRow[]; searchItems: unknown[] } = $props();

    const storageKey = 'shared-variables-environments-view';
    let search = $state('');
    let viewMode = $state(storedViewMode(storageKey));
</script>

<SharedVariablesLayout {searchItems}>
    <div class="w-full">
        {#if projects.length === 0}
            <Empty title="No environments" description="Environments that you can read show here. Create an environment to add environment-wide variables." iconName="layers" />
        {:else}
            <ViewControls label="environments" {storageKey} bind:search bind:viewMode />

            {#if viewMode === 'grid'}
                <div class="flex flex-col gap-6">
                    {#each projects as project (project.uuid)}
                        {#if matchesSearch(search, [project.name, project.description, ...project.environments.flatMap((environment) => [environment.name, environment.description])])}
                            <section>
                                <SectionHeading title={project.name} subtitle={project.description || 'Project environments'} />
                                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                                    {#each project.environments as environment (environment.uuid)}
                                        {#if matchesSearch(search, [environment.name, environment.description, project.name])}
                                            <AppLink
                                                class="group flex min-h-24 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                                                href={environment.url}>
                                                <div class="flex items-start gap-3">
                                                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim"><Reicon name="layers" class="size-4" /></div>
                                                    <div class="min-w-0 flex-1 self-center"><h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{environment.name}</h3>{#if environment.description}<p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">{environment.description}</p>{/if}</div>
                                                </div>
                                            </AppLink>
                                        {/if}
                                    {/each}
                                </div>
                            </section>
                        {/if}
                    {/each}
                </div>
            {:else}
                <div class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    {#each projects as project (project.uuid)}
                        {#each project.environments as environment (environment.uuid)}
                            {#if matchesSearch(search, [environment.name, environment.description, project.name])}
                                <AppLink href={environment.url}
                                    class="flex min-h-14 items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                    <Reicon name="layers" class="size-4 shrink-0 text-neutral-500 dark:text-fg-dim" />
                                    <div class="min-w-0 flex-1"><div class="truncate text-[13px] font-medium">{environment.name}</div><div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{environment.description ?? ''}</div></div>
                                    <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">{project.name}</span>
                                </AppLink>
                            {/if}
                        {/each}
                    {/each}
                </div>
            {/if}
        {/if}
    </div>
</SharedVariablesLayout>
