<script lang="ts">
    // components/navbar.blade.php: the main menu of the desktop sidebar (desktop) and of the mobile drawer.
    // The items come from App\Support\Navigation (the `nav` prop).
    import { page } from '@inertiajs/svelte';
    import { tick, untrack } from 'svelte';
    import AttentionMark from '@/components/ui/AttentionMark.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import Icon from '@/components/ui/Reicon.svelte';
    import UserMenu from './UserMenu.svelte';
    import NavbarDeleteTeam from '@/components/subscription/NavbarDeleteTeam.svelte';
    import { shell, shellProps, toggleSidebar, visit, type NavItem } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import { currentPageSearchItems } from '../../../page-globals.js';

    let { desktop = false }: { desktop?: boolean } = $props();

    const nav = $derived(shellProps().nav);
    const navContext = $derived([...(shellProps().navContext ?? [])].sort((a, b) => a.depth - b.depth));
    const navContextName = $derived(navContext.map((level) => level.name).filter(Boolean).at(-1) ?? 'Resource menu');
    const submenus = $derived((nav?.sections ?? []).flatMap((section) => section.items).filter((item) => item.children));

    let root: HTMLElement;
    let tooltip = $state({ text: '', x: 0, y: 0, show: false });
    // Label of the open submenu ('' = main menu). Back opens the main menu.
    let submenu = $state('');
    // Depth of the open resource menu (-1 = main menu or submenu). Back opens the menu one depth lower.
    let navLevel = $state(-1);
    // Direction of the last menu swap ('forward' or 'back'); it selects the enter animation of every menu.
    let navSwap = $state('');
    let hasPageSearch = $state(false);

    // macOS/iOS use ⌘; Windows/Linux use Ctrl+
    const modKeyLabel = (() => {
        const platform = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform || navigator.platform || '';
        const ua = navigator.userAgent || '';
        return /Mac|iPhone|iPad|iPod/i.test(platform) || /Mac OS X|Macintosh/i.test(ua) ? '⌘' : 'Ctrl+';
    })();

    const collapsedItem = $derived(shell.collapsed && 'lg:justify-center lg:px-0');
    const collapsedHidden = $derived(shell.collapsed && 'lg:hidden');
    const collapsedSection = $derived(
        shell.collapsed && 'lg:mx-2.5 lg:my-2 lg:h-0 lg:overflow-hidden lg:border-t lg:border-neutral-200 lg:p-0 lg:text-transparent dark:lg:border-white/10',
    );
    const swapClass = $derived(navSwap && 'nav-swap-' + navSwap);

    function previousDepth(depth: number): number {
        return navContext.filter((level) => level.depth < depth).at(-1)?.depth ?? -1;
    }

    // Shows the menu of the current page: its deepest resource menu, or the submenu that holds it.
    function showCurrentPageMenu() {
        submenu = nav?.activeSubmenu ?? '';
        navLevel = navContext.at(-1)?.depth ?? -1;
    }

    // The page that the menu belongs to. A string, because Inertia makes new `nav` and `navContext` objects on each
    // partial reload (a poll), and that must not close the menu that the user opened. A page changes its own query
    // string (a tab, a filter), so the query is not a part of it.
    const currentPageMenu = $derived(JSON.stringify([page.url.split(/[?#]/)[0], nav?.activeSubmenu, navContext.map((level) => level.depth)]));

    // Every visit to another page opens the menu of that page.
    $effect(() => {
        void currentPageMenu;
        untrack(() => {
            showCurrentPageMenu();
            if (desktop) {
                // The open resource menu depth is kept across page loads: a page that opens a deeper menu
                // plays the forward swap, and a page that opens a lower one plays the back swap.
                const previousLevel = sessionStorage.getItem('navLevel');
                navSwap = '';
                if (previousLevel !== null && window.matchMedia('(min-width: 64rem)').matches) {
                    const levelChange = navLevel - Number(previousLevel);
                    navSwap = levelChange > 0 ? 'forward' : levelChange < 0 ? 'back' : '';
                }
            }
        });
    });

    $effect(() => {
        void page.url;
        void nav;
        tick().then(() => (hasPageSearch = currentPageSearchItems().length > 0));
    });

    $effect(() => {
        if (desktop) {
            sessionStorage.setItem('navLevel', String(navLevel));
        }
    });

    // The resource menus portal into the desktop sidebar. The mobile drawer moves them into its own
    // slots when it opens, and gives them back when the desktop sidebar shows.
    function moveResourceMenus(toDrawer: boolean) {
        root.querySelectorAll<HTMLElement>('[data-mobile-nav-context]').forEach((drawerSlot) => {
            const desktopSlot = document.getElementById('main-nav-context-' + drawerSlot.dataset.mobileNavContext);
            if (desktopSlot) {
                if (toDrawer) {
                    drawerSlot.append(...desktopSlot.childNodes);
                } else {
                    desktopSlot.append(...drawerSlot.childNodes);
                }
            }
        });
    }

    $effect(() => {
        if (desktop) {
            return;
        }
        const desktopQuery = window.matchMedia('(min-width: 64rem)');
        const onDesktopChange = (event: MediaQueryListEvent) => event.matches && moveResourceMenus(false);
        desktopQuery.addEventListener('change', onDesktopChange);
        return () => {
            desktopQuery.removeEventListener('change', onDesktopChange);
            // The drawer menu unmounts when the drawer closes: give the resource menus back first.
            moveResourceMenus(false);
        };
    });

    // A closed drawer forgets where Back went: it opens again on the menu of the current page.
    $effect(() => {
        if (desktop) {
            return;
        }
        const isOpen = shell.open;
        untrack(() => {
            if (isOpen) {
                tick().then(() => moveResourceMenus(true));
            } else {
                navSwap = '';
                showCurrentPageMenu();
            }
        });
    });

    function onMouseOver(event: MouseEvent) {
        if (!shell.collapsed) {
            return;
        }
        const el = (event.target as Element).closest<HTMLElement>('.menu-item, .menu-subitem');
        if (!el) {
            tooltip.show = false;
            return;
        }
        const text = el.getAttribute('title') || el.getAttribute('aria-label') || el.querySelector('.menu-item-label')?.textContent?.trim() || '';
        if (!text) {
            return;
        }
        const rect = el.getBoundingClientRect();
        tooltip = { text, x: rect.right + 8, y: rect.top + rect.height / 2, show: true };
    }

    function openSubmenu(item: NavItem) {
        submenu = item.label;
        navSwap = 'forward';
    }
</script>

{#snippet backIcon(rotate: string)}
    <span class="menu-back-icon flex shrink-0 items-center justify-center">
        <Icon name="chevron-down" class="size-3 {rotate} text-coollabs dark:text-fg-dim" />
    </span>
{/snippet}

<!-- svelte-ignore a11y_mouse_events_have_key_events -->
<nav bind:this={root}
    class={[
        'sidebar-nav flex min-h-0 flex-col flex-1 border-r border-black/[0.06] dark:border-white/[0.04] pt-2',
        desktop ? 'bg-neutral-50 dark:bg-app' : 'bg-white dark:bg-panel',
        shell.collapsed ? 'px-2 lg:px-3 sidebar-collapsed' : 'px-2 lg:px-3',
    ]}
    onmouseover={onMouseOver} onmouseleave={() => (tooltip.show = false)}>
    {#if nav?.showWorkspace}
        <div class={['px-1 pb-3', shell.collapsed && 'lg:px-0']}>
            <button type="button" onclick={() => window.dispatchEvent(new CustomEvent('open-global-search'))}
                title={hasPageSearch
                    ? 'Search this page and everything (Press / or ' + modKeyLabel + 'K, then Tab to switch)'
                    : 'Search (Press / or ' + modKeyLabel + 'K)'}
                class="menu-item menu-search justify-between !rounded-lg !bg-neutral-100 dark:!bg-white/[0.04] hover:!bg-neutral-200 dark:hover:!bg-white/[0.07] !text-fg-faint">
                <span class="flex items-center gap-2.5 min-w-0">
                    <Icon name="search" class="menu-item-icon" />
                    <span class={['menu-item-label truncate', collapsedHidden]}>Search</span>
                </span>
                <kbd class={['px-1.5 py-0.5 text-[11px] font-medium text-fg-faint bg-neutral-200 dark:bg-white/[0.06] rounded-lg border border-transparent dark:border-white/5', collapsedHidden]}>{modKeyLabel + 'K'}</kbd>
            </button>
        </div>
    {/if}

    <ul role="list" class="sidebar-menu -mx-1 flex min-h-0 flex-1 flex-col gap-y-0.5 overflow-y-auto px-1 pb-2">
        {#if nav?.showWorkspace}
            <!-- On a resource page the deepest resource menu replaces the main menu. Back shows the
                 menu one depth lower, and then the main menu (or its submenu), without leaving the page. -->
            {#each navContext as level (level.depth)}
                <li style:display={navLevel === level.depth ? undefined : 'none'} data-nav-level={level.depth} class="contents">
                    <ul role="list" class={['flex flex-col gap-y-0.5', swapClass]}>
                        <li class="mb-1">
                            <button type="button" onclick={() => { navLevel = previousDepth(level.depth); navSwap = 'back'; }}
                                title={level.backTitle} aria-label={level.backTitle}
                                class={['menu-item menu-back bg-transparent! hover:bg-neutral-100! dark:hover:bg-white/[0.06]!', collapsedItem]}>
                                {@render backIcon('rotate-90')}
                                <span class={['flex-1 truncate pr-6 text-center font-medium text-black dark:text-fg', collapsedHidden]}>{level.label}</span>
                            </button>
                        </li>
                        {#if desktop}
                            <li id="main-nav-context-{level.depth}" class="nav-context min-w-0"></li>
                        {:else}
                            <li data-mobile-nav-context={level.depth} class="nav-context min-w-0"></li>
                        {/if}
                    </ul>
                </li>
            {/each}
            <!-- Submenus: a parent entry opens its submenu in place, and the user picks a page (the mobile
                 drawer stays open until then). Back shows the main menu without leaving the page. -->
            {#each submenus as submenuItem (submenuItem.label)}
                <li style:display={navLevel === -1 && submenu === submenuItem.label ? undefined : 'none'}
                    data-active-submenu={submenuItem.active ? submenuItem.label : undefined} class="contents">
                    <ul role="list" class={['flex flex-col gap-y-0.5', swapClass]}>
                        <li class="mb-1">
                            <button type="button" onclick={() => { submenu = ''; navSwap = 'back'; }} title="Back to the main menu" aria-label="Back to the main menu"
                                class={['menu-item menu-back bg-transparent! hover:bg-neutral-100! dark:hover:bg-white/[0.06]!', collapsedItem]}>
                                {@render backIcon('rotate-90')}
                                <span class={['flex-1 truncate pr-6 text-center font-medium text-black dark:text-fg', collapsedHidden]}>{submenuItem.label}</span>
                            </button>
                        </li>
                        {#each submenuItem.children ?? [] as child (child.href)}
                            {#if child.sectionStart}
                                <li class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></li>
                            {/if}
                            <li>
                                <a title={child.label} href={child.href} use:visit
                                    aria-current={child.active ? 'page' : undefined}
                                    class={['menu-item', child.active && 'menu-item-active', collapsedItem]}>
                                    {#if child.brandIconUrl}
                                        <!-- The mask is on an inner span, so the outer span keeps the icon tile. -->
                                        <span class="menu-item-icon">
                                            <span class="block size-full bg-current"
                                                style="mask: url('{child.brandIconUrl}') center / contain no-repeat; -webkit-mask: url('{child.brandIconUrl}') center / contain no-repeat;"></span>
                                        </span>
                                    {:else}
                                        <Icon name={child.icon ?? ''} class="menu-item-icon" />
                                    {/if}
                                    <span class={['menu-item-label', collapsedHidden]}>{child.label}</span>
                                    {#if child.warning}
                                        <AttentionMark class={[collapsedHidden]} />
                                    {:else if child.experimental}
                                        <ExperimentalIcon class={['ml-auto shrink-0', collapsedHidden]} />
                                    {/if}
                                </a>
                            </li>
                            {#if child.active && desktop}
                                <!-- A page can portal its own sub-items here (e.g. the OAuth providers). -->
                                <li id="main-nav-active-children" class={['empty:hidden ml-5 border-l border-neutral-200 pl-2 dark:border-white/[0.08]', collapsedHidden]}></li>
                            {/if}
                        {/each}
                    </ul>
                </li>
            {/each}
            <li style:display={navLevel === -1 && !submenu ? undefined : 'none'} class="contents">
                <ul role="list" class={['flex flex-col gap-y-0.5', swapClass]}>
                    {#if navContext.length > 0}
                        <!-- On a resource page the main menu opens the deepest resource menu again. -->
                        <li class="mb-1">
                            <button type="button" onclick={() => { navLevel = navContext.at(-1)?.depth ?? -1; navSwap = 'forward'; }}
                                title="Back to the {navContextName} menu" aria-label="Back to the {navContextName} menu"
                                class={['menu-item menu-back bg-transparent! hover:bg-neutral-100! dark:hover:bg-white/[0.06]!', collapsedItem]}>
                                <span class={['flex-1 truncate pl-6 text-center font-medium text-black dark:text-fg', collapsedHidden]}>{navContextName}</span>
                                {@render backIcon('-rotate-90')}
                            </button>
                        </li>
                    {/if}
                    {#each nav.sections as section, sectionIndex (section.label)}
                        <!-- The first section needs no title. -->
                        {#if sectionIndex > 0}
                            <li class={['nav-section mt-3', collapsedSection]} aria-hidden="true">{section.label}</li>
                        {/if}
                        {#each section.items as item (item.label)}
                            <li>
                                {#if item.children}
                                    <!-- A parent entry is a button, not a link. -->
                                    <button type="button" title={item.label} onclick={() => openSubmenu(item)}
                                        class={['menu-item w-full', item.active && 'menu-item-active', collapsedItem]}>
                                        <Icon name={item.icon ?? ''} class="menu-item-icon" />
                                        <span class={['menu-item-label flex-1 text-left', collapsedHidden]}>{item.label}</span>
                                        {#if item.warning}
                                            <AttentionMark class={[collapsedHidden]} />
                                        {/if}
                                        <Icon name="chevron-down" class={['nav-chevron size-3 -rotate-90 text-coollabs dark:text-fg-faint', collapsedHidden]} />
                                    </button>
                                {:else}
                                    <a title={item.label} href={item.href} use:visit
                                        class={['menu-item', item.active && 'menu-item-active', collapsedItem]}>
                                        <Icon name={item.icon ?? ''} class="menu-item-icon" />
                                        <span class={['menu-item-label flex-1', collapsedHidden]}>{item.label}</span>
                                        {#if item.experimental}
                                            <ExperimentalIcon class={['shrink-0', collapsedHidden]} />
                                        {/if}
                                    </a>
                                {/if}
                            </li>
                        {/each}
                    {/each}
                </ul>
            </li>
            <li class="flex-1" aria-hidden="true"></li>
        {/if}
        {#if nav?.admin}
            <!-- Part of the main menu: hidden while a submenu or a resource menu shows. -->
            <li style:display={navLevel === -1 && !submenu ? undefined : 'none'}>
                <a title="Admin" href={nav.admin.href} use:visit
                    class={['nav-admin', nav.admin.active ? 'menu-item-active menu-item' : 'menu-item', collapsedItem]}>
                    <Icon name="fire" class="menu-item-icon" />
                    <span class={['menu-item-label', collapsedHidden]}>Admin</span>
                </a>
            </li>
        {/if}
        {#if nav?.subscription}
            <!-- Unsubscribed cloud has no workspace items — keep these at the top of the list. -->
            <li class={['nav-section', collapsedSection]} aria-hidden="true">Account</li>
            <li>
                <a title="Subscription" href={nav.subscription.href} use:visit
                    class={[nav.subscription.active ? 'menu-item-active menu-item' : 'menu-item', collapsedItem]}>
                    <Icon name="subscription" class="menu-item-icon" />
                    <span class={['menu-item-label', collapsedHidden]}>Subscription</span>
                </a>
            </li>
            {#if nav.subscription.canDeleteTeam}
                <li class="mt-2">
                    <NavbarDeleteTeam isOwner={nav.subscription.isTeamOwner} teamName={shellProps().auth.team?.name ?? ''} />
                </li>
            {/if}
        {/if}
    </ul>
    <!-- Sidebar footer (desktop only). It stays visible; only the menu above it scrolls. -->
    {#if desktop}
        <div class="sidebar-footer shrink-0 -mx-2 hidden flex-col gap-1 bg-neutral-50 px-2 py-2 dark:bg-transparent lg:-mx-3 lg:flex lg:px-3">
            <div class={['flex items-center gap-1', shell.collapsed ? 'flex-col justify-center' : 'justify-between']}>
                <UserMenu sidebar />
                <button type="button" onclick={toggleSidebar} title="Toggle sidebar" aria-label="Toggle sidebar"
                    class="menu-item sidebar-toggle w-8 shrink-0 justify-center px-0">
                    <svg class="menu-item-icon" viewBox="0 0 24 24" fill="none">
                        <rect x="3" y="5" width="18" height="14" rx="4" stroke="currentColor" stroke-width="1.6" />
                        <path d={shell.collapsed ? 'M16 9v6' : 'M8 9v6'} stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
                    </svg>
                </button>
            </div>
        </div>
    {/if}
    {#if shell.collapsed && tooltip.show}
        <div transition:alpineFade={{ duration: 100 }}
            style="left: {tooltip.x}px; top: {tooltip.y}px;"
            class="fixed z-[10000] -translate-y-1/2 px-2 py-1 text-xs font-medium rounded-lg bg-neutral-900 dark:bg-raised text-white whitespace-nowrap pointer-events-none shadow-dropdown border border-neutral-700 dark:border-white/10">{tooltip.text}</div>
    {/if}
</nav>
