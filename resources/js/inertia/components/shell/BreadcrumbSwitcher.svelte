<script lang="ts">
    // components/breadcrumb-switcher.blade.php, with the status meta of the top breadcrumb.
    import { tick } from 'svelte';
    import Icon from '@/components/ui/Reicon.svelte';
    import { clickOutside, visit, type BreadcrumbSwitcher } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';

    let { switcher, nameOf }: { switcher: BreadcrumbSwitcher; nameOf: (uuid: string | null | undefined, name: string) => string } = $props();

    let open = $state(false);
    let search = $state('');
    let debouncedSearch = $state('');
    let searchInput = $state<HTMLInputElement>();
    let statusOverride = $state<boolean | null>(null);

    const href = $derived(switcher.items.find((item) => item.active)?.href ?? null);
    const singular = $derived(switcher.title.toLowerCase().replace(/s$/, ''));
    const plain = $derived(switcher.variant === 'plain');
    const ok = $derived(statusOverride ?? switcher.status?.ok ?? false);

    $effect(() => {
        const value = search;
        const timer = setTimeout(() => (debouncedSearch = value), 150);
        return () => clearTimeout(timer);
    });

    // A page sends the status event (for example storage-status-changed) after a connection test.
    // The status as text, because each partial reload of the page makes a new `switcher` object.
    const statusKey = $derived(JSON.stringify([switcher.uuid, switcher.status]));
    $effect(() => {
        void statusKey;
        statusOverride = null;
    });
    const eventName = $derived(switcher.status?.event);
    $effect(() => {
        if (!eventName) {
            return;
        }
        const listener = (event: Event) => (statusOverride = Boolean((event as CustomEvent<{ isUsable?: boolean }>).detail?.isUsable));
        window.addEventListener(eventName, listener);
        return () => window.removeEventListener(eventName, listener);
    });

    async function toggle() {
        open = !open;
        if (open) {
            search = '';
            debouncedSearch = '';
            await tick();
            searchInput?.focus();
        }
    }
</script>

{#snippet trigger()}
    <div class="flex h-8 min-w-0 items-center rounded-md opacity-70 transition-[background-color,opacity] hover:bg-neutral-100 hover:opacity-100 dark:hover:bg-white/[0.05]">
        <a href={href} use:visit title="Go to {singular}" class="flex h-8 min-w-0 items-center pr-1 pl-2">
            <span class="min-w-0 truncate font-semibold text-black dark:text-fg">{nameOf(switcher.uuid, switcher.label)}</span>
        </a>
        <button type="button" onclick={toggle} title="Switch {singular}" class="flex h-8 shrink-0 items-center px-0.5">
            <svg class="size-4 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24" fill="none">
                <path d="M8 9l4-4 4 4M8 15l4 4 4-4" stroke="currentColor" stroke-width="1.6"
                    stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </button>
    </div>
{/snippet}

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
<div class="relative min-w-0 shrink" use:clickOutside={() => (open = false)}>
    {#if plain}
        {@render trigger()}
    {:else}
        <div class="flex h-8 min-w-0 items-center gap-1">
            {@render trigger()}
            {#if switcher.status}
                <span class="inline-flex h-[22px] shrink-0 items-center gap-1.5 text-xs text-neutral-700 dark:text-fg">
                    <span class={['size-1.5 rounded-full', ok ? 'bg-[#3fb950]' : switcher.status.failTone === 'warning' ? 'bg-warning' : 'bg-red-500']}></span>
                    <span>{ok ? switcher.status.okText : switcher.status.failText}</span>
                </span>
            {/if}
            {#if switcher.metaSlot}
                <div id={switcher.metaSlot} class="contents"></div>
            {/if}
        </div>
    {/if}

    {#if open}
        <div transition:alpineFade={{ duration: 120 }} class="listbox-panel scrollbar left-0! z-[90]! max-h-80! min-w-56 max-w-72">
            {#if !plain}
            <div class="searchable-listbox-search">
                <Icon name="search" class="pointer-events-none absolute top-1/2 left-4 size-3 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input bind:this={searchInput} bind:value={search} type="search" autocomplete="off"
                    placeholder="Search {switcher.title.toLowerCase()}" class="searchable-listbox-search-input"
                    onkeydown={(event) => {
                        if (event.key === 'Escape') {
                            event.stopPropagation();
                            open = false;
                        }
                    }} />
            </div>
            {/if}
            <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                {switcher.title}
            </div>
            {#each switcher.items as item (item.href)}
                {#if nameOf(item.uuid, item.label).toLowerCase().includes(debouncedSearch.toLowerCase())}
                    <a href={item.href} use:visit onclick={() => (open = false)}
                        class={['listbox-option', item.active && 'bg-neutral-100 font-medium text-black dark:bg-white/[0.07] dark:text-fg']}>
                        <span class="min-w-0 flex-1 truncate">{nameOf(item.uuid, item.label)}</span>
                    </a>
                {/if}
            {/each}
        </div>
    {/if}
</div>
