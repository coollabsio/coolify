<script lang="ts">
    // The persistent page shell of every Svelte page: the Svelte version of layouts/app.blade.php (same DOM,
    // classes, and states). A page can set `fullBleed` with setLayoutProps({ fullBleed: true }) (canvases).
    // Pages portal into the slots below: #page-toolbar-slot, #resource-action-hud-slot, #server-topbar-context,
    // #configuration-warning-hud-slot, #server-timing-hud-slot, #main-nav-context-{depth}, #main-nav-active-children,
    // and the mobile ones (#resource-star-slot-mobile, #configuration-warning-hud-slot-mobile, #server-timing-hud-slot-mobile).
    import { page, router } from '@inertiajs/svelte';
    import { onMount, tick, type Snippet } from 'svelte';
    import LayoutPopups from '@/components/shell/LayoutPopups/LayoutPopups.svelte';
    import AlphaIndicator from '@/components/shell/AlphaIndicator.svelte';
    import DeploymentsIndicator from '@/components/shell/DeploymentsIndicator/DeploymentsIndicator.svelte';
    import GlobalSearch from '@/components/shell/GlobalSearch/GlobalSearch.svelte';
    import MobileSheet from '@/components/shell/MobileSheet.svelte';
    import NavMenu from '@/components/shell/NavMenu.svelte';
    import SwitchTeam from '@/components/shell/SwitchTeam.svelte';
    import TopBreadcrumb from '@/components/shell/TopBreadcrumb.svelte';
    import UpgradeButton from '@/components/shell/Upgrade/UpgradeButton.svelte';
    import UserMenu from '@/components/shell/UserMenu.svelte';
    import Version from '@/components/shell/Version.svelte';
    import { shell, shellProps, visit } from '@/lib/shell.svelte';

    let { children, fullBleed = false }: { children: Snippet; fullBleed?: boolean } = $props();

    const instance = $derived(shellProps().instance);
    const signedIn = $derived(shellProps().auth.user !== null);
    // Null unless the user is an instance admin of a self-hosted instance.
    const upgrade = $derived(shellProps().upgrade);
    // DeploymentsIndicator::mount(): request()->route('application_uuid') (only the application routes have it).
    const currentApplicationUuid = $derived(page.url.match(/\/environment\/[^/?#]+\/application\/([^/?#]+)/)?.[1] ?? null);

    let header = $state<HTMLElement>();
    let resourceActions = $state<HTMLElement>();
    let resourceActionsOpen = $state(false);

    onMount(() => {
        tick().then(() => requestAnimationFrame(() => (shell.sidebarReady = true)));

        if (!window.__coolifyMarkScrolled) {
            window.__coolifyMarkScrolled = () => {
                document.documentElement.classList.toggle('is-scrolled', window.scrollY > 2);
            };
            window.addEventListener('scroll', window.__coolifyMarkScrolled, { passive: true });
        }
        window.__coolifyMarkScrolled();

        // components/navbar.blade.php: follow the OS theme while the saved theme is "system".
        const colorScheme = window.matchMedia('(prefers-color-scheme: dark)');
        const onColorSchemeChange = () => {
            if (localStorage.getItem('theme') === 'system') {
                window.applyStoredTheme?.();
            }
        };
        colorScheme.addEventListener('change', onColorSchemeChange);
        window.applyStoredTheme?.();

        // Blade closes the drawer on livewire:navigated; here every Inertia visit does.
        const stopNavigate = router.on('navigate', () => {
            shell.open = false;
            requestAnimationFrame(() => window.__coolifyMarkScrolled?.());
        });

        return () => {
            colorScheme.removeEventListener('change', onColorSchemeChange);
            stopNavigate();
        };
    });

    // Floating style: the resource actions are a separate panel at the top right. Publish its width so
    // the top bar panel stops before it.
    $effect(() => {
        if (!header || !resourceActions) {
            return;
        }
        const target = header;
        const observer = new ResizeObserver(([entry]) => target.style.setProperty('--resource-actions-w', entry.borderBoxSize[0].inlineSize + 'px'));
        observer.observe(resourceActions);
        return () => observer.disconnect();
    });

    $effect(() => {
        const onResourceActionsToggled = (event: Event) => (resourceActionsOpen = Boolean((event as CustomEvent<{ open?: boolean }>).detail?.open));
        const onPageWidthChanged = (event: Event) => (shell.pageWidth = String((event as CustomEvent<string>).detail));
        const onOpenGlobalSearch = () => (shell.open = false);
        window.addEventListener('resource-actions-toggled', onResourceActionsToggled);
        window.addEventListener('page-width-changed', onPageWidthChanged);
        window.addEventListener('open-global-search', onOpenGlobalSearch);
        return () => {
            window.removeEventListener('resource-actions-toggled', onResourceActionsToggled);
            window.removeEventListener('page-width-changed', onPageWidthChanged);
            window.removeEventListener('open-global-search', onOpenGlobalSearch);
        };
    });
</script>

{#if signedIn}
    <!-- livewire:layout-popups of layouts/app.blade.php: the banners and reminders above the shell. -->
    <LayoutPopups />
    <!-- livewire:global-search: the command palette (Cmd/Ctrl+K, open-global-search) and its create dialogs. -->
    <GlobalSearch />
    <div style:--sidebar-w={shell.collapsed ? 'var(--sidebar-collapsed-w)' : '14rem'}
        class={['app-shell dark:text-inherit text-black', fullBleed && 'app-shell-canvas flex h-dvh flex-col']}>
        <!-- ============ DESKTOP TOP BAR ============ -->
        <header bind:this={header}
            class={['app-topbar hidden lg:flex fixed top-0 inset-x-0 z-50 h-12 items-center bg-white/95 dark:bg-panel/95 backdrop-blur', resourceActionsOpen && 'z-[1000]']}>
            <!-- Brand (width tracks sidebar) -->
            <div class={[
                'app-topbar-brand flex items-center gap-2 h-full shrink-0 border-r border-black/[0.06] bg-neutral-50 dark:border-white/[0.04] dark:bg-app transition-[width] duration-200',
                shell.collapsed ? 'w-(--sidebar-collapsed-w) justify-center px-0 border-b' : 'w-56 px-4',
            ]}>
                <div class="flex items-baseline gap-1.5 min-w-0">
                    <a href="/" use:visit title="Coolify" class="flex shrink-0 items-center hover:opacity-80 transition-opacity">
                        {#if shell.collapsed}
                            <img src="/coolify-logo.svg" alt="Coolify" class="size-5" />
                        {:else}
                            <span class="text-[15px] font-semibold tracking-tight text-black dark:text-white">Coolify</span>
                        {/if}
                    </a>
                    {#if !shell.collapsed}
                        <Version title="v{instance.version}"
                            class="min-w-0 truncate !text-[10.5px] font-medium text-neutral-400 dark:text-fg-faint !opacity-100 hover:!opacity-100 dark:hover:text-fg hover:text-black" />
                        <AlphaIndicator />
                    {/if}
                </div>
                {#if upgrade}
                    <div style:display={shell.collapsed ? 'none' : undefined} class="ml-auto shrink-0">
                        <UpgradeButton {upgrade} />
                    </div>
                {/if}
            </div>
            <!-- Collapse toggle + team switcher -->
            <div class="flex h-full items-center gap-0.5 min-w-0 flex-1 border-b border-black/[0.06] pl-3 pr-4 dark:border-white/[0.04]">
                <div class="relative flex min-w-0 flex-1 items-center">
                    <TopBreadcrumb />
                    <div id="server-topbar-context" class="min-w-0"></div>
                    <!-- Dev Server-Timing HUD docks here, after the breadcrumb (local only; empty in production) -->
                    <div id="server-timing-hud-slot" data-server-timing-hud-slot class="ml-2 hidden shrink-0 items-center"></div>
                </div>
                <!-- Page toolbars (the canvases) dock here on desktop. -->
                <div id="page-toolbar-slot" class="flex shrink-0 items-center empty:hidden"></div>
                <div id="configuration-warning-hud-slot" class="relative flex shrink-0 items-center gap-1"></div>
                <DeploymentsIndicator variant="topbar" {currentApplicationUuid} />
                <!-- Resource actions dock here on desktop. -->
                <div id="resource-action-hud-slot" bind:this={resourceActions} class="hidden shrink-0 items-center xl:flex"></div>
            </div>
        </header>

        <!-- ============ MOBILE SLIDE-OVER SIDEBAR (shadcn-style sheet) ============ -->
        <MobileSheet />

        <!-- ============ DESKTOP SIDEBAR (below top bar) ============ -->
        <div class={[
            'app-sidebar hidden lg:fixed lg:top-12 lg:bottom-0 lg:left-0 lg:z-40 lg:flex lg:flex-col min-w-0',
            shell.collapsed ? 'lg:w-(--sidebar-collapsed-w)' : 'lg:w-56',
            shell.sidebarReady && 'transition-[width] duration-200',
        ]}>
            <div class="flex min-h-0 grow min-w-0 flex-col overflow-visible">
                <NavMenu desktop />
            </div>
        </div>

        <!-- ============ MOBILE TOP BAR ============ -->
        <div class="sticky top-0 z-40 flex items-center justify-between px-4 py-3 gap-x-4 sm:px-6 lg:hidden bg-white/95 dark:bg-panel/95 backdrop-blur-sm border-b border-neutral-200/60 dark:border-white/[0.06]">
            <div class="flex min-w-0 flex-1 items-center gap-2.5">
                <a href="/" use:visit
                    class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 transition-opacity hover:opacity-80 dark:bg-white/[0.06]">
                    <img src="/coolify-logo.svg" alt="Coolify" class="w-[18px] h-[18px]" />
                </a>
                <div class="min-w-0">
                    <SwitchTeam />
                </div>
            </div>
            <div class="flex shrink-0 items-center gap-1">
                <!-- Dev Server-Timing HUD docks here on <lg (desktop uses #server-timing-hud-slot) -->
                <div id="server-timing-hud-slot-mobile" data-server-timing-hud-slot class="hidden shrink-0 items-center"></div>
                <div id="configuration-warning-hud-slot-mobile" class="relative shrink-0"></div>
                <!-- Resource and server pages put their star button here. -->
                <div id="resource-star-slot-mobile" class="flex shrink-0 items-center empty:hidden"></div>
                <DeploymentsIndicator variant="mobile" {currentApplicationUuid} />
                {#if upgrade}
                    <UpgradeButton {upgrade} />
                {/if}
                <UserMenu />
                <button type="button" onclick={() => (shell.open = !shell.open)}
                    class="-mr-1 flex size-9 items-center justify-center rounded-md text-neutral-500 transition-transform duration-100 ease-out hover:bg-neutral-100 hover:text-black active:scale-90 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <span class="sr-only">Open sidebar</span>
                    <svg class="size-5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                        <rect x="3" y="5" width="18" height="14" rx="4" stroke="currentColor" stroke-width="1.6" />
                        <path d="M16 9v6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
                    </svg>
                </button>
            </div>
        </div>

        <!-- ============ MAIN ============ -->
        {#if fullBleed}
            <!-- Full-bleed pages (canvases) fill the space between the top bar and the sidebar. -->
            <main class={[
                'app-main app-main-full relative min-h-0 flex-1 bg-neutral-50 dark:bg-app lg:pt-12',
                shell.collapsed ? 'lg:ml-(--sidebar-collapsed-w)' : 'lg:ml-56',
                shell.sidebarReady && 'transition-[margin] duration-200',
            ]}>
                <div class="relative h-full">
                    {@render children()}
                </div>
            </main>
        {:else}
            <main class={[
                'app-main min-h-screen bg-neutral-50 dark:bg-app px-5 py-6 sm:px-8 lg:px-10 lg:pt-[calc(3rem+1.75rem)] lg:pb-10',
                shell.collapsed ? 'lg:ml-(--sidebar-collapsed-w)' : 'lg:ml-56',
                shell.sidebarReady && 'transition-[margin] duration-200',
                shell.pageWidth !== 'centered' && 'app-main-wide',
            ]}>
                <div class={['w-full', shell.pageWidth === 'centered' ? 'mx-auto max-w-[1400px]' : 'max-w-none']}>
                    {@render children()}
                </div>
            </main>
        {/if}
    </div>
{:else}
    {@render children()}
{/if}
