<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/dashboard/canvas.blade.php (Livewire\Dashboard\Canvas): every server of the team with its resources and
    // their running deployments. The canvas reloads every 5 s (data-poll).
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';

    let { canvas, listUrl }: { canvas: Record<string, string>; listUrl: string } = $props();
</script>

<div class="flex h-full flex-col">
    <CanvasHost dataset={canvas} class="relative min-h-0 flex-1">
        <div data-ec-views class="flex items-center gap-2">
            <CanvasListLink {listUrl} view="list" />
        </div>
    </CanvasHost>
</div>
