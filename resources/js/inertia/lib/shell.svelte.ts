import type { UpgradeState } from '@/components/shell/Upgrade/upgradeFlow.svelte';
import { page, router } from '@inertiajs/svelte';

/** The `nav` prop: App\Support\Navigation::toArray(). */
export type NavItem = {
    label: string;
    icon?: string;
    brandIconUrl?: string;
    href?: string | null;
    active: boolean;
    warning: boolean;
    /** The flask icon of components/experimental-icon.blade.php after the label. */
    experimental: boolean;
    sectionStart: boolean;
    children?: NavItem[];
};

export type Nav = {
    showWorkspace: boolean;
    sections: { label: string; items: NavItem[] }[];
    activeSubmenu: string | null;
    admin: { label: string; icon: string; href: string; active: boolean } | null;
    subscription: { href: string; active: boolean; canDeleteTeam: boolean; isTeamOwner: boolean } | null;
};

/** A resource menu (Blade: registerMainNavContext). The page portals its items into #main-nav-context-{depth}. */
export type NavContextLevel = { depth: number; label: string; backTitle: string; name?: string | null };

export type Instance = {
    version: string;
    isCloud: boolean;
    isSubscribed: boolean;
    isInstanceAdmin: boolean;
    titleDisplayName: string;
    iconSprite: string;
};

export type ShellTeam = { id: number; name: string; avatarUrl: string | null; current: boolean };

export type BreadcrumbItem = { label: string; uuid?: string | null; href: string; active: boolean };

export type BreadcrumbSwitcher = {
    title: string;
    label: string;
    uuid: string | null;
    items: BreadcrumbItem[];
    status: { ok: boolean; okText: string; failText: string; failTone: 'error' | 'warning'; event: string | null } | null;
    /** 'plain': the project/environment switchers of top-breadcrumb.blade.php (no search box, no status, "Switch <singular>"). */
    variant?: 'resource' | 'plain';
    /** The id of an element after the switcher (Blade $meta slot) that the page teleports its own content into. */
    metaSlot?: string | null;
};

/** The `breadcrumbs` prop: App\Support\ShellBreadcrumbs, or the page's own prop of the same shape. */
export type Breadcrumbs = { context: { label: string; href: string } | null; switchers: BreadcrumbSwitcher[] };

export type ShellUser = { id: number; name: string; email: string; avatarUrl: string | null };

export type ShellProps = {
    auth: { user: ShellUser | null; team: { id: number; name: string } | null };
    nav: Nav | null;
    navContext: NavContextLevel[];
    instance: Instance;
    teams: ShellTeam[];
    breadcrumbs: Breadcrumbs | null;
    /** components/shell/Upgrade: null unless the user is an instance admin of a self-hosted instance. */
    upgrade: UpgradeState | null;
};

export function shellProps(): ShellProps {
    return page.props as unknown as ShellProps;
}

/** State of the shell that several shell components read (Blade: the x-data of layouts/app.blade.php). */
export const shell = $state({
    // New users start expanded.
    collapsed: localStorage.getItem('sidebarCollapsed') === 'true',
    pageWidth: localStorage.getItem('pageWidth') || 'centered',
    /** The mobile drawer. */
    open: false,
    sidebarReady: false,
});

export function toggleSidebar(): void {
    shell.collapsed = !shell.collapsed;
    localStorage.setItem('sidebarCollapsed', String(shell.collapsed));
}

/** The URL of a glyph of App\Support\Reicons. 'danger' is shield-alert in the error color (components/reicon.blade.php). */
export function iconHref(name: string): string {
    return `${shellProps().instance.iconSprite}#${name === 'danger' ? 'shield-alert' : name}`;
}

/** True when the page at this path renders with Svelte (layouts/base.blade.php sets the list). An optional
 * parameter (`/tags/{tagName?}`) also matches the path without it. */
export function isSveltePath(pathname: string): boolean {
    return (window.__coolifySvelteUris ?? []).some((uri) =>
        new RegExp('^' + uri.replace(/[.*+?^$()|[\]\\]/g, '\\$&').replace(/\/\{[^/}]+\\\?\}/g, '(?:/[^/]+)?').replace(/\{[^/}]+\}/g, '[^/]+') + '/?$').test(pathname),
    );
}

/**
 * True when a full page load without `?ui=` opens Svelte anyway: the user picked the new interface in Appearance (the
 * App\Support\UiStack::COOKIE cookie), or config('ui.stack') is svelte. layouts/base.blade.php sets it. Then the Svelte UI
 * adds no `?ui=svelte` to the address bar, links, forms, or history entries.
 */
export function svelteIsPreferred(): boolean {
    return window.__coolifyUiPreferred === 'svelte';
}

/**
 * Opens a page from the Svelte UI: a page with a Svelte version with an Inertia visit, any other URL (a download,
 * another site, a page without a Svelte version) with a full page load that keeps the Svelte UI.
 */
export function openPage(href: string): void {
    const url = new URL(href, window.location.href);
    if (url.origin === window.location.origin && isSveltePath(url.pathname)) {
        router.visit(url.href);
    } else {
        window.location.href = keepSvelteUi(href);
    }
}

/**
 * The URL for a full page load from the Svelte UI. The server picks the stack for each request (App\Support\UiStack):
 * an Inertia visit keeps Svelte, a full load uses the default (Livewire). So a full load to a page that has a Svelte
 * version carries `?ui=svelte`. Other URLs (downloads, Livewire-only pages, other sites) stay as they are.
 */
export function keepSvelteUi(href: string): string {
    const url = new URL(href, window.location.href);
    if (svelteIsPreferred() || url.origin !== window.location.origin || url.searchParams.has('ui') || !isSveltePath(url.pathname)) {
        return href;
    }
    url.searchParams.set('ui', 'svelte');

    return url.href;
}

/**
 * Keeps the Svelte UI after every form that the browser posts itself (the Fortify forms: login, logout, register,
 * password reset, two-factor challenge): its action gets `?ui=svelte`, and App\Http\Middleware\KeepSvelteUiOnRedirect adds it to the
 * redirect that answers the post when the target page has a Svelte version. A form that an Inertia visit sends
 * (defaultPrevented), a GET form, and a form to another site keep their action.
 */
export function keepSvelteUiOnForms(): void {
    document.addEventListener('submit', (event: SubmitEvent) => {
        const form = event.target;
        if (svelteIsPreferred() || !(form instanceof HTMLFormElement) || event.defaultPrevented || form.method.toLowerCase() === 'get') {
            return;
        }
        const submitter = event.submitter;
        const usesFormAction = (submitter instanceof HTMLButtonElement || submitter instanceof HTMLInputElement) && submitter.hasAttribute('formaction');
        const target = usesFormAction ? submitter : form;
        const action = new URL(usesFormAction ? submitter.formAction : form.action, window.location.href);
        if (action.origin !== window.location.origin || action.searchParams.has('ui')) {
            return;
        }
        const original = target.getAttribute(usesFormAction ? 'formaction' : 'action');
        action.searchParams.set('ui', 'svelte');
        target.setAttribute(usesFormAction ? 'formaction' : 'action', action.href);
        // The browser has read the action once the event returns. Put the old one back for a later submit.
        setTimeout(() => {
            if (original === null) {
                target.removeAttribute(usesFormAction ? 'formaction' : 'action');
            } else {
                target.setAttribute(usesFormAction ? 'formaction' : 'action', original);
            }
        }, 0);
    });
}

/**
 * Keeps each page in its stack on Back and Forward across a full page load. An Inertia visit leaves a history entry
 * without `?ui=`, and the browser loads it in full again when the user comes back from another document (a Livewire
 * page, `?ui=livewire`, a page after a form post); without `?ui=svelte` that load shows the default stack. So the
 * entry that this page leaves gets `?ui=svelte` (like the first page of a full load), and its page state lets Inertia
 * restore the props and the scroll.
 * layouts/base.blade.php loads the other entries of this page in Svelte when a Livewire page gets them.
 * An entry of a Livewire page (wire:navigate) that this page gets loads in full, so it shows in Livewire again.
 * Call it before createInertiaApp, so that its popstate listener runs before the one of Inertia.
 */
export function keepSvelteUiInHistory(): void {
    window.addEventListener('pagehide', () => {
        const state = window.history.state;
        const href = keepSvelteUi(window.location.href);
        if (typeof state?.page?.url === 'string' && href !== window.location.href) {
            // Inertia pushes a new entry when the page of the entry has another URL than the address bar.
            const url = new URL(href);
            window.history.replaceState({ ...state, page: { ...state.page, url: url.pathname + url.search + url.hash } }, '', href);
        }
    });
    window.addEventListener('popstate', (event) => {
        if (event.state?.alpine) {
            event.stopImmediatePropagation();
            window.location.reload();
        }
    });
}

/**
 * Keeps the Svelte UI for every link that the browser opens itself: `navigate: false` links, plain
 * links, and a link opened in a new tab (middle click, Ctrl/Cmd click, the context menu). A link that visit()
 * opens with an Inertia visit (defaultPrevented) keeps its URL.
 */
export function keepSvelteUiOnLinks(): void {
    const update = (event: MouseEvent) => {
        const link = (event.target as Element | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
        if (!link || event.defaultPrevented || link.hasAttribute('download')) {
            return;
        }
        const original = link.getAttribute('href') ?? '';
        const href = keepSvelteUi(link.href);
        if (href === link.href) {
            return;
        }
        link.href = href;
        // The browser has read the URL once the event returns. The context menu opens the link later, so it keeps
        // the new URL; a click puts the old one back, so a later Inertia visit shows a clean address.
        if (event.type !== 'contextmenu') {
            setTimeout(() => link.setAttribute('href', original), 0);
        }
    };
    document.addEventListener('click', update);
    document.addEventListener('auxclick', update);
    document.addEventListener('contextmenu', update);
}

/**
 * A shell link. It opens a Svelte page with an Inertia visit, and any other page with a full load:
 * an Inertia visit to a Livewire page renders it on the server and then loads it again (409).
 * `navigate: false` (Blade: no wire:navigate) always loads in full.
 */
export function visit(node: HTMLAnchorElement, navigate: boolean = true): { update(value: boolean): void; destroy(): void } {
    let enabled = navigate;
    let hoverTimer: number | undefined;

    /** The URL of a Svelte page that an Inertia visit can open, else null. */
    const inertiaUrl = (): URL | null => {
        if (!enabled || !node.hasAttribute('href') || (node.target && node.target !== '_self')) {
            return null;
        }
        const url = new URL(node.href, window.location.href);
        return url.origin === window.location.origin && isSveltePath(url.pathname) ? url : null;
    };

    const onClick = (event: MouseEvent) => {
        clearTimeout(hoverTimer);
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
            return;
        }
        const url = inertiaUrl();
        if (!url) {
            return;
        }
        event.preventDefault();
        router.visit(url.href);
    };

    // Load the page while the pointer rests on the link (Inertia <Link prefetch>), so the click shows it at
    // once. The click uses the response, also one that is still loading. The short cache keeps the data fresh.
    const onPointerEnter = () => {
        const url = inertiaUrl();
        if (url && url.href !== new URL(page.url, window.location.href).href) {
            hoverTimer = window.setTimeout(() => router.prefetch(url.href, {}, { cacheFor: PREFETCH_CACHE_MS }), PREFETCH_HOVER_DELAY_MS);
        }
    };
    const onPointerLeave = () => clearTimeout(hoverTimer);

    node.addEventListener('click', onClick);
    node.addEventListener('mouseenter', onPointerEnter);
    node.addEventListener('mouseleave', onPointerLeave);

    return {
        update(value: boolean) {
            enabled = value;
        },
        destroy() {
            clearTimeout(hoverTimer);
            node.removeEventListener('click', onClick);
            node.removeEventListener('mouseenter', onPointerEnter);
            node.removeEventListener('mouseleave', onPointerLeave);
        },
    };
}

/** Inertia's default hover delay. */
const PREFETCH_HOVER_DELAY_MS = 75;
/** Long enough for hover-then-click; short enough that a change made elsewhere shows on the next visit. */
const PREFETCH_CACHE_MS = 5000;

/**
 * Calls `handler` for a click outside `node` (Alpine: @click.outside), and when the page URL changes.
 * Livewire renders a new page on each navigation, which closes every dropdown; the persistent Inertia
 * layout keeps its state, so a menu item that navigates would leave the menu open. Reloads (polls) keep
 * the URL and do not close it.
 */
export function clickOutside(node: HTMLElement, handler: () => void): { update(next: () => void): void; destroy(): void } {
    let current = handler;
    let url = page.url;
    const onClick = (event: MouseEvent) => {
        if (node.isConnected && !node.contains(event.target as Node)) {
            current();
        }
    };
    document.addEventListener('click', onClick);
    const stopNavigate = router.on('navigate', (event) => {
        if (event.detail.page.url !== url) {
            url = event.detail.page.url;
            current();
        }
    });

    return {
        update(next: () => void) {
            current = next;
        },
        destroy() {
            document.removeEventListener('click', onClick);
            stopNavigate();
        },
    };
}
