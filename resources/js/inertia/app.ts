import { createInertiaApp, http, router, type ResolvedComponent } from '@inertiajs/svelte';
import { mount } from 'svelte';
import IconTooltip from '@/components/ui/IconTooltip.svelte';
import Toaster from '@/components/ui/Toaster.svelte';
import AppLayout from '@/layouts/AppLayout.svelte';
import { scrollToHashSettingsSection } from '../page-globals.js';
import { getEcho } from '@/lib/echo';
import { isSveltePath, keepSvelteUi, keepSvelteUiInHistory, keepSvelteUiOnForms, keepSvelteUiOnLinks } from '@/lib/shell.svelte';
import { showFlashToast } from '@/lib/toast';

// A full load of a URL with #section-id scrolls to that settings section.
document.addEventListener('DOMContentLoaded', scrollToHashSettingsSection);

// Inertia reads the CSRF token from the XSRF-TOKEN cookie, but plain HTTP names it XSRF-TOKEN-HTTP
// (App\Http\Middleware\TrustProxies). Send the token of the page, like the fetch helpers do.
http.onRequest((config) => {
    const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content;
    if (token && new URL(config.url, window.location.href).origin === window.location.origin) {
        config.headers = { ...config.headers, 'X-CSRF-TOKEN': token };
    }
    return config;
});

// The environment canvas (resources/js/canvas), which the Livewire page mounts too, reads window.Echo.
Object.defineProperty(window, 'Echo', { configurable: true, get: () => getEcho() ?? undefined });

keepSvelteUiInHistory();

const pages = import.meta.glob<ResolvedComponent>('./pages/**/*.svelte');

createInertiaApp({
    resolve: async (name) => {
        const load = pages[`./pages/${name}.svelte`];
        if (!load) {
            throw new Error(`Inertia page not found: ${name}`);
        }
        return load();
    },
    // A page can set its own layout with `export { default as layout } from ...` in <script module>.
    layout: () => AppLayout,
    setup({ el, App, props }) {
        if (el) {
            mount(App, { target: el, props });
        }
        // <x-toast /> and <x-icon-tooltip /> of layouts/base.blade.php, which Svelte pages do not render (no Alpine).
        mount(Toaster, { target: document.body });
        mount(IconTooltip, { target: document.body });
    },
    // The wire:navigate bar of Livewire (vendor livewire navigate/bar.js + config/livewire.php navigate):
    // 2px NProgress bar after 150 ms, no spinner, progress_bar_color. resources/css/app.css recolors it
    // for the dark and custom themes (#nprogress).
    progress: { delay: 150, color: '#6b16ed', showSpinner: false },
}).then(() => {
    // Livewire islands (global search, popups) use wire:navigate. See layouts/base.blade.php.
    // A Livewire page loads in full: an Inertia visit to it renders it twice (409). Same rule as AppLink.
    window.__coolifyInertiaVisit = (url: string) => {
        if (isSveltePath(new URL(url, window.location.href).pathname)) {
            router.visit(url);
        } else {
            window.location.href = keepSvelteUi(url);
        }
    };
    keepSvelteUiOnLinks();
    keepSvelteUiOnForms();
});

/**
 * The `title` prop of each page, with the instance display-name prefix of layouts/base.blade.php.
 * The server writes the same <title> into the first HTML (see inertia.blade.php).
 */
router.on('navigate', (event) => {
    const props = event.detail.page.props as { title?: string; instance?: { titleDisplayName?: string } };
    const displayName = props.instance?.titleDisplayName ?? '';
    document.title = (displayName ? `${displayName} ` : '') + (props.title ?? 'Coolify');
});

// Livewire shows the bar only for page navigation, not for actions (form saves, dialogs): the same here.
// Background reloads (router.reload, polls) are async and never show it.
router.on('before', (event) => {
    if (event.detail.visit.method !== 'get') {
        event.detail.visit.showProgress = false;
        // A save can change what a prefetched page shows (lib/shell.svelte.ts visit()).
        router.flushAll();
    }
});

router.on('flash', (event) => showFlashToast(event.detail.flash));
