<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/deploy-canvas.blade.php (Livewire\DeployCanvas): the full-screen deploy canvas. The canvas
    // (resources/js/canvas/deploy) reads its page data from the elements that the Blade page renders: the app's icons
    // (<template data-deploy-canvas-icons>) and three JSON scripts. This page adds the same elements before the canvas
    // mounts, and the "Reset the canvas?" confirmation that the canvas opens with #deploy-canvas-reset-trigger and that
    // answers with the window event deploy-canvas-reset.
    import { onDestroy } from 'svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import { iconHref } from '@/lib/shell.svelte';

    let { canvas, serviceTemplates, resourceLogos, serviceLogos }: {
        canvas: Record<string, string>;
        serviceTemplates: [string, string][];
        resourceLogos: Record<string, string>;
        serviceLogos: Record<string, [string, string, string | null]>;
    } = $props();

    const ICONS = ['projects', 'servers', 'sources', 'cloud', 'file-content', 'layers', 'database', 'sliders', 'variables', 'globe', 'play-circle', 'check', 'x', 'plus', 'external-link', 'chevron-down', 'info-circle'];

    // Added during initialisation, before the canvas (a child) mounts and reads them.
    const icons = document.createElement('template');
    icons.setAttribute('data-deploy-canvas-icons', '');
    for (const name of ICONS) {
        const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        svg.setAttribute('class', 'size-4');
        svg.setAttribute('viewBox', '0 0 24 24');
        svg.setAttribute('fill', 'none');
        svg.setAttribute('aria-hidden', 'true');
        svg.setAttribute('data-icon', name);
        const use = document.createElementNS('http://www.w3.org/2000/svg', 'use');
        use.setAttribute('href', iconHref(name));
        svg.append(use);
        icons.content.append(svg);
    }
    // svelte-ignore state_referenced_locally (the page data of the visit that opened the canvas)
    const data = Object.entries({ services: serviceTemplates, 'resource-logos': resourceLogos, 'service-logos': serviceLogos }).map(([name, value]) => {
        const script = document.createElement('script');
        script.type = 'application/json';
        script.setAttribute(`data-deploy-canvas-${name}`, '');
        script.textContent = JSON.stringify(value);
        return script;
    });
    document.body.append(icons, ...data);
    onDestroy(() => [icons, ...data].forEach((element) => element.remove()));

    function reset(): true {
        window.dispatchEvent(new CustomEvent('deploy-canvas-reset'));
        return true;
    }
</script>

<div class="h-full">
    <CanvasHost kind="deploy" dataset={canvas} class="relative h-full" />
    <!-- Out of the page flow, like the Blade page: its empty trigger line under the full-height canvas made the page scroll. -->
    <div class="absolute">
        <ModalConfirmation title="Reset the canvas?" confirmWithText={false} confirmWithPassword={false} step2ButtonText="Reset"
            warningMessage="Your steps and their settings are removed from the canvas. Resources that you already deployed stay in Coolify."
            actions={['Remove every step from the canvas.']} onsubmit={reset}>
            {#snippet trigger()}
                <button id="deploy-canvas-reset-trigger" type="button" class="hidden" aria-hidden="true"></button>
            {/snippet}
        </ModalConfirmation>
    </div>
</div>
