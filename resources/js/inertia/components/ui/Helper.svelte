<script lang="ts">
    // components/helper.blade.php: an info icon with a popup on hover, focus, or tap.
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    import type { TransitionConfig } from 'svelte/transition';
    import { portal } from '@/lib/portal';
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { easeIn, easeOut } from '@/lib/transitions';
    import Reicon from './Reicon.svelte';

    let { helper, label = 'More information', trigger: triggerContent, icon, class: className = '' }: {
        /** Text, or a snippet for text with markup ({!! $helper !!} in Blade). */
        helper: string | Snippet;
        label?: string;
        /** <x-slot:trigger>: replaces the info icon (the button then has no fixed size). */
        trigger?: Snippet;
        /** <x-slot:icon>: replaces the info icon inside the fixed-size button. */
        icon?: Snippet;
        class?: ClassValue;
    } = $props();

    /** x-transition enter: opacity-0 translate-y-0.5 -> opacity-100 translate-y-0, 100 ms ease-out. */
    function popupIn(_node: Element): TransitionConfig {
        return { duration: 100, easing: easeOut, css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * 0.125}rem)` };
    }

    /** x-transition leave: opacity-100 -> opacity-0, 75 ms ease-in. */
    function popupOut(_node: Element): TransitionConfig {
        return { duration: 75, easing: easeIn, css: (t) => `opacity: ${t}` };
    }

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

    /**
     * Focus that moves into the popup (a link in it) or stays under the pointer on it keeps it open. During blur,
     * document.activeElement is still <body>, so the next focus comes from relatedTarget: a mousedown on a link
     * would otherwise close the popup before its click.
     */
    function closeWhenFocusLeaves(event: FocusEvent): void {
        const next = event.relatedTarget as Node | null;
        if (trigger?.contains(next) || popup?.contains(next) || popup?.matches(':hover')) {
            return;
        }
        close();
    }

    function closeWhenPointerIsOutside(event: PointerEvent): void {
        const target = event.target as Node;
        if (open && !trigger?.contains(target) && !popup?.contains(target)) {
            close();
        }
    }

    /**
     * The popup is in <body>, so a click in it must not reach the click-outside handler of a parent modal or menu.
     * That also hides it from keepSvelteUiOnLinks(), so a link in it keeps the Svelte UI here.
     */
    function clickInPopup(event: MouseEvent): void {
        event.stopPropagation();
        const link = (event.target as Element | null)?.closest('a[href]') as HTMLAnchorElement | null;
        if (link && !event.defaultPrevented && !link.hasAttribute('download')) {
            link.href = keepSvelteUi(link.href);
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

        style = `max-width: ${popupWidth}px; max-height: ${availableHeight}px; top: ${top}px; left: ${left}px;`;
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

<div class={['relative inline-flex align-middle', className]}>
    <!-- button (not div) so label-for associations do not steal the click on mobile -->
    <button type="button" bind:this={trigger} data-icon-tooltip-ignore
        class={['info-helper relative inline-flex shrink-0 items-center justify-center border-0 bg-transparent p-0 leading-none', !triggerContent && 'size-3.5']}
        aria-label={label} aria-describedby={open ? popupId : null}
        onmouseenter={show} onmouseleave={hide} onfocus={show} onblur={closeWhenFocusLeaves}
        onclick={(event) => { event.preventDefault(); event.stopPropagation(); show(); }}>
        {#if triggerContent}
            {@render triggerContent()}
        {:else if icon}
            {@render icon()}
        {:else}
            <Reicon name="info-circle" class="size-3.5 text-neutral-400 transition-colors hover:text-neutral-600 dark:text-fg-faint dark:hover:text-fg-dim" />
        {/if}
    </button>
    {#if open}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
        <!-- overflow-y-auto as a class: Svelte clears style.overflow at the end of the transition. -->
        <div use:portal bind:this={popup} id={popupId} role="tooltip" {style} in:popupIn out:popupOut
            class="info-helper-popup fixed z-[10000] w-max max-w-[min(20rem,calc(100vw-2rem))] overflow-y-auto whitespace-normal"
            onmouseenter={cancelHide} onmouseleave={hide} onfocusout={closeWhenFocusLeaves} onclick={clickInPopup}>
            <div class="px-3 py-2.5 text-[13px] leading-5">
                {#if typeof helper === 'string'}{helper}{:else}{@render helper()}{/if}
            </div>
        </div>
    {/if}
</div>
