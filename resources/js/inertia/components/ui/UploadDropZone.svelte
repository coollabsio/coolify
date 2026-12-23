<script lang="ts">
    // components/upload-drop-zone.blade.php: a dashed zone that calls onfile with the selected or dropped file.
    let {
        onfile,
        busy = false,
        message = 'Select or drop a file here.',
        hint = null,
        accept = null,
        class: className = '',
    }: {
        onfile: (file: File) => void;
        busy?: boolean;
        message?: string;
        hint?: string | null;
        accept?: string | null;
        class?: string;
    } = $props();

    let dragging = $state(false);

    function pick(file: File | undefined): void {
        if (file) {
            onfile(file);
        }
    }
</script>

<label
    class={[
        'relative flex min-h-24 cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border border-dashed border-neutral-300 bg-white p-4 text-center text-sm transition-colors has-[:focus-visible]:ring-1 has-[:focus-visible]:ring-accent dark:border-white/[0.12] dark:bg-white/[0.05]',
        busy && 'pointer-events-none opacity-60',
        dragging && 'border-coollabs! dark:border-brand!',
        className,
    ]}
    ondragover={(event) => { event.preventDefault(); dragging = true; }}
    ondragleave={(event) => { event.preventDefault(); dragging = false; }}
    ondrop={(event) => { event.preventDefault(); dragging = false; pick(event.dataTransfer?.files[0]); }}>
    <span>{message}</span>
    {#if hint}
        <span class="text-[11px] text-neutral-500 dark:text-fg-faint">{hint}</span>
    {/if}
    <input type="file" class="sr-only" disabled={busy} accept={accept ?? undefined}
        onchange={(event) => { const input = event.currentTarget; pick(input.files?.[0]); input.value = ''; }} />
</label>
