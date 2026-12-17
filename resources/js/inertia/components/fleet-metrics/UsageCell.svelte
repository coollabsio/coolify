<script lang="ts">
    // livewire/fleet/_usage-cell.blade.php: a usage percent with a pressure-colored bar (App\Support\Metrics\PressureLevel).
    let { cell }: { cell: { text: string; textClass: string; barClass: string; width: number } } = $props();
</script>

<div class="flex items-center gap-2">
    <span class="tabular-nums {cell.textClass}">{cell.text}</span>
    <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]">
        <div class="h-full rounded-full transition-[width] duration-700 ease-out {cell.barClass}" style="width: {cell.width}%;"></div>
    </div>
</div>
