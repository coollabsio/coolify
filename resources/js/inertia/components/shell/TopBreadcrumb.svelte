<script lang="ts">
    // components/top-breadcrumb.blade.php: team switcher, then the page context or the resource switchers.
    import { page } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import BreadcrumbSwitcher from './BreadcrumbSwitcher.svelte';
    import SwitchTeam from './SwitchTeam.svelte';
    import { shellProps, visit } from '@/lib/shell.svelte';

    let titleRepeats = $state(false);
    let renamed = $state<Record<string, string>>({});

    const breadcrumbs = $derived(shellProps().breadcrumbs);
    const context = $derived(breadcrumbs?.context ?? null);

    function nameOf(uuid: string | null | undefined, name: string): string {
        return (uuid && renamed[uuid]) || name;
    }

    // The context crumb hides when the page heading at the top repeats it.
    function syncTitle() {
        const expected = context?.label ?? '';
        const heading = document.querySelector<HTMLElement>('.app-main h1');
        const title = heading && heading.offsetHeight > 0 && heading.getBoundingClientRect().top < 140 ? (heading.textContent ?? '').trim() : '';
        titleRepeats = expected !== '' && title === expected;
    }

    // A page renames a resource in place (name-changed {uuid, name}).
    $effect(() => {
        const listener = (event: Event) => {
            const detail = (event as CustomEvent<{ uuid: string; name: string }>).detail;
            renamed[detail.uuid] = detail.name;
        };
        window.addEventListener('name-changed', listener);
        return () => window.removeEventListener('name-changed', listener);
    });

    $effect(() => {
        void page.url;
        void context;
        tick().then(syncTitle);
    });
</script>

<div class="flex min-w-0 items-center gap-0.5 text-[13px]" data-page-context={context?.label ?? ''}>
    <div class="shrink-0">
        <SwitchTeam />
    </div>

    {#if context && !titleRepeats}
        <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
        <a href={context.href} use:visit
            class="flex h-8 min-w-0 items-center truncate rounded-md px-2 font-semibold text-black opacity-70 transition-[background-color,opacity] hover:bg-neutral-100 hover:opacity-100 dark:text-fg dark:hover:bg-white/[0.05]">{context.label}</a>
    {/if}

    {#each breadcrumbs?.switchers ?? [] as switcher (switcher.title + switcher.uuid)}
        <BreadcrumbSwitcher {switcher} {nameOf} />
    {/each}
</div>
