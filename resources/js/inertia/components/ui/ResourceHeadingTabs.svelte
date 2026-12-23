<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';

    export type ResourceHeadingTabsProps = {
        class?: ClassValue;
        listClass?: ClassValue;
        /** The tab links. Mark the active one with aria-current="page" or data-active. */
        children?: Snippet;
    };
</script>

<script lang="ts">
    // components/resource-heading-tabs.blade.php: a scrollable tab strip with overflow arrows that appear only
    // when more tabs are off-screen. After load and each Inertia navigation the active tab is centered.
    import { router } from '@inertiajs/svelte';
    import { tick } from 'svelte';

    let { class: className = '', listClass = '', children }: ResourceHeadingTabsProps = $props();

    let list = $state<HTMLDivElement>();
    let canStart = $state(false);
    let canEnd = $state(false);

    function update(): void {
        if (!list) {
            return;
        }
        const max = Math.max(0, list.scrollWidth - list.clientWidth);
        const left = Math.min(Math.max(0, list.scrollLeft), max);
        canStart = left > 1;
        canEnd = max - left > 1;
    }

    function scrollByDir(dir: 'start' | 'end'): void {
        if (!list) {
            return;
        }
        const amount = Math.max(80, Math.floor(list.clientWidth * 0.7));
        list.scrollBy({ left: dir === 'start' ? -amount : amount, behavior: 'smooth' });
    }

    function findActiveTab(): HTMLElement | null {
        if (!list) {
            return null;
        }

        return (Array.from(list.children).find((child) => {
            if (!(child instanceof HTMLElement)) {
                return false;
            }
            if (child.getAttribute('aria-current') === 'page' || child.hasAttribute('data-active')) {
                return true;
            }
            // Active resource tabs use coollabs/warning highlight classes.
            const cls = typeof child.className === 'string' ? child.className : '';

            return cls.includes('ring-coollabs') || cls.includes('bg-coollabs') || cls.includes('ring-warning') || cls.includes('bg-warning');
        }) as HTMLElement | undefined) ?? null;
    }

    function scrollActiveIntoView(): void {
        const active = findActiveTab();
        if (!list || !active) {
            update();
            return;
        }
        // Center the active tab so right-edge items are fully visible after navigation.
        const listWidth = list.clientWidth;
        const maxScroll = Math.max(0, list.scrollWidth - listWidth);
        const activeCenter = active.offsetLeft + active.offsetWidth / 2;
        list.scrollTo({ left: Math.min(maxScroll, Math.max(0, activeCenter - listWidth / 2)), behavior: 'auto' });
        update();
    }

    async function scheduleScrollActiveIntoView(): Promise<void> {
        // Layout may not be final on first paint (fonts, flex).
        await tick();
        scrollActiveIntoView();
        requestAnimationFrame(() => {
            scrollActiveIntoView();
            requestAnimationFrame(scrollActiveIntoView);
        });
    }

    let resizeTimer: ReturnType<typeof setTimeout> | null = null;

    function debouncedUpdate(): void {
        if (resizeTimer) {
            clearTimeout(resizeTimer);
        }
        resizeTimer = setTimeout(update, 50);
    }

    $effect(() => {
        const el = list;
        if (!el) {
            return;
        }
        scheduleScrollActiveIntoView();
        const stopNavigate = router.on('navigate', () => scheduleScrollActiveIntoView());
        const resizeObserver = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(update);
        resizeObserver?.observe(el);
        const mutationObserver = typeof MutationObserver === 'undefined' ? null : new MutationObserver(update);
        mutationObserver?.observe(el, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['class', 'aria-current', 'data-active'] });

        return () => {
            stopNavigate();
            resizeObserver?.disconnect();
            mutationObserver?.disconnect();
            if (resizeTimer) {
                clearTimeout(resizeTimer);
            }
        };
    });
</script>

<svelte:window onresize={debouncedUpdate} />

<div class={['resource-heading-tabs-scroller relative isolate min-w-0', className]}>
    <div bind:this={list} onscroll={update}
        class={['resource-heading-tabs flex w-full min-w-0 items-center gap-0.5 overflow-x-auto', listClass]}
        data-overflow-start={canStart ? '' : null} data-overflow-end={canEnd ? '' : null}>
        {@render children?.()}
    </div>

    <button type="button" class={['resource-heading-tabs-control is-start', canStart && 'is-visible']}
        aria-label="Scroll tabs left" aria-hidden={(!canStart).toString() as 'true' | 'false'} tabindex={canStart ? 0 : -1}
        onclick={() => scrollByDir('start')}>
        <span class="resource-heading-tabs-control-icon" aria-hidden="true">
            <svg viewBox="0 0 16 16" fill="none" class="size-3.5">
                <path d="M9.25 4.25L5.75 8L9.25 11.75" stroke="currentColor" stroke-width="2"
                    stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </span>
    </button>

    <button type="button" class={['resource-heading-tabs-control is-end', canEnd && 'is-visible']}
        aria-label="Scroll tabs right" aria-hidden={(!canEnd).toString() as 'true' | 'false'} tabindex={canEnd ? 0 : -1}
        onclick={() => scrollByDir('end')}>
        <span class="resource-heading-tabs-control-icon" aria-hidden="true">
            <svg viewBox="0 0 16 16" fill="none" class="size-3.5">
                <path d="M6.75 4.25L10.25 8L6.75 11.75" stroke="currentColor" stroke-width="2"
                    stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </span>
    </button>
</div>
