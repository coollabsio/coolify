<script lang="ts">
    // The container of a canvas on a Svelte page: the [data-environment-canvas] or [data-deploy-canvas] element of the
    // Livewire canvas pages, with the same data-* attributes. The canvases (resources/js/canvas/*) read their settings
    // from those attributes and load their data from the API controllers at /canvas/api, on both stacks. On the
    // Livewire page app.js mounts them (canvas/*/index.js); here this component does, and it is their navigation
    // adapter: a link inside the canvas to a Svelte page, and a double-click on a card, open it with an Inertia visit.
    import { router } from '@inertiajs/svelte';
    import { mount, onMount, unmount, type Snippet } from 'svelte';
    import EnvironmentCanvas from '../../../canvas/environment/EnvironmentCanvas.svelte';
    import DeployCanvas from '../../../canvas/deploy/DeployCanvas.svelte';
    import { init as initDeployCanvas } from '../../../canvas/deploy/state.svelte.js';
    import { injectStyles as injectDeployCanvasStyles } from '../../../canvas/deploy/styles.js';
    import { isSveltePath, keepSvelteUi } from '@/lib/shell.svelte';

    let { kind = 'environment', dataset, class: className = '', children }: {
        kind?: 'environment' | 'deploy';
        /** The data-* attributes in camelCase (dataset keys): endpoint, mode, team, user, poll, empty, viewOnly, project, environment, new, canAdd. */
        dataset: Record<string, string>;
        class?: string;
        /** The page's toolbar group ([data-ec-views]); the canvas moves it into its toolbar. */
        children?: Snippet;
    } = $props();

    let container = $state<HTMLDivElement>();

    // svelte-ignore state_referenced_locally (the attributes of the page that mounted the canvas)
    const attributes = Object.fromEntries(
        Object.entries(dataset).map(([key, value]) => [`data-${key.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`)}`, value]),
    );

    /** An Inertia visit for a Svelte page, else a full load (the Livewire page). */
    function navigate(href: string): void {
        const url = new URL(href, window.location.href);
        if (url.origin === window.location.origin && isSveltePath(url.pathname)) {
            router.visit(url.href);
        } else {
            window.location.assign(keepSvelteUi(href));
        }
    }

    // A plain click on a link in the canvas (cards, side panel, zones, deployments): Svelte pages open with an
    // Inertia visit, like the `visit` action of the shell links. Capture phase, so it runs before the canvas handlers;
    // they still see the click (no stopPropagation).
    function onLinkClick(event: MouseEvent): void {
        if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
            return;
        }
        const link = (event.target as Element | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
        if (!link || (link.target && link.target !== '_self') || link.hasAttribute('download')) {
            return;
        }
        const url = new URL(link.href, window.location.href);
        if (url.origin !== window.location.origin || !isSveltePath(url.pathname)) {
            return;
        }
        event.preventDefault();
        router.visit(url.href);
    }

    onMount(() => {
        const target = container!;
        target.addEventListener('click', onLinkClick, true);
        let app: ReturnType<typeof mount>;
        if (kind === 'deploy') {
            injectDeployCanvasStyles();
            initDeployCanvas(target);
            target.replaceChildren();
            app = mount(DeployCanvas, { target });
        } else {
            app = mount(EnvironmentCanvas, { target, props: { container: target, navigate } });
        }

        return () => {
            target.removeEventListener('click', onLinkClick, true);
            unmount(app);
        };
    });
</script>

{#if kind === 'deploy'}
    <div bind:this={container} data-deploy-canvas {...attributes} class={className}></div>
{:else}
    <div bind:this={container} data-environment-canvas {...attributes} class={className}>
        {@render children?.()}
    </div>
{/if}
