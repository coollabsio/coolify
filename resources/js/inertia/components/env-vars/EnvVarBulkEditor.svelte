<script lang="ts">
    // The developer view (bulk .env editor) of all.blade.php (Livewire All, $view === 'dev') and of
    // components/shared-variables/editor.blade.php: one textarea per environment with the "Note" callout and the
    // unsaved bar. The server formats the text (formatEnvVariableForDevView, locked and hidden values redacted) and
    // parses it on save (parseEnvDevView).
    //
    // Props:
    //   production       the text of the first textarea (`variables`)
    //   preview          the text of the "Preview deployments" textarea, or null without one (`variablesPreview`)
    //   productionLabel  the label of the first textarea (default 'Production')
    //   canEdit          false: disabled textareas, no note, no unsaved bar (users without manageEnvironment/update)
    //   rows             textarea rows (default 10)
    //   monospace        font-mono textareas (the shared variable editor); default: font-sans like All
    //   note             optional snippet that replaces the default "Note" callout of All
    //   onsubmit({variables, variablesPreview})  saves; return true when saved (the unsaved bar hides)
    import type { Snippet } from 'svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { onPropReload } from '@/lib/propReload';

    let {
        reloadProp,
        production,
        preview = null,
        productionLabel = 'Production',
        canEdit,
        rows = 10,
        monospace = false,
        note,
        onsubmit,
    }: {
        /** The page prop that carries the text. */
        reloadProp: string;
        production: string;
        preview?: string | null;
        productionLabel?: string;
        canEdit: boolean;
        rows?: number;
        monospace?: boolean;
        note?: Snippet;
        onsubmit: (data: { variables: string; variablesPreview: string | null }) => Promise<boolean>;
    } = $props();

    // The server text is the saved state; a reload of the props (after a save) resets the fields.
    // svelte-ignore state_referenced_locally
    let variables = $state(production);
    // svelte-ignore state_referenced_locally
    let variablesPreview = $state(preview ?? '');
    let saving = $state(false);
    // svelte-ignore state_referenced_locally
    onPropReload(reloadProp, () => {
        variables = production;
        variablesPreview = preview ?? '';
    });
    const dirty = $derived(variables !== production || (preview !== null && variablesPreview !== preview));
    const textareaClass = $derived(monospace ? 'whitespace-pre-wrap' : 'whitespace-pre-wrap font-sans');

    async function save(): Promise<void> {
        saving = true;
        await onsubmit({ variables, variablesPreview: preview === null ? null : variablesPreview });
        saving = false;
    }

    function reset(): void {
        variables = production;
        variablesPreview = preview ?? '';
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="flex w-full flex-col gap-4">
    {#if canEdit}
        {#if note}
            {@render note()}
        {:else}
            <Callout type="info" title="Note">
                Inline comments with space before # (e.g., <code class="font-mono">KEY=value #comment</code>) are stripped.
                To set flags, put <code class="font-mono"># coolify: literal buildtime=false runtime=false</code>
                directly above a variable line. Without this line, the flags of a variable do not change.
            </Callout>
        {/if}
    {/if}
    <Textarea {rows} class={textareaClass} {monospace} id="variables" label={productionLabel} bind:value={variables} disabled={!canEdit} />
    {#if preview !== null}
        <Textarea {rows} class={textareaClass} {monospace} id="variablesPreview" label="Preview deployments" bind:value={variablesPreview}
            disabled={!canEdit} />
    {/if}
    {#if canEdit}
        <UnsavedBar {dirty} {saving} onsave={save} onreset={reset} />
    {/if}
</form>
