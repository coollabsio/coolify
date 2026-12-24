<script lang="ts">
    // livewire/project/shared/environment-variable/add.blade.php (Livewire Project\Shared\EnvironmentVariable\Add):
    // the "New Environment Variable" / "New Shared Variable" form. Render it inside a ModalInput; the parent saves.
    //
    // Props:
    //   shared               true for shared variables: no {{ autocomplete, no tip, no interpolation/build/runtime
    //                        fields, no caution callout (Add with :shared="true")
    //   autocomplete         EnvVarAutocomplete (types.ts) for the value input, or null
    //   problematicVariables ProblematicVariables (types.ts) for the caution callout
    //   canLeavePreviewValueEmpty  Add::$canLeavePreviewValueEmpty: the "Preview value" field (copy_value_to_preview)
    //   canChooseEnvironment  the "Environment" field (is_preview) of a Git cluster application
    //   onsubmit(payload)    saves the variable (EnvVarAddPayload); return {ok} or {ok: false, errors: {field: message}}.
    //                        On ok the form clears (Add::clear) and onsaved() runs (the parent closes the dialog).
    //   onsaved()            optional, after a successful submit
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import EnvVarInput from './EnvVarInput.svelte';
    import EnvVarWarning from './EnvVarWarning.svelte';
    import { buildtimeHelper, LITERAL_HELPER } from './FlagHelpers.svelte';
    import type { EnvVarAddPayload, EnvVarAutocomplete, EnvVarSubmitResult, ProblematicVariables } from './types';

    let {
        shared = false,
        autocomplete = null,
        problematicVariables = {},
        canLeavePreviewValueEmpty = false,
        canChooseEnvironment = false,
        onsubmit,
        onsaved,
    }: {
        shared?: boolean;
        autocomplete?: EnvVarAutocomplete | null;
        problematicVariables?: ProblematicVariables;
        canLeavePreviewValueEmpty?: boolean;
        canChooseEnvironment?: boolean;
        onsubmit: (payload: EnvVarAddPayload) => Promise<EnvVarSubmitResult>;
        onsaved?: () => void;
    } = $props();

    let key = $state('');
    let value = $state('');
    let comment = $state('');
    let isMultiline = $state('false');
    let isLiteral = $state('false');
    let isBuildtime = $state('true');
    let isRuntime = $state('true');
    let copyValueToPreview = $state('true');
    let isPreview = $state('false');
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    function clear(): void {
        key = '';
        value = '';
        comment = '';
        isMultiline = 'false';
        isLiteral = 'false';
        isBuildtime = 'true';
        isRuntime = 'true';
        copyValueToPreview = 'true';
        isPreview = 'false';
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        const result = await onsubmit({
            key,
            value,
            comment: comment === '' ? null : comment,
            is_multiline: isMultiline === 'true',
            is_literal: isLiteral === 'true',
            is_runtime: isRuntime === 'true',
            is_buildtime: isBuildtime === 'true',
            ...(canLeavePreviewValueEmpty ? { copy_value_to_preview: copyValueToPreview === 'true' } : {}),
            ...(canChooseEnvironment ? { is_preview: isPreview === 'true' } : {}),
        });
        saving = false;
        errors = result.errors ?? {};
        if (result.ok) {
            clear();
            onsaved?.();
        }
    }
</script>

<form class="flex w-full flex-col gap-4" onsubmit={submit}>
    <div class="grid gap-4 sm:grid-cols-2">
        <Input placeholder="NODE_ENV" id="key" label="Name" required bind:value={key} error={errors.key} />
        <Input id="comment" label="Comment" placeholder="Optional note" maxlength={256} bind:value={comment} error={errors.comment}
            helper="Add a note to document what this environment variable is used for." />
    </div>
    <div>
        {#if isMultiline === 'true'}
            <Textarea id="value" label="Value" required class="font-sans" spellcheck bind:value error={errors.value} />
        {:else}
            <EnvVarInput placeholder="production" id="value" label="Value" required bind:value error={errors.value}
                autocomplete={shared ? null : autocomplete} />
            {#if !shared}
                <div class="mt-1.5 text-xs text-neutral-500 dark:text-fg-faint">
                    Tip: Type <span class="font-mono text-coollabs dark:text-brand-light">{'{{'}</span> to reference a
                    shared environment variable
                </div>
            {/if}
        {/if}
    </div>

    <div class="grid gap-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07] sm:grid-cols-2">
        <Listbox id="is_multiline" label="Value type" bind:value={isMultiline}
            options={[{ value: 'false', label: 'Single line' }, { value: 'true', label: 'Multiline' }]} />
        {#if !shared}
            <Listbox id="is_literal" label="Interpolation" bind:value={isLiteral} helper={LITERAL_HELPER}
                options={[{ value: 'false', label: 'Interpolate $VARIABLES' }, { value: 'true', label: 'Literal (keep $ characters as-is)' }]} />
            <Listbox id="is_buildtime" label="Build time" bind:value={isBuildtime} helper={buildtimeHelper}
                options={[{ value: 'true', label: 'Available during build (a change needs a rebuild)' }, { value: 'false', label: 'Not available during build' }]} />
            <Listbox id="is_runtime" label="Runtime" bind:value={isRuntime}
                helper="Make this variable available in the running container at runtime."
                options={[{ value: 'true', label: 'Available in the container' }, { value: 'false', label: 'Not available in the container' }]} />
            {#if canChooseEnvironment}
                <Listbox id="is_preview" label="Environment" bind:value={isPreview}
                    helper="A preview variable goes only to the previews of pull requests. It applies at the next deploy of a preview."
                    options={[{ value: 'false', label: 'Production' }, { value: 'true', label: 'Preview deployments' }]} />
            {/if}
            {#if canLeavePreviewValueEmpty}
                <Listbox id="copy_value_to_preview" label="Preview value" bind:value={copyValueToPreview}
                    helper="Coolify also adds this variable to Preview Deployments. Copy production value gives the preview the same value. Leave empty adds only the name, so previews do not get this production value and you can give them their own value."
                    options={[{ value: 'true', label: 'Copy production value' }, { value: 'false', label: 'Leave empty' }]} />
            {/if}
        {/if}
    </div>

    {#if !shared}
        <EnvVarWarning {problematicVariables} {key} {value} isBuildtime={isBuildtime === 'true'} />
    {/if}

    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
        <Button type="submit" loading={saving}>Add variable</Button>
    </div>
</form>
