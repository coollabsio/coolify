<script lang="ts">
    // components/modal-input.blade.php: a trigger and a dialog that opens on a click on it.
    import type { Snippet } from 'svelte';
    import { onDestroy, tick, untrack } from 'svelte';
    import { isInLaterDialog } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import Reicon from './Reicon.svelte';

    let {
        title = 'Are you sure?',
        subtitle = null,
        open = $bindable(false),
        closeOutside = true,
        isFullWidth = false,
        isLarge = false,
        fixedHeight = false,
        triggerClicks = true,
        focusFirstField = true,
        trigger,
        headerActions,
        footer,
        children,
    }: {
        title?: string;
        subtitle?: string | null;
        open?: boolean;
        closeOutside?: boolean;
        isFullWidth?: boolean;
        isLarge?: boolean;
        fixedHeight?: boolean;
        /** contentClicks of modal-input: false renders the trigger without opening the dialog on a click on it. */
        triggerClicks?: boolean;
        /**
         * Focus the first field when the dialog opens (the $watch of modal-input). False focuses the first tabbable
         * element instead, like x-trap alone: a wireOpen dialog that is already open when the page loads.
         */
        focusFirstField?: boolean;
        /** The element that opens the dialog (the content slot of modal-input). Without it, only `open` opens the dialog. */
        trigger?: Snippet;
        headerActions?: Snippet;
        footer?: Snippet;
        children: Snippet;
    } = $props();

    let dialog = $state<HTMLElement>();
    let backdrop = $state<HTMLElement>();
    let backdropPressed = false;
    // Like x-show, the dialog stays in the DOM while it is closed, so the form inside keeps its values.
    let shown = $state(false);
    let releaseTrap: (() => void) | null = null;

    // x-transition of modal-input.blade.php: ease-out 200 ms in, ease-in 150 ms out. The app's @theme
    // redefines the Tailwind ease-out/ease-in classes (--ease-out, --ease-in in resources/css/app.css).
    const cssEasing = (token: string, fallback: string): string =>
        getComputedStyle(document.documentElement).getPropertyValue(token).trim() || fallback;
    const easeOut = cssEasing('--ease-out', 'cubic-bezier(0.23, 1, 0.32, 1)');
    const easeIn = cssEasing('--ease-in', 'cubic-bezier(0.4, 0, 1, 1)');

    $effect(() => {
        const isOpen = open;
        untrack(() => (isOpen ? show() : hide()));
    });

    async function show(): Promise<void> {
        shown = true;
        await tick();
        if (!open || !dialog || !backdrop) {
            return;
        }
        dialog.getAnimations().forEach((animation) => animation.cancel());
        backdrop.getAnimations().forEach((animation) => animation.cancel());
        backdrop.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 200, easing: easeOut });
        dialog.animate([{ opacity: 0, transform: 'scale(0.95)' }, { opacity: 1, transform: 'scale(1)' }], { duration: 200, easing: easeOut });
        releaseTrap ??= trap(dialog);
    }

    async function hide(): Promise<void> {
        releaseTrap?.();
        releaseTrap = null;
        if (!shown || !dialog || !backdrop) {
            return;
        }
        const animations = [
            backdrop.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 150, easing: easeIn, fill: 'forwards' }),
            dialog.animate([{ opacity: 1, transform: 'scale(1)' }, { opacity: 0, transform: 'scale(0.95)' }], { duration: 150, easing: easeIn, fill: 'forwards' }),
        ];
        await Promise.all(animations.map((animation) => animation.finished)).catch(() => {});
        if (!open) {
            shown = false;
            animations.forEach((animation) => animation.cancel());
        }
    }

    function tabbables(container: HTMLElement): HTMLElement[] {
        return [...container.querySelectorAll<HTMLElement>('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')]
            .filter((element) => element.getClientRects().length > 0);
    }

    /**
     * x-trap.inert.noscroll of modal-input.blade.php (Alpine focus plugin with focus-trap): focus the first field,
     * hide the rest of the page from assistive technology (aria-hidden on every sibling up to <body>), lock the
     * page scroll on <html>, and move the focus back into the dialog when it moves to the page. Returns the undo,
     * which also returns the focus.
     */
    function trap(container: HTMLElement): () => void {
        const previousFocus = document.activeElement as HTMLElement | null;
        if (focusFirstField) {
            container.querySelector<HTMLElement>('input, textarea, select')?.focus();
        } else {
            tabbables(container)[0]?.focus();
        }

        const undoInert: Array<() => void> = [];
        for (let element: HTMLElement = container; element.parentElement && element !== document.body; element = element.parentElement) {
            for (const sibling of element.parentElement.children) {
                if (sibling !== element) {
                    const hadAriaHidden = sibling.hasAttribute('aria-hidden');
                    sibling.setAttribute('aria-hidden', 'true');
                    undoInert.push(() => hadAriaHidden || sibling.removeAttribute('aria-hidden'));
                }
            }
        }

        const html = document.documentElement;
        const { overflow, paddingRight } = html.style;
        const scrollbarWidth = window.innerWidth - html.clientWidth;
        const scrollbarGutter = getComputedStyle(html).scrollbarGutter;
        html.style.overflow = 'hidden';
        const keepsGutter = Boolean(scrollbarGutter) && scrollbarGutter !== 'auto';
        if (!keepsGutter) {
            html.style.paddingRight = `${scrollbarWidth}px`;
        }

        // focus-trap moves a focus that lands outside the dialog to its first tabbable element. A submit button
        // that becomes disabled leaves the focus on <body>, as on the Livewire page.
        const onFocusIn = (event: FocusEvent): void => {
            if (event.target instanceof Node && !container.contains(event.target) && !isInLaterDialog(container, event.target)) {
                tabbables(container)[0]?.focus();
            }
        };
        document.addEventListener('focusin', onFocusIn, true);

        return () => {
            document.removeEventListener('focusin', onFocusIn, true);
            while (undoInert.length) {
                undoInert.pop()?.();
            }
            html.style.overflow = overflow;
            if (!keepsGutter) {
                html.style.paddingRight = paddingRight;
            }
            previousFocus?.focus?.();
        };
    }

    onDestroy(() => releaseTrap?.());

    function trapTab(event: KeyboardEvent): void {
        if (event.key !== 'Tab' || !dialog) {
            return;
        }
        const focusable = tabbables(dialog);
        const first = focusable[0];
        const last = focusable[focusable.length - 1];
        if (event.shiftKey && document.activeElement === first) {
            event.preventDefault();
            last?.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
            event.preventDefault();
            first?.focus();
        }
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class={['relative', isFullWidth ? 'h-full w-full' : 'h-auto w-auto', open && 'z-40']}>
    {#if trigger}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div onclick={() => triggerClicks && (open = true)} class={[isFullWidth && 'h-full w-full']}>
            {@render trigger()}
        </div>
    {/if}
    <div use:portal class="fixed inset-0 z-99 overflow-hidden" style:display={shown ? null : 'none'}>
        <div bind:this={backdrop} class="absolute inset-0 w-full h-full bg-black/50 backdrop-blur-[2px]"></div>
        <!-- Close only when the press also started on the backdrop: a text selection that ends outside the dialog fires its click here. -->
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="relative flex min-h-full items-start justify-center p-2 sm:items-center sm:p-4"
            onmousedown={(event) => (backdropPressed = closeOutside && event.target === event.currentTarget)}
            onclick={(event) => { if (backdropPressed && event.target === event.currentTarget) open = false; }}>
            <div bind:this={dialog} onkeydown={trapTab}
                role="dialog" aria-modal="true" aria-label={title} tabindex="-1"
                class={[
                    'application-settings-form application-settings-section relative flex max-h-[calc(100dvh-2rem)] w-full flex-col overflow-hidden',
                    isLarge ? 'lg:w-[95vw]! lg:max-w-7xl!' : 'lg:w-auto lg:min-w-2xl lg:max-w-4xl',
                    fixedHeight && 'sm:h-[40rem]',
                ]}
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header class="shrink-0 flex-wrap! sm:flex-nowrap!">
                    <div class="min-w-0 flex-1 py-0.5">
                        <h3 class="truncate">{title}</h3>
                        {#if subtitle}
                            <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">{subtitle}</p>
                        {/if}
                    </div>
                    {#if headerActions}
                        <div class="order-3 w-full sm:order-none sm:w-auto flex shrink-0 items-center gap-2">
                            {@render headerActions()}
                        </div>
                    {/if}
                    <button type="button" onclick={() => (open = false)} aria-label="Close"
                        class="order-2 sm:order-none flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                        <Reicon name="x" class="size-4" />
                    </button>
                </header>
                <div class={['application-settings-section-body min-h-0 flex-1 overflow-y-auto', headerActions && 'mt-2 sm:mt-0']}>
                    {@render children()}
                </div>
                {#if footer}
                    <footer class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-neutral-200 px-4 py-3 dark:border-white/[0.08]">
                        {@render footer()}
                    </footer>
                {/if}
            </div>
        </div>
    </div>
</div>
