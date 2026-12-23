<script lang="ts">
    // components/top-user-menu.blade.php.
    import { tick } from 'svelte';
    import Icon from '@/components/ui/Reicon.svelte';
    import FeedbackForm from './Feedback/FeedbackForm.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import WhatsNewButton from './WhatsNew/WhatsNewButton.svelte';
    import WhatsNewModal from './WhatsNew/WhatsNewModal.svelte';
    import { clickOutside, shell, shellProps, visit } from '@/lib/shell.svelte';
    import { easeIn, easeOut, popover } from '@/lib/transitions';

    let { sidebar = false }: { sidebar?: boolean } = $props();

    let open = $state(false);
    let panelMaxHeight = $state<string | null>(null);
    let anchor = $state<{ left: number; top: number } | null>(null);
    let button: HTMLButtonElement;
    let panel = $state<HTMLElement>();
    let avatarOverride = $state<string | null>(null);
    // The modals live outside the panel, which unmounts when it closes (Blade: x-show keeps them).
    let whatsNewOpen = $state(false);
    let feedbackOpen = $state(false);

    const user = $derived(shellProps().auth.user);
    const instance = $derived(shellProps().instance);
    const userName = $derived(user?.name ?? 'Account');
    const userEmail = $derived(user?.email ?? '');
    const userInitial = $derived((user?.name || user?.email || 'A').slice(0, 1).toUpperCase());
    const avatarUrl = $derived(avatarOverride ?? user?.avatarUrl ?? null);
    const csrfToken = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';

    function fitPanel() {
        const rect = button.getBoundingClientRect();
        const space = sidebar ? rect.top : window.innerHeight - rect.bottom;
        panelMaxHeight = Math.max(space - 12, 160) + 'px';
    }

    // In the sidebar the panel is fixed above the button (Blade: x-anchor.top-start.fixed.offset.4),
    // so the scrolling sidebar does not clip it.
    async function placePanel() {
        if (!sidebar) {
            return;
        }
        await tick();
        if (!panel) {
            return;
        }
        const rect = button.getBoundingClientRect();
        // Floating UI (x-anchor) measures the CSS height: fractional, and without the scale of the enter transition.
        const height = parseFloat(getComputedStyle(panel).height);
        anchor = { left: Math.max(rect.left, 5), top: rect.top - 4 - height };
    }

    function openPanel() {
        fitPanel();
        open = true;
        placePanel();
    }

    function closePanel() {
        open = false;
    }

    $effect(() => {
        const onAvatarUpdated = (event: Event) => (avatarOverride = (event as CustomEvent<{ url: string | null }>).detail?.url ?? null);
        window.addEventListener('avatar-updated', onAvatarUpdated);
        return () => {
            window.removeEventListener('avatar-updated', onAvatarUpdated);
        };
    });
</script>

<svelte:window
    onkeydown={(event) => event.key === 'Escape' && closePanel()}
    onresize={() => {
        if (open) {
            fitPanel();
            placePanel();
        }
    }} />

<div class={['relative', sidebar && 'min-w-0 flex-1']} use:clickOutside={closePanel}>
    <button type="button" bind:this={button} onclick={() => (open ? closePanel() : openPanel())}
        title={userName} aria-label="Account menu for {userName}"
        class={['button rounded-lg px-2 normal-case', sidebar && 'min-w-0', sidebar && (shell.collapsed ? 'w-8 px-0' : 'w-full')]}>
        {#if avatarUrl}
            <img src={avatarUrl} alt={userName} class="size-5 shrink-0 rounded-full object-cover" />
        {:else}
            <span class="flex size-5 shrink-0 items-center justify-center rounded-full bg-neutral-200 text-[11px] font-semibold text-neutral-700 dark:bg-white/[0.1] dark:text-fg">
                {userInitial}
            </span>
        {/if}
        {#if sidebar}
            <span class={['min-w-0 flex-1 truncate text-left text-xs font-medium', shell.collapsed && 'hidden']}>{userName}</span>
        {/if}
        <svg class={['size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint transition-transform', open && 'rotate-180', sidebar && shell.collapsed && 'hidden']}
            viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <path d="M6 9l6 6 6-6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
    </button>

    {#if open}
        <div bind:this={panel}
            in:popover={{ duration: 150, easing: easeOut }} out:popover={{ duration: 100, easing: easeIn }}
            style:max-height={panelMaxHeight}
            style:position={sidebar ? 'fixed' : undefined}
            style:left={sidebar && anchor ? `${anchor.left}px` : undefined}
            style:top={sidebar && anchor ? `${anchor.top}px` : undefined}
            style:visibility={sidebar && !anchor ? 'hidden' : undefined}
            class={[
                'top-user-menu-panel listbox-panel z-[90]! w-52! min-w-0! overflow-y-auto!',
                sidebar ? 'top-user-menu-panel-sidebar origin-bottom-left' : 'right-0! left-auto! origin-top-right',
            ]}>
            <div class="min-w-0 px-2 py-1.5">
                <div class="truncate text-[13px] font-semibold text-black dark:text-fg">{userName}</div>
                <div class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{userEmail}</div>
            </div>
            <div class="my-1 h-px bg-neutral-200 dark:bg-white/[0.07]"></div>

            <a href="/profile" use:visit class="listbox-option">
                <span class="flex items-center gap-2">
                    <Icon name="profile" class="size-4 opacity-80" />
                    Profile
                </span>
            </a>
            <a href="/profile/appearance" use:visit class="listbox-option">
                <span class="flex items-center gap-2">
                    <Icon name="paintbrush" class="size-4 opacity-80" />
                    Appearance
                </span>
            </a>

            <div class="my-1 h-px bg-neutral-200 dark:bg-white/[0.07]"></div>

            <WhatsNewButton onopen={() => (whatsNewOpen = true)} />
            <a href="https://coolify.io/docs" target="_blank" rel="noopener noreferrer" class="listbox-option">
                <span class="flex items-center gap-2">
                    <Icon name="documentation" class="size-4 opacity-80" />
                    Documentation
                </span>
            </a>
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div class="listbox-option cursor-pointer" onclick={() => { closePanel(); feedbackOpen = true; }}>
                <span class="flex items-center gap-2">
                    <Icon name="feedback" class="size-4 opacity-80" />
                    Feedback
                </span>
            </div>
            {#if instance.isSubscribed || !instance.isCloud}
                <a href="https://coolify.io/sponsorships" target="_blank" rel="noopener noreferrer" class="listbox-option">
                    <span class="flex items-center gap-2">
                        <Icon name="sponsor" class="size-4 text-pink-500" />
                        Sponsor us
                    </span>
                </a>
            {/if}

            <div class="my-1 h-px bg-neutral-200 dark:bg-white/[0.07]"></div>

            <form action="/logout" method="POST">
                <input type="hidden" name="_token" value={csrfToken} />
                <button type="submit" class="listbox-option w-full text-left text-error dark:text-error">
                    <span class="flex items-center gap-2">
                        <Icon name="logout" class="size-4 opacity-90" />
                        Log out
                    </span>
                </button>
            </form>
        </div>
    {/if}

    <WhatsNewModal bind:open={whatsNewOpen} />
    <Modal bind:open={feedbackOpen} title="How can we help?">
        <FeedbackForm />
    </Modal>
</div>
