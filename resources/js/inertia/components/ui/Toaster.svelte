<script lang="ts">
    // components/toast.blade.php: the toasts of window.toast (lib/toaster.svelte.ts), at the end of <body>.
    import type { TransitionConfig } from 'svelte/transition';
    import { easeIn, easeOut } from '@/lib/transitions';
    import { copyToast, pauseToast, removeToast, sanitize, scheduleToast, toaster } from '@/lib/toaster.svelte';
    import Reicon from './Reicon.svelte';

    const positions = {
        'top-right': 'right-4 top-4 flex-col',
        'top-left': 'left-4 top-4 flex-col',
        'top-center': 'left-1/2 top-4 -translate-x-1/2 flex-col',
        'bottom-right': 'right-4 bottom-4 flex-col-reverse',
        'bottom-left': 'left-4 bottom-4 flex-col-reverse',
        'bottom-center': 'left-1/2 bottom-4 -translate-x-1/2 flex-col-reverse',
    };

    const iconColors = {
        success: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-400',
        info: 'bg-coollabs/10 text-coollabs dark:bg-brand/15 dark:text-brand-light',
        warning: 'bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning',
        danger: 'bg-red-100 text-red-700 dark:bg-red-500/10 dark:text-red-400',
        default: 'bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim',
    };

    const icons = { success: 'check-circle', info: 'info-circle', default: 'info-circle', warning: 'alert-triangle', danger: 'alert-circle' };

    /** x-transition: enter translate-y-2 opacity-0 (200ms ease-out), leave to translate-y-1 opacity-0 (150ms ease-in). */
    function enter(_node: Element): TransitionConfig {
        return { duration: 200, easing: easeOut, css: (t) => `translate: 0 ${(1 - t) * 0.5}rem; opacity: ${t}` };
    }

    function leave(_node: Element): TransitionConfig {
        return { duration: 150, easing: easeIn, css: (t) => `translate: 0 ${(1 - t) * 0.25}rem; opacity: ${t}` };
    }

    /** x-trap.inert of an open modal sets aria-hidden on every child of body, this list too. Remove it, so that
     *  screen readers still announce the toasts that a modal action shows. The focus trap stays. */
    function keepAnnounced(node: HTMLElement): { destroy(): void } {
        const observer = new MutationObserver(() => node.hasAttribute('aria-hidden') && node.removeAttribute('aria-hidden'));
        observer.observe(node, { attributes: true, attributeFilter: ['aria-hidden'] });
        return { destroy: () => observer.disconnect() };
    }
</script>

<ul use:keepAnnounced role="region" aria-label="Notifications"
    class={['fixed z-9999 flex w-[calc(100%-2rem)] gap-2.5 sm:max-w-[26rem]', positions[toaster.position]]}>
    {#each toaster.toasts as toast (toast.id)}
        {#if toast.visible}
            <li role={toast.type === 'danger' ? 'alert' : 'status'} aria-atomic="true" in:enter out:leave
                onmouseenter={() => pauseToast(toast)} onmouseleave={() => scheduleToast(toast)}
                class={['surface-popover toast-card relative flex w-full items-start rounded-lg group', toast.html ? 'p-0' : 'p-3.5 pr-20']}>
                {#if !toast.html}
                    <div class="flex min-w-0 items-start gap-3">
                        <div class={['toast-icon flex size-8 shrink-0 items-center justify-center rounded-lg', iconColors[toast.type]]}>
                            {#if icons[toast.type]}
                                <Reicon name={icons[toast.type]} class="size-4" />
                            {/if}
                        </div>

                        <div class="min-w-0 flex-1 pt-0.5">
                            <p class="text-sm font-semibold leading-5 text-neutral-950 dark:text-fg">{toast.message}</p>
                            {#if toast.description}
                                <div class="mt-0.5 w-full whitespace-pre-wrap break-words text-xs leading-5 text-neutral-600 dark:text-fg-dim">{@html sanitize(toast.description)}</div>
                            {/if}
                        </div>
                    </div>
                {:else}
                    <div class="w-full">{@html sanitize(toast.html)}</div>
                {/if}

                {#if toast.description && !toast.html}
                    <button type="button" onclick={() => copyToast(toast)} title={toast.copied ? 'Copied' : 'Copy details'}
                        class={['absolute right-10 top-2.5 flex size-7 items-center justify-center rounded-md text-neutral-400 opacity-0 transition-colors hover:bg-black/5 hover:text-neutral-700 group-hover:opacity-100 dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg',
                            toast.copied && 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-400']}>
                        {#if toast.copied}
                            <Reicon name="check" class="size-3.5" />
                        {:else}
                            <svg class="size-3.5" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.7" stroke="currentColor">
                                <path stroke-linecap="round" stroke-linejoin="round"
                                    d="M8.25 7.5V6a2.25 2.25 0 012.25-2.25h7.5A2.25 2.25 0 0120.25 6v7.5A2.25 2.25 0 0118 15.75h-1.5m-8.25-8.25H6A2.25 2.25 0 003.75 9.75v7.5A2.25 2.25 0 006 19.5h7.5a2.25 2.25 0 002.25-2.25V15m-7.5-7.5h5.25A2.25 2.25 0 0115.75 9.75V15" />
                            </svg>
                        {/if}
                    </button>
                {/if}

                <button type="button" onclick={() => removeToast(toast.id)} aria-label="Dismiss"
                    class="absolute right-2.5 top-2.5 flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-black/5 hover:text-neutral-700 dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" class="size-3.5" />
                </button>
            </li>
        {/if}
    {/each}
</ul>
