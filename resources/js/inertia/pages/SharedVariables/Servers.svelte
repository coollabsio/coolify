<script lang="ts">
    // livewire/shared-variables/server/index.blade.php (Livewire\SharedVariables\Server\Index): the servers of the
    // team, as a grid or a list, with a search.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import SharedVariablesLayout from '@/components/shared-variables/SharedVariablesLayout.svelte';
    import ViewControls from '@/components/shared-variables/ViewControls.svelte';
    import { matchesSearch, storedViewMode } from '@/components/shared-variables/search';

    type ServerRow = { uuid: string; name: string; description: string | null; ip: string; functional: boolean; url: string };

    let { servers, searchItems }: { servers: ServerRow[]; searchItems: unknown[] } = $props();

    const storageKey = 'shared-variables-servers-view';
    let search = $state('');
    let viewMode = $state(storedViewMode(storageKey));
</script>

{#snippet status(server: ServerRow)}
    <StatusBadge status={server.functional ? 'Ready' : 'Validation required'} type={server.functional ? 'success' : 'warning'} />
{/snippet}

<SharedVariablesLayout {searchItems}>
    <div class="w-full">
        {#if servers.length === 0}
            <Empty title="No servers yet" description="Add a server before creating server-wide variables." iconName="servers" />
        {:else}
            <ViewControls label="servers" {storageKey} bind:search bind:viewMode />

            {#if viewMode === 'grid'}
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each servers as server (server.uuid)}
                        {#if matchesSearch(search, [server.name, server.description, server.ip])}
                            <AppLink class="group flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                                href={server.url}>
                                <div class="flex items-start gap-3">
                                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim"><Reicon name="servers" class="size-4" /></div>
                                    <div class="min-w-0 flex-1"><h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{server.name}</h2><p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">{server.description || server.ip}</p></div>
                                </div>
                                <div class="mt-auto pt-4">{@render status(server)}</div>
                            </AppLink>
                        {/if}
                    {/each}
                </div>
            {:else}
                <div class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    {#each servers as server (server.uuid)}
                        {#if matchesSearch(search, [server.name, server.description, server.ip])}
                            <AppLink href={server.url}
                                class="flex min-h-14 items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                <Reicon name="servers" class="size-4 shrink-0 text-neutral-500 dark:text-fg-dim" />
                                <div class="min-w-0 flex-1"><div class="truncate text-[13px] font-medium">{server.name}</div><div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{server.description || server.ip}</div></div>
                                {@render status(server)}
                            </AppLink>
                        {/if}
                    {/each}
                </div>
            {/if}
        {/if}
    </div>
</SharedVariablesLayout>
