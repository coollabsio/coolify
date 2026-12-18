<script lang="ts">
    // livewire/project/shared/environment-variable/show.blade.php (Livewire Project\Shared\EnvironmentVariable\Show):
    // one managed variable as a table row (render it inside a `.data-table`), with the copy button and the
    // "Edit environment variable" dialog (name, comment, value, flags, lock, delete). The value is not in the row data:
    // it loads from env.urls.values when the dialog opens, and only for users who may see it (never for locked rows).
    //
    // Props:
    //   env                  EnvVarRowData (types.ts), built by the server with the redaction rules of Show
    //   variant              'resource' (application/database/service: env-table-grid with the flag columns) or
    //                        'shared' (shared variable pages: env-table-grid-shared, comment and multiline columns)
    //   scopeLabel           the "Type"/"Scope" cell text: 'Production' / 'Preview', or the shared scope ('Team', ...)
    //   showEnvironmentType  render the scope cell (resource tables grouped by scope pass false, like All)
    //   autocomplete         EnvVarAutocomplete for the value input (null for shared variables)
    //   problematicVariables ProblematicVariables for the caution callout (resource variant)
    //   onchanged()          after a saved update, lock, delete, or "Use Compose default": reload the list
    //   style                optional inline style of the row wrapper (the shared pages order rows with CSS `order`)
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Highlighted from '@/components/ui/Highlighted.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { postJson } from './api';
    import EnvVarInput from './EnvVarInput.svelte';
    import EnvVarWarning from './EnvVarWarning.svelte';
    import FlagCell from './FlagCell.svelte';
    import { buildtimeHelper, LITERAL_HELPER } from './FlagHelpers.svelte';
    import type { EnvVarAutocomplete, EnvVarRowData, ProblematicVariables } from './types';

    let {
        env,
        variant = 'resource',
        scopeLabel,
        showEnvironmentType = true,
        autocomplete = null,
        problematicVariables = {},
        onchanged,
        style = undefined,
    }: {
        env: EnvVarRowData;
        variant?: 'resource' | 'shared';
        scopeLabel: string;
        showEnvironmentType?: boolean;
        autocomplete?: EnvVarAutocomplete | null;
        problematicVariables?: ProblematicVariables;
        onchanged?: () => void;
        style?: string;
    } = $props();

    type Form = { key: string; comment: string; value: string; newLockedValue: string; isMultiline: string; isLiteral: string; isBuildtime: string; isRuntime: string };

    const isShared = $derived(variant === 'shared');
    const canEditValue = $derived(env.canUpdate && !env.isLocked && !env.isMagic && !env.isValueHidden);
    const showValueType = $derived(!env.isRedisCredential && !env.isMagic);
    const showResourceFlags = $derived(!env.isRedisCredential && !env.isMagic && !isShared);

    let open = $state(false);
    let valuesLoaded = $state(false);
    let resolvedValue = $state<string | null>(null);
    let referencesShared = $state(false);
    let legacyEscaping = $state(false);
    let errors = $state<Record<string, string>>({});
    let busy = $state<string | null>(null);
    let form = $state<Form>(initialForm(null));
    let saved = $state<string>('');
    const dirty = $derived(JSON.stringify(form) !== saved);

    function initialForm(value: string | null): Form {
        return {
            key: env.key,
            comment: env.comment ?? '',
            value: value ?? '',
            newLockedValue: '',
            isMultiline: String(env.isMultiline),
            isLiteral: String(env.isLiteral),
            isBuildtime: String(env.isBuildtime),
            isRuntime: String(env.isRuntime),
        };
    }

    function reset(value: string | null): void {
        form = initialForm(value);
        saved = JSON.stringify(form);
    }

    /** Show::loadValues(): opens at once, the value follows. A locked variable has no value but can still have the old escaping. */
    async function openEditor(): Promise<void> {
        open = true;
        errors = {};
        valuesLoaded = false;
        reset(null);
        if (env.isValueHidden) {
            valuesLoaded = true;
            return;
        }
        const result = await postJson<{ value: string | null; realValue: string | null; isShared: boolean; legacyEscapingChangesValue: boolean }>(env.urls.values);
        if (result.ok && result.data) {
            if (!env.isLocked) {
                reset(result.data.value);
            }
            resolvedValue = result.data.realValue;
            referencesShared = result.data.isShared;
            legacyEscaping = result.data.legacyEscapingChangesValue;
        }
        valuesLoaded = true;
    }

    async function copyValue(): Promise<string | null> {
        const result = await postJson<{ value: string | null }>(env.urls.copy, {}, { quiet: true });
        return result.data?.value ?? null;
    }

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        busy = 'submit';
        const result = await postJson<{ saved?: boolean; key?: string; value?: string | null }>(env.urls.update, {
            key: form.key,
            comment: form.comment === '' ? null : form.comment,
            value: env.isLocked ? null : form.value,
            newLockedValue: env.isLocked && form.newLockedValue !== '' ? form.newLockedValue : null,
            is_multiline: form.isMultiline === 'true',
            is_literal: form.isLiteral === 'true',
            is_buildtime: form.isBuildtime === 'true',
            is_runtime: form.isRuntime === 'true',
        });
        busy = null;
        errors = result.errors;
        if (result.data?.saved) {
            open = false;
            onchanged?.();
        } else if (result.data) {
            if (typeof result.data.key === 'string') {
                form.key = result.data.key;
            }
            if (result.data.value !== undefined && !env.isLocked) {
                form.value = result.data.value ?? '';
            }
        }
    }

    async function action(name: 'lock' | 'delete' | 'useComposeDefault'): Promise<true> {
        const url = env.urls[name];
        if (!url) {
            return true;
        }
        busy = name;
        const result = await postJson<{ deleted?: boolean }>(url);
        busy = null;
        if (result.ok) {
            if (name !== 'lock') {
                open = false;
            }
            onchanged?.();
        }
        return true;
    }
</script>

<div class="env-table-item" data-env-key={env.key} {style}>
    <div class={['data-table-row', isShared ? 'env-table-grid-shared' : 'env-table-grid', !isShared && !showEnvironmentType && 'env-table-grid-no-type']}>
        <div class="flex min-w-0 items-center gap-2">
            {#if env.isLocked}
                <svg class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                    <g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2">
                        <path d="M5 13a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2v-6z" />
                        <path d="M11 16a1 1 0 1 0 2 0a1 1 0 0 0-2 0m-3-5V7a4 4 0 1 1 8 0v4" />
                    </g>
                </svg>
            {/if}
            <button type="button" data-env-name-trigger title={env.key} onclick={openEditor}
                class="env-key-label min-w-0 truncate text-left font-mono text-[13px] text-black dark:text-fg">
                {env.key}
            </button>
            {#if !isShared && env.comment}
                <Helper helper={env.comment} />
            {/if}
            {#if env.isReallyRequired}
                <span class="table-badge table-badge-danger shrink-0">Required</span>
            {/if}
            {#if env.composeInfo}
                <span class="table-badge shrink-0" title="Used by Compose services: {env.composeInfo.services.join(', ')}">Used by Compose</span>
            {/if}
        </div>
        {#if !isShared}
            <FlagCell on={env.isMagic} class="env-managed-desktop" />
        {/if}
        {#if showEnvironmentType}
            <div class="env-type-desktop text-[13px] text-neutral-500 dark:text-fg-dim">{scopeLabel}</div>
        {/if}
        {#if isShared}
            <div class="min-w-0 truncate text-[13px] text-neutral-500 dark:text-fg-dim" title={env.comment || undefined}>
                {env.comment || '-'}
            </div>
            <FlagCell on={env.isMultiline} />
        {:else}
            <FlagCell on={env.isLiteral} />
            <FlagCell on={env.isMultiline} />
            <FlagCell on={env.isBuildtime && !env.isRedisCredential} />
            <FlagCell on={env.isRuntime && !env.isRedisCredential} />
        {/if}
        <div class="flex items-center justify-end gap-0.5 justify-self-end">
            {#if env.connectLink}
                <a href={env.connectLink} class="icon-button shrink-0" title="Connect {env.key} to resources" aria-label="Connect {env.key} to resources">
                    <Reicon name="link" class="size-3.5" />
                </a>
            {/if}
            {#if !env.isLocked && !env.isValueHidden}
                <CopyButton value={copyValue} label="Copy value" />
            {/if}
            <ModalInput bind:open title="Edit environment variable" closeOutside={false} contentClicks={false}>
                {#snippet content()}
                    <button type="button" data-env-settings-trigger class="icon-button shrink-0" title="Edit environment variable"
                        aria-label="Edit environment variable" onclick={openEditor}>
                        <Reicon name="settings" class="size-3.5" />
                    </button>
                {/snippet}
                {#if open}
                    {@render editor()}
                {/if}
            </ModalInput>
        </div>
    </div>
</div>

{#snippet editor()}
    <form onsubmit={submit} class="flex w-full flex-col gap-4">
        <div class="grid items-end gap-4 sm:grid-cols-2">
            <Input id="key" label="Name" required={env.isRedisCredential} bind:value={form.key} error={errors.key}
                disabled={!canEditValue || env.isRedisCredential || env.composeInfo !== null} />
            <Input id="comment" label="Comment" placeholder="Optional note" maxlength={256} bind:value={form.comment} error={errors.comment}
                helper="Add a note to document what this environment variable is used for." disabled={!env.canUpdate} />
        </div>

        <div>
            {#if env.isValueHidden}
                <div class="w-full">
                    <label for="env-{env.id}-hidden-value" class="mb-1 flex items-center gap-1 text-sm font-medium">Value</label>
                    <input id="env-{env.id}-hidden-value" disabled type="text" value="Hidden (only admins can view)"
                        class="input w-full italic !text-neutral-500 dark:!text-neutral-500" />
                </div>
            {:else if env.isLocked}
                <Input id="newLockedValue" type="password" label="Value" copyable={false} bind:value={form.newLockedValue}
                    error={errors.newLockedValue} placeholder="Hidden after locking. Enter a new value to replace it."
                    helper="The locked value cannot be shown. Leave this empty to keep it." disabled={!env.canUpdate || env.isMagic} />
            {:else if form.isMultiline === 'true'}
                <div class="w-full">
                    <!-- svelte-ignore a11y_label_has_associated_control -->
                    <label class="mb-1 flex items-center gap-1 text-sm font-medium">
                        Value
                        {#if env.isRedisCredential}<Highlighted text="*" />{/if}
                    </label>
                    {#if !valuesLoaded}
                        <div class="input flex min-h-24 w-full items-start py-2 text-neutral-500 dark:text-fg-dim" aria-busy="true">
                            <Loading text="Loading value..." />
                        </div>
                    {:else}
                        <Textarea id="value" class="font-sans" required={env.isRedisCredential} bind:value={form.value} error={errors.value}
                            disabled={!canEditValue || !env.canManageEnvironment} spellcheck />
                    {/if}
                </div>
            {:else}
                <div class="w-full">
                    <!-- svelte-ignore a11y_label_has_associated_control -->
                    <label class="mb-1 flex items-center gap-1 text-sm font-medium">
                        Value
                        {#if env.isRedisCredential}<Highlighted text="*" />{/if}
                    </label>
                    <div class="relative">
                        {#if !valuesLoaded}
                            <div class="input input-with-password-toggle flex w-full items-center text-neutral-500 dark:text-fg-dim" aria-busy="true">
                                <Loading text="Loading value..." />
                            </div>
                        {:else}
                            <EnvVarInput id="value" ariaLabel="Value" type="password" bind:value={form.value} error={errors.value}
                                required={env.isRedisCredential} disabled={!canEditValue || !env.canManageEnvironment}
                                placeholder={env.composeInfo?.default ?? null} autocomplete={isShared ? null : autocomplete} />
                        {/if}
                    </div>
                </div>
            {/if}
            {#if !isShared && !env.isValueHidden && !env.isLocked && form.isMultiline !== 'true'}
                <div class="mt-1.5 text-xs text-neutral-500 dark:text-fg-faint">
                    Tip: Type <span class="font-mono text-coollabs dark:text-brand-light">{'{{'}</span> to reference
                    a shared environment variable
                </div>
            {/if}
        </div>

        {#if legacyEscaping}
            <Callout type="warning" title="Old escaping">
                This variable was saved before Coolify passed exact values, so the container gets a
                changed value (for example, with extra backslashes or quotes). To pass the exact value,
                delete this variable and add it again, then restart. If a database already uses this
                value as a password, update the password in the database too.
            </Callout>
        {/if}

        {#if referencesShared}
            <Input id="real_value" type="password" label="Resolved value" value={resolvedValue ?? ''} disabled />
        {/if}
        {#if env.composeInfo}
            <Callout type="info" title="Used by Docker Compose">
                Used by: {env.composeInfo.services.join(', ')}.
                {#if env.composeInfo.default !== null}
                    Compose default: <span class="font-mono">{env.composeInfo.default}</span>.
                {/if}
                {#if env.composeInfo.default !== null && !env.composeInfo.required && canEditValue && env.urls.useComposeDefault}
                    <Button loading={busy === 'useComposeDefault'} onclick={() => action('useComposeDefault')}>Use Compose default</Button>
                {/if}
                {#if env.composeInfo.required}
                    Compose requires this variable to have a value.
                {/if}
            </Callout>
        {/if}

        {#if showValueType || showResourceFlags}
            <div class="grid gap-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07] sm:grid-cols-2">
                {#if showValueType}
                    <Listbox id="env-{env.id}-is_multiline" label="Value type" bind:value={form.isMultiline} disabled={!env.canUpdate}
                        options={[{ value: 'false', label: 'Single line' }, { value: 'true', label: 'Multiline' }]} />
                {/if}
                {#if showResourceFlags}
                    <Listbox id="env-{env.id}-is_literal" label="Interpolation" bind:value={form.isLiteral} helper={LITERAL_HELPER} disabled={!env.canUpdate}
                        options={[{ value: 'false', label: 'Interpolate $VARIABLES' }, { value: 'true', label: 'Literal (keep $ characters as-is)' }]} />
                    <Listbox id="env-{env.id}-is_buildtime" label="Build time" bind:value={form.isBuildtime} helper={buildtimeHelper} disabled={!env.canUpdate}
                        options={[{ value: 'true', label: 'Available during build (a change needs a rebuild)' }, { value: 'false', label: 'Not available during build' }]} />
                    <Listbox id="env-{env.id}-is_runtime" label="Runtime" bind:value={form.isRuntime} disabled={!env.canUpdate}
                        helper="Make this variable available in the running container at runtime."
                        options={[{ value: 'true', label: 'Available in the container' }, { value: 'false', label: 'Not available in the container' }]} />
                {/if}
            </div>
        {/if}

        {#if !isShared}
            <EnvVarWarning {problematicVariables} key={form.key} value={form.value} isBuildtime={form.isBuildtime === 'true'} />
        {/if}

        {#if env.canUpdate || env.canDelete}
            <div class="flex flex-wrap items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                <div data-environment-variable-delete-action>
                    {#if env.canDelete && !env.isMagic}
                        <ModalConfirmation title="Confirm Environment Variable Deletion?" isErrorButton buttonTitle="Delete"
                            actions={['The selected environment variable will be permanently deleted.']}
                            confirmationText={env.key}
                            confirmationLabel="Please confirm the execution of the actions by entering the Environment Variable Name below"
                            shortConfirmationLabel="Environment Variable Name" confirmWithPassword={false}
                            step2ButtonText="Permanently Delete" onsubmit={() => action('delete')} />
                    {/if}
                </div>
                <div class="ml-auto flex flex-wrap gap-2" data-environment-variable-update-actions>
                    {#if env.connectLink}
                        <a href={env.connectLink} class="button" title="Add this variable to resources, and see which resources use it">
                            <Reicon name="link" class="size-3.5" />
                            Connect to resources
                        </a>
                    {/if}
                    {#if env.canUpdate && !env.isLocked && !env.isMagic}
                        <ModalConfirmation title="Lock Environment Variable?" buttonTitle="Lock"
                            actions={['The value will be hidden. You cannot see or copy it again.', 'You can still replace the value with a new one, but you cannot unlock the variable.']}
                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Lock" onsubmit={() => action('lock')} />
                    {/if}
                    {#if env.canUpdate && !env.isMagic}
                        <Button type="submit" isHighlighted disabled={!dirty} loading={busy === 'submit'}>Update variable</Button>
                    {/if}
                </div>
            </div>
        {/if}
    </form>
{/snippet}
