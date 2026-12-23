<script lang="ts">
    // livewire/destination/resources.blade.php (Livewire\Destination\Resources): the applications, databases, and
    // services on this Docker network, with a search.
    import SettingsLayout, { type SettingsLayoutData } from '@/components/destination/SettingsLayout.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    type Row = { uuid: string; type: string; name: string; project: string | null; environment: string | null; url: string | null; search: string };

    let { layout, resources }: { layout: SettingsLayoutData; resources: Row[] } = $props();

    // x-model.debounce.150ms="search"
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));

    const visible = (row: Row): boolean => search === '' || row.search.includes(search.toLowerCase());
    const ucfirst = (value: string): string => value.charAt(0).toUpperCase() + value.slice(1);
    const rowClass = 'grid min-h-13 min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.07]';
</script>

{#snippet cells(row: Row)}
    <span class="truncate text-neutral-500 dark:text-fg-dim">{row.project ?? ''}</span>
    <span class="truncate text-neutral-500 dark:text-fg-dim">{row.environment ?? ''}</span>
    <span class="truncate font-medium text-black dark:text-fg">{row.name}</span>
    <span class="text-neutral-500 dark:text-fg-dim">{ucfirst(row.type)}</span>
{/snippet}

<SettingsLayout {layout} menuLabel="Destination settings">
    <div class="application-settings-form">
        <SettingsSection title="Resources" description="Applications, databases, and services connected to this Docker network." flush>
            {#if resources.length === 0}
                <Empty title="No resources use this destination"
                    description="Resources will appear here after they are deployed to this network."
                    iconName="destinations" size="sm" />
            {:else}
                <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                    <div class="relative w-full max-w-sm">
                        <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                        <input type="search" placeholder="Search resources" oninput={onSearchInput}
                            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    </div>
                </div>

                <div class="overflow-x-auto">
                    <div class="grid min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                        <div>Project</div>
                        <div>Environment</div>
                        <div>Resource</div>
                        <div>Type</div>
                    </div>
                    {#each resources as row (`${row.type}-${row.uuid}`)}
                        {#if row.url}
                            <AppLink href={row.url} style={visible(row) ? undefined : 'display: none;'}
                                class="{rowClass} transition-colors hover:bg-neutral-50 hover:no-underline dark:hover:bg-white/[0.025]">
                                {@render cells(row)}
                            </AppLink>
                        {:else}
                            <div class={rowClass} style:display={visible(row) ? null : 'none'}>
                                {@render cells(row)}
                            </div>
                        {/if}
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
</SettingsLayout>
