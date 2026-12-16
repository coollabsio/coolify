<script lang="ts">
    // components/helper.blade.php: an info icon with a popup on hover, focus, or tap.
    import { portal } from '@/lib/portal';
    import Reicon from './Reicon.svelte';

    let { helper, label = 'More information' }: {
        /** HTML, like {!! $helper !!} in Blade. Pass only trusted text. */
        helper: string;
        label?: string;
    } = $props();

    const popupId = $props.id();
    let open = $state(false);
    let style = $state('');
    let trigger = $state<HTMLButtonElement>();
    let popup = $state<HTMLDivElement>();
    let hideTimer: ReturnType<typeof setTimeout> | null = null;

    function show(): void {
        cancelHide();
        open = true;
        requestAnimationFrame(position);
    }

    function hide(): void {
        cancelHide();
        hideTimer = setTimeout(() => (open = false), 150);
    }

    function cancelHide(): void {
        if (hideTimer) {
            clearTimeout(hideTimer);
            hideTimer = null;
        }
    }

    function close(): void {
        cancelHide();
        open = false;
    }

    function closeWhenFocusLeaves(): void {
        queueMicrotask(() => {
            const active = document.activeElement;
            if (!trigger?.contains(active) && !popup?.contains(active)) {
                close();
            }
        });
    }

    function closeWhenPointerIsOutside(event: PointerEvent): void {
        const target = event.target as Node;
        if (open && !trigger?.contains(target) && !popup?.contains(target)) {
            close();
        }
    }

    function position(): void {
        if (!open || !trigger || !popup) {
            return;
        }
        const padding = 8;
        const viewport = window.visualViewport;
        const viewportLeft = viewport?.offsetLeft ?? 0;
        const viewportTop = viewport?.offsetTop ?? 0;
        const viewportWidth = viewport?.width ?? window.innerWidth;
        const viewportHeight = viewport?.height ?? window.innerHeight;
        const viewportRight = viewportLeft + viewportWidth;
        const viewportBottom = viewportTop + viewportHeight;
        const popupWidth = Math.min(320, Math.max(0, viewportWidth - padding * 2));
        const availableHeight = Math.max(0, viewportHeight - padding * 2);

        const triggerRect = trigger.getBoundingClientRect();
        const popupRect = popup.getBoundingClientRect();
        let top = triggerRect.bottom + padding;
        let left = triggerRect.right - popupRect.width;
        if (top + popupRect.height > viewportBottom - padding) {
            top = triggerRect.top - popupRect.height - padding;
        }
        left = Math.min(Math.max(viewportLeft + padding, left), viewportRight - popupRect.width - padding);
        top = Math.min(Math.max(viewportTop + padding, top), viewportBottom - popupRect.height - padding);

        style = `max-width: ${popupWidth}px; max-height: ${availableHeight}px; overflow-y: auto; top: ${top}px; left: ${left}px;`;
    }

    $effect(() => {
        const viewport = window.visualViewport;
        viewport?.addEventListener('resize', position);
        viewport?.addEventListener('scroll', position);

        return () => {
            viewport?.removeEventListener('resize', position);
            viewport?.removeEventListener('scroll', position);
        };
    });
</script>

<svelte:window onpointerdown={closeWhenPointerIsOutside} onkeydown={(event) => event.key === 'Escape' && close()}
    onresize={position} onscroll={position} />

<div class="relative inline-flex align-middle">
    <!-- button (not div) so label-for associations do not steal the click on mobile -->
    <button type="button" bind:this={trigger} data-icon-tooltip-ignore
        class="info-helper relative inline-flex shrink-0 items-center justify-center border-0 bg-transparent p-0 leading-none size-3.5"
        aria-label={label} aria-describedby={open ? popupId : null}
        onmouseenter={show} onmouseleave={hide} onfocus={show} onblur={closeWhenFocusLeaves}
        onclick={(event) => { event.preventDefault(); event.stopPropagation(); show(); }}>
        <Reicon name="info-circle" class="size-3.5 text-neutral-400 transition-colors hover:text-neutral-600 dark:text-fg-faint dark:hover:text-fg-dim" />
    </button>
    {#if open}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
        <div use:portal bind:this={popup} id={popupId} role="tooltip" {style}
            class="info-helper-popup fixed z-[10000] w-max max-w-[min(20rem,calc(100vw-2rem))] whitespace-normal"
            onmouseenter={cancelHide} onmouseleave={hide} onfocusout={closeWhenFocusLeaves} onclick={(event) => event.stopPropagation()}>
            <div class="px-3 py-2.5 text-[13px] leading-5">
                {@html helper}
            </div>
        </div>
    {/if}
</div>
