<script lang="ts">
    // components/forms/env-var-input.blade.php (App\View\Components\Forms\EnvVarInput): a value input that suggests
    // {{ scope.KEY }} references of shared variables (team, project, environment, server) and of the linked secret
    // manager (vault, keys fetched from autocomplete.vaultKeysUrl on first use), with the eye button for passwords and
    // the "starts or ends with a space" hint.
    //
    // Props:
    //   value         bindable string (wire:model)
    //   id            the field name (Blade id); the element id is "{id}-{uid}"
    //   label         optional label; required adds the "*"
    //   helper        helper next to the label (text, or a snippet for text with markup)
    //   type          'text' | 'password' (password: eye button that shows the value)
    //   placeholder, required, disabled, readonly, ariaLabel, error (the validation message)
    //   autocomplete  EnvVarAutocomplete (types.ts), or null for no suggestions (shared variable forms)
    import Helper from '@/components/ui/Helper.svelte';
    import { tick, type Snippet } from 'svelte';
    import Highlighted from '@/components/ui/Highlighted.svelte';
    import FieldError from '@/components/ui/FieldError.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { onSuccessToast } from '@/lib/toast';
    import { submitJson } from '@/lib/http';
    import type { EnvVarAutocomplete } from './types';

    let {
        value = $bindable(''),
        id = 'value',
        label = null,
        helper = null,
        type = 'text',
        placeholder = null,
        required = false,
        disabled = false,
        readonly = false,
        ariaLabel = null,
        error = null,
        autocomplete = null,
    }: {
        value?: string | null;
        id?: string;
        label?: string | null;
        helper?: string | Snippet | null;
        type?: 'text' | 'password';
        placeholder?: string | null;
        required?: boolean;
        disabled?: boolean;
        readonly?: boolean;
        ariaLabel?: string | null;
        error?: string | null;
        autocomplete?: EnvVarAutocomplete | null;
    } = $props();

    type Suggestion = { type: 'scope' | 'variable'; value: string; display: string };

    const uid = $props.id();
    const htmlId = $derived(`${id}-${uid}`);
    let input = $state<HTMLInputElement>();
    let suggestionList = $state<HTMLDivElement>();
    let revealed = $state(false);
    // @success.window="type = 'password'": a saved secret is masked again.
    $effect(() => onSuccessToast(() => (revealed = false)));
    let showDropdown = $state(false);
    let suggestions = $state<Suggestion[]>([]);
    let selectedIndex = $state(0);
    let cursorPosition = 0;
    let currentScope = $state<string | null>(null);
    let vaultKeys = $state<string[] | undefined>(undefined);
    let vaultKeysLoading = $state(false);

    const hasEdgeSpace = $derived(/^\s|\s$/.test(value ?? ''));
    // A password field makes Chrome treat the variable editor as a login form.
    const masked = $derived(type === 'password' && !revealed);
    const supportsMask = CSS.supports('-webkit-text-security', 'disc');

    function scopeVariables(scope: string): string[] | undefined {
        if (scope === 'vault') {
            return vaultKeys;
        }
        return autocomplete?.availableVars[scope as keyof EnvVarAutocomplete['availableVars']];
    }

    const availableScopes = $derived.by(() => {
        if (!autocomplete) {
            return [] as string[];
        }
        const scopes = (['team', 'project', 'environment', 'server'] as const).filter((scope) => (autocomplete.availableVars[scope] ?? []).length > 0) as string[];
        if (autocomplete.hasVaultSource) {
            scopes.push('vault');
        }
        return scopes;
    });

    async function loadVaultKeys(): Promise<void> {
        if (vaultKeysLoading || !autocomplete?.vaultKeysUrl) {
            return;
        }
        vaultKeysLoading = true;
        const body = await submitJson<{ keys?: string[] }>(autocomplete.vaultKeysUrl, {}, { quiet: true });
        vaultKeysLoading = false;
        if (body.ok) {
            vaultKeys = body.body?.keys ?? [];
            handleInput();
        }
    }

    function handleInput(): void {
        if (!input) {
            return;
        }
        const text = input.value || '';
        cursorPosition = input.selectionStart || 0;
        const before = text.substring(0, cursorPosition);
        const lastBraceIndex = before.lastIndexOf('{{');
        if (lastBraceIndex === -1 || (lastBraceIndex > 0 && before[lastBraceIndex - 1] === '{')) {
            showDropdown = false;
            return;
        }
        const afterBrace = before.substring(lastBraceIndex);
        if (afterBrace.includes('}}')) {
            showDropdown = false;
            return;
        }
        const content = afterBrace.substring(2).trim();
        if (content === '') {
            currentScope = null;
            if (availableScopes.length === 0) {
                showDropdown = false;
                return;
            }
            suggestions = availableScopes.map((scope) => ({ type: 'scope', value: scope, display: scope }));
            selectedIndex = 0;
            showDropdown = true;
        } else if (content.includes('.')) {
            const [scope, partial] = content.split('.');
            if (!availableScopes.includes(scope)) {
                showDropdown = false;
                return;
            }
            currentScope = scope;
            if (scope === 'vault' && vaultKeys === undefined) {
                loadVaultKeys();
                suggestions = [];
                showDropdown = true;
                return;
            }
            const scopeVars = scopeVariables(scope) ?? [];
            const filtered = scopeVars.filter((name) => name.toLowerCase().includes((partial || '').toLowerCase()));
            if (filtered.length === 0 && scopeVars.length === 0) {
                suggestions = [];
                showDropdown = true;
            } else {
                suggestions = filtered.map((name) => ({ type: 'variable', value: name, display: `${scope}.${name}` }));
                selectedIndex = 0;
                showDropdown = filtered.length > 0;
            }
        } else {
            currentScope = null;
            const filtered = availableScopes.filter((scope) => scope.toLowerCase().includes(content.toLowerCase()));
            suggestions = filtered.map((scope) => ({ type: 'scope', value: scope, display: scope }));
            selectedIndex = 0;
            showDropdown = filtered.length > 0;
        }
    }

    function selectSuggestion(suggestion: Suggestion): void {
        if (!input) {
            return;
        }
        const text = input.value || '';
        const before = text.substring(0, cursorPosition);
        const after = text.substring(cursorPosition);
        const lastBraceIndex = before.lastIndexOf('{{');
        const field = input;
        if (suggestion.type === 'scope') {
            value = `${text.substring(0, lastBraceIndex)}{{ ${suggestion.value}.${after}`;
            cursorPosition = lastBraceIndex + 3 + suggestion.value.length + 1;
            requestAnimationFrame(() => {
                field.setSelectionRange(cursorPosition, cursorPosition);
                field.focus();
                handleInput();
            });
        } else {
            value = `${text.substring(0, lastBraceIndex)}{{ ${suggestion.display} }}${after}`;
            cursorPosition = lastBraceIndex + 3 + suggestion.display.length + 3;
            showDropdown = false;
            selectedIndex = 0;
            requestAnimationFrame(() => {
                field.setSelectionRange(cursorPosition, cursorPosition);
                field.focus();
            });
        }
    }

    /** $nextTick scrollIntoView of the Blade: the arrow keys keep the selected suggestion in view. */
    async function scrollToSelected(): Promise<void> {
        await tick();
        suggestionList?.querySelector('[aria-selected="true"]')?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }

    function handleKeydown(event: KeyboardEvent): void {
        if (!showDropdown || suggestions.length === 0) {
            return;
        }
        if (event.key === 'ArrowDown') {
            event.preventDefault();
            selectedIndex = (selectedIndex + 1) % suggestions.length;
            void scrollToSelected();
        } else if (event.key === 'ArrowUp') {
            event.preventDefault();
            selectedIndex = selectedIndex <= 0 ? suggestions.length - 1 : selectedIndex - 1;
            void scrollToSelected();
        } else if (event.key === 'Enter') {
            event.preventDefault();
            if (suggestions[selectedIndex]) {
                selectSuggestion(suggestions[selectedIndex]);
            }
        } else if (event.key === 'Escape') {
            showDropdown = false;
        }
    }

    function scopeUrl(scope: string): string {
        const urls = autocomplete?.scopeUrls;
        return (urls?.[scope as keyof typeof urls] ?? urls?.default) || '#';
    }
</script>

<div class="w-full">
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={htmlId} class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="{htmlId}-label">{label}</span>
                {#if required}
                    <Highlighted text="*" />
                {/if}
            </label>
            {#if helper}
                <Helper {helper} />
            {/if}
        </div>
    {/if}

    <div class="relative" use:clickOutside={() => (showDropdown = false)}>
        <input bind:this={input} bind:value autocomplete="off" spellcheck="false" autocapitalize="off"
            type={masked && !supportsMask ? 'password' : 'text'}
            class={['input', type === 'password' && 'input-with-password-toggle', masked && 'input-masked', !masked && !disabled && 'truncate']}
            {required} {readonly} {disabled} id={htmlId} name={id} placeholder={placeholder ?? ''}
            aria-labelledby={label ? `${htmlId}-label` : undefined} aria-label={ariaLabel ?? undefined}
            oninput={handleInput} onkeydown={handleKeydown} onclick={handleInput} />

        {#if type === 'password'}
            <button type="button" onclick={() => (revealed = !revealed)}
                class="password-toggle flex absolute inset-y-0 right-0 z-10 items-center pr-2 cursor-pointer text-neutral-500 hover:text-black dark:text-neutral-400 dark:hover:text-white"
                aria-label="Toggle password visibility">
                <Reicon name={revealed ? 'eye-off2' : 'eye'} class="size-[18px]" />
            </button>
        {/if}

        {#if showDropdown}
            <div class="listbox-panel top-full! z-[60]! mt-1! w-full! min-w-0! max-w-full!" role="listbox">
                {#if suggestions.length === 0 && currentScope === 'vault'}
                    <div class="px-2 py-2 text-sm text-neutral-500 dark:text-fg-dim">
                        {vaultKeysLoading ? 'Loading keys from the secret manager…' : 'No matching keys in the secret manager.'}
                    </div>
                {:else if suggestions.length === 0 && currentScope}
                    <div class="px-2 py-2 text-sm text-neutral-500 dark:text-fg-dim">
                        <div>No shared variables found in <span class="font-semibold">{currentScope}</span> scope.</div>
                        <a href={scopeUrl(currentScope)} class="mt-1 inline-block text-xs text-coollabs hover:underline dark:text-brand-light"
                            target="_blank">
                            Add {currentScope} variables →
                        </a>
                    </div>
                {/if}
                {#if suggestions.length > 0}
                    <div bind:this={suggestionList} class="max-h-48 overflow-y-auto" style="scrollbar-width: thin;">
                        {#each suggestions as suggestion, index (index)}
                            <!-- svelte-ignore a11y_click_events_have_key_events -->
                            <div onclick={() => selectSuggestion(suggestion)}
                                class={['listbox-option justify-start! gap-2.5!', index === selectedIndex && 'bg-neutral-100 dark:bg-white/[0.08]']}
                                role="option" tabindex="-1" aria-selected={index === selectedIndex}>
                                {#if suggestion.type === 'scope'}
                                    <span class="rounded-md border border-warning/25 bg-warning/10 px-1.5 py-0.5 text-[10px] font-semibold tracking-wide text-warning">SCOPE</span>
                                {:else}
                                    <span class="rounded-md border border-emerald-500/25 bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-semibold tracking-wide text-emerald-600 dark:text-emerald-400">VAR</span>
                                {/if}
                                <span class="min-w-0 truncate font-mono text-sm">{suggestion.display}</span>
                            </div>
                        {/each}
                    </div>
                {/if}
            </div>
        {/if}
    </div>

    {#if hasEdgeSpace}
        <p class="mt-1 text-xs text-warning">The value starts or ends with a space. Coolify keeps the space.</p>
    {/if}
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>
