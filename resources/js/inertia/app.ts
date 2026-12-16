import { createInertiaApp, router, type ResolvedComponent } from '@inertiajs/svelte';
import { mount } from 'svelte';
import IconTooltip from '@/components/ui/IconTooltip.svelte';
import Toaster from '@/components/ui/Toaster.svelte';
import AppLayout from '@/layouts/AppLayout.svelte';
import '../page-globals.js';
import { isSveltePath } from '@/lib/shell.svelte';
import { showFlashToast } from '@/lib/toast';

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
    progress: false,
}).then(() => {
    // Livewire islands (global search, popups) use wire:navigate. See layouts/base.blade.php.
    // A Livewire page loads in full: an Inertia visit to it renders it twice (409). Same rule as AppLink.
    window.__coolifyInertiaVisit = (url: string) => {
        if (isSveltePath(new URL(url, window.location.href).pathname)) {
            router.visit(url);
        } else {
            window.location.href = url;
        }
    };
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

router.on('flash', (event) => showFlashToast(event.detail.flash));
