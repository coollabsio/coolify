<script lang="ts">
    // A create dialog of livewire/global-search.blade.php ("New project", "New team", "New S3 storage", "New private
    // key", "New GitHub app"): opens on the window event open-create-modal-{name}, closes on Escape, a click on the
    // backdrop, the close button, or a page change (wire:navigate renders the page again).
    import { untrack, type Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { onPageChange } from './submit';
    import { xShow } from './xShow';

    let { name, title, open = $bindable(false), children }: { name: string; title: string; open?: boolean; children: Snippet } = $props();

    const uid = $props.id();
    const fade = { enter: 'ease-out duration-100', enterStart: 'opacity-0', enterEnd: 'opacity-100', leave: 'ease-in duration-100', leaveStart: 'opacity-100', leaveEnd: 'opacity-0' };
    const pop = {
        enter: 'ease-out duration-100',
        enterStart: 'opacity-0 -translate-y-2 sm:scale-95',
        enterEnd: 'opacity-100 translate-y-0 sm:scale-100',
        leave: 'ease-in duration-100',
        leaveStart: 'opacity-100 translate-y-0 sm:scale-100',
        leaveEnd: 'opacity-0 -translate-y-2 sm:scale-95',
    };

    let dialog = $state<HTMLElement>();
    // The outer x-show waits for the leave transition of its children (100 ms), as Alpine does.
    let outerShown = $state(false);
    let backdropPressed = false;
    let hideTimer: ReturnType<typeof setTimeout> | null = null;

    $effect(() => {
        const isOpen = open;
        untrack(() => {
            if (hideTimer !== null) {
                clearTimeout(hideTimer);
                hideTimer = null;
            }
            if (isOpen) {
                outerShown = true;
            } else {
                hideTimer = setTimeout(() => (outerShown = false), 100);
            }
        });
    });

    // x-trap.inert.noscroll="modalOpen", and the focus of the first field 200 ms after opening. A form that loads
    // after the dialog opens gets the focus when it arrives (retried every 100 ms for up to 3 s).
    $effect(() => {
        if (!open || !dialog) {
            return;
        }
        const target = dialog;
        const release = trapFocus(target);
        let focusTimer: ReturnType<typeof setTimeout>;
        const focusFirstInput = (tries: number) => {
            const firstInput = target.querySelector<HTMLElement>('input, textarea, select');
            if (firstInput) {
                firstInput.focus();
            } else if (tries > 0) {
                focusTimer = setTimeout(() => focusFirstInput(tries - 1), 100);
            }
        };
        focusTimer = setTimeout(() => focusFirstInput(28), 200);
        return () => {
            clearTimeout(focusTimer);
            release();
        };
    });

    $effect(() => onPageChange(() => (open = false)));

    $effect(() => {
        const onOpen = () => (open = true);
        const onKeydown = (event: KeyboardEvent) => event.key === 'Escape' && (open = false);
        window.addEventListener(`open-create-modal-${name}`, onOpen);
        window.addEventListener('keydown', onKeydown);
        return () => {
            window.removeEventListener(`open-create-modal-${name}`, onOpen);
            window.removeEventListener('keydown', onKeydown);
        };
    });
</script>

<div class="relative w-auto h-auto">
    <div use:portal class="fixed inset-0 z-99 overflow-y-auto" style:display={outerShown ? null : 'none'}>
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div use:xShow={{ shown: open, transition: fade }} onclick={() => (open = false)}
            class="absolute inset-0 w-full h-full bg-black/50 backdrop-blur-[2px]"></div>
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div onmousedown={(event) => (backdropPressed = event.target === event.currentTarget)}
            onclick={(event) => { if (event.target === event.currentTarget && backdropPressed) open = false; }}
            class="relative flex min-h-full items-start justify-center p-4 sm:items-center">
            <div bind:this={dialog} use:xShow={{ shown: open, transition: pop }} role="dialog" aria-modal="true" aria-labelledby="{uid}-title"
                class="application-settings-form application-settings-section relative max-h-[calc(100dvh-2rem)] w-full lg:w-auto lg:min-w-2xl lg:max-w-4xl"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-dropdown)">
                <header class="flex-nowrap!">
                    <h3 id="{uid}-title" class="min-w-0 flex-1 truncate">{title}</h3>
                    <button type="button" onclick={() => (open = false)}
                        class="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                        <Reicon name="x" class="size-4" />
                    </button>
                </header>
                <div class="application-settings-section-body min-h-0 flex-1 overflow-y-auto">
                    {@render children()}
                </div>
            </div>
        </div>
    </div>
</div>
