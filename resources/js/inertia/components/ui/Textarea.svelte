<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { HTMLTextareaAttributes } from 'svelte/elements';

    export type TextareaProps = {
        /** Blade `id`: the form field (wire:model) name. The element id is "{id}-{suffix}". */
        id?: string | null;
        /** The name attribute; defaults to `id`. */
        name?: string | null;
        value?: string | null;
        /** 'password' masks the value until the eye button shows it. */
        type?: 'text' | 'password';
        label?: string | null;
        /** HTML. */
        helper?: string | Snippet | null;
        /** The validation message (@error). */
        error?: string | null;
        /** The value differs from the saved value (wire:dirty.class). */
        dirty?: boolean;
        placeholder?: string | null;
        rows?: number | null;
        required?: boolean;
        disabled?: boolean;
        readonly?: boolean;
        /** Tab inserts two spaces. */
        allowTab?: boolean;
        spellcheck?: boolean;
        autofocus?: boolean;
        monospace?: boolean;
        allowToPeak?: boolean;
        /** Edit the value in ui/MonacoEditor (bind:value; oninput/onchange do not fire). */
        useMonacoEditor?: boolean;
        monacoEditorLanguage?: string;
        minlength?: number | null;
        maxlength?: number | null;
        /** Extra classes on the <textarea>. */
        class?: string;
        /** The <textarea> element. */
        textarea?: HTMLTextAreaElement;
        oninput?: HTMLTextareaAttributes['oninput'];
        onchange?: HTMLTextareaAttributes['onchange'];
        onblur?: HTMLTextareaAttributes['onblur'];
    };
</script>

<script lang="ts">
    // components/forms/textarea.blade.php (App\View\Components\Forms\Textarea).
    import { onSuccessToast } from '@/lib/toast';
    import Helper from './Helper.svelte';
    import MonacoEditor from './MonacoEditor.svelte';

    let {
        id = null,
        name = null,
        value = $bindable(''),
        type = 'text',
        label = null,
        helper = null,
        error = null,
        dirty = false,
        placeholder = '',
        rows = null,
        required = false,
        disabled = false,
        readonly = false,
        allowTab = false,
        spellcheck = false,
        autofocus = false,
        monospace = false,
        allowToPeak = true,
        useMonacoEditor = false,
        monacoEditorLanguage = '',
        minlength = null,
        maxlength = null,
        class: className = '',
        textarea = $bindable(),
        oninput,
        onchange,
        onblur,
    }: TextareaProps = $props();

    const uid = $props.id();
    const htmlId = $derived(`${id ?? name ?? 'textarea'}-${uid}`);
    const fieldName = $derived(name ?? id ?? htmlId);
    const dirtyClass = '[box-shadow:inset_4px_0_0_#6b16ed,inset_0_0_0_2px_#e5e5e5] dark:[box-shadow:inset_4px_0_0_#fcd452,inset_0_0_0_2px_#242424]';
    const textareaClass = $derived(['input scrollbar', monospace && 'font-mono', className, dirty && dirtyClass]);
    let revealed = $state(false);
    // @success.window="type = 'password'": a saved secret is masked again.
    $effect(() => onSuccessToast(() => (revealed = false)));

    function insertTab(event: KeyboardEvent): void {
        if (!allowTab || event.key !== 'Tab') {
            return;
        }
        event.preventDefault();
        const target = event.currentTarget as HTMLTextAreaElement;
        target.setRangeText('  ', target.selectionStart, target.selectionStart, 'end');
        value = target.value;
    }
</script>

<div class="flex-1 form-control">
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={useMonacoEditor ? undefined : htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
                {#if required}
                    <span class="text-helper">*</span>
                {/if}
            </label>
            {#if helper}
                <Helper {helper} />
            {/if}
        </div>
    {/if}
    {#if useMonacoEditor}
        <div class="w-full" style={rows && rows > 0 ? `--editor-height: ${rows * 23 + 38}px` : undefined}>
            <MonacoEditor id={id ?? fieldName} name={fieldName} bind:value language={monacoEditorLanguage} readonly={readonly || disabled}
                {autofocus} />
        </div>
    {:else if type === 'password'}
        <div class="relative">
            {#if !revealed}
                <input bind:value class={['input', dirty && dirtyClass]} {required} type="password" {readonly} {disabled} id={htmlId}
                    aria-labelledby={label ? `${htmlId}-label` : undefined} name={fieldName} placeholder={placeholder ?? ''}
                    aria-placeholder={placeholder ?? ''} />
            {:else}
                <textarea bind:this={textarea} bind:value minlength={minlength ?? undefined} maxlength={maxlength ?? undefined}
                    placeholder={placeholder ?? ''} rows={rows ?? undefined} class={textareaClass} {disabled} {readonly} {required} id={htmlId}
                    aria-labelledby={label ? `${htmlId}-label` : undefined} name={fieldName} {oninput} {onchange} {onblur}></textarea>
            {/if}
            {#if allowToPeak}
                <button type="button" onclick={() => (revealed = !revealed)}
                    class="absolute inset-y-0 right-0 flex items-center h-6 pt-2 pr-2 cursor-pointer dark:hover:text-white"
                    aria-label="Toggle password visibility">
                    {#if !revealed}
                        <svg xmlns="http://www.w3.org/2000/svg" class="w-6 h-6" viewBox="0 0 24 24" stroke-width="1.5"
                            stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
                            <path stroke="none" d="M0 0h24v24H0z" fill="none" />
                            <path d="M10 12a2 2 0 1 0 4 0a2 2 0 0 0 -4 0" />
                            <path d="M21 12c-2.4 4 -5.4 6 -9 6c-3.6 0 -6.6 -2 -9 -6c2.4 -4 5.4 -6 9 -6c3.6 0 6.6 2 9 6" />
                        </svg>
                    {:else}
                        <svg xmlns="http://www.w3.org/2000/svg" class="w-6 h-6" viewBox="0 0 24 24" stroke-width="1.5"
                            stroke="currentColor" fill="none" stroke-linecap="round" stroke-linejoin="round">
                            <path stroke="none" d="M0 0h24v24H0z" fill="none" />
                            <path d="M10.585 10.587a2 2 0 0 0 2.829 2.828" />
                            <path d="M16.681 16.673a8.717 8.717 0 0 1 -4.681 1.327c-3.6 0 -6.6 -2 -9 -6c1.272 -2.12 2.712 -3.678 4.32 -4.674m2.86 -1.146a9.055 9.055 0 0 1 1.82 -.18c3.6 0 6.6 2 9 6c-.666 1.11 -1.379 2.067 -2.138 2.87" />
                            <path d="M3 3l18 18" />
                        </svg>
                    {/if}
                </button>
            {/if}
        </div>
    {:else}
        <!-- svelte-ignore a11y_autofocus -->
        <textarea bind:this={textarea} bind:value minlength={minlength ?? undefined} maxlength={maxlength ?? undefined}
            onkeydown={insertTab} placeholder={placeholder ?? ''} spellcheck={spellcheck ? undefined : false} rows={rows ?? undefined}
            class={textareaClass} {disabled} {readonly} {required} id={htmlId} aria-labelledby={label ? `${htmlId}-label` : undefined}
            name={fieldName} {autofocus} {oninput} {onchange} {onblur}></textarea>
    {/if}
    {#if error}
        <!-- svelte-ignore a11y_label_has_associated_control (Blade renders the message in a <label>) -->
        <label class="label">
            <span class="text-red-500 label-text-alt">{error}</span>
        </label>
    {/if}
</div>
