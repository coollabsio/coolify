<script lang="ts">
    // livewire/security/api-tokens.blade.php (Livewire\Security\ApiTokens): the issued tokens, the create and edit
    // dialogs (components/security/ApiTokenFields.svelte), and "Copy your token". The plaintext token comes only in
    // the JSON answer of create or roll and lives only in `issuedToken` until the dialog closes.
    import { router } from '@inertiajs/svelte';
    import ApiTokenFields, { type ApiTokenCanUse, type ApiTokenFormValues, type ScopeOption } from '@/components/security/ApiTokenFields.svelte';
    import { postAction } from '@/components/security/api';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { toast } from '@/lib/toast';

    type EditValues = ApiTokenFormValues & { id: number; keepLabel: string };
    type TokenRow = {
        id: number;
        name: string;
        isPaused: boolean;
        abilities: string[];
        scopes: { type: string; label: string }[] | null;
        scopesKey: string;
        scopeSummary: string | null;
        lastUsed: string;
        createdAt: string;
        expires: string | null;
        isOwn: boolean;
        editValues: EditValues;
        search: string;
        urls: { update: string; pause: string; roll: string; revoke: string };
    };

    let { securityLayout, apiDisabled, canCreate, canUse, expirationOptions, scopeOptions, scopeLabels, tokens, urls }: {
        securityLayout: SecurityLayoutData;
        apiDisabled: { isInstanceAdmin: boolean; settingsUrl: string } | null;
        canCreate: boolean;
        canUse: ApiTokenCanUse;
        expirationOptions: ListboxOption[];
        scopeOptions: ScopeOption[];
        scopeLabels: Record<string, string>;
        tokens: TokenRow[];
        urls: { store: string };
    } = $props();

    const KEEP_EXPIRY = 'keep';

    function emptyForm(): ApiTokenFormValues {
        return { description: '', expiresInDays: '30', permissions: ['read'], scopeMode: canUse.teamScope ? 'team' : 'selected', selectedScopes: [] };
    }

    // Search and pagination (the Alpine data of the token list).
    let search = $state('');
    let searchInput = $state('');
    let page = $state(1);
    let perPage = $state(10);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    function onSearchInput(): void {
        page = 1;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = searchInput), 150);
    }

    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        search = '';
        page = 1;
    }

    const filteredTokens = $derived.by(() => {
        const query = search.trim().toLowerCase();

        return query ? tokens.filter((token) => token.search.includes(query)) : tokens;
    });
    const lastPage = $derived(Math.max(1, Math.ceil(filteredTokens.length / perPage)));
    const firstVisibleRow = $derived(filteredTokens.length === 0 ? 0 : (page - 1) * perPage + 1);
    const lastVisibleRow = $derived(Math.min(page * perPage, filteredTokens.length));
    const visibleIds = $derived(new Set(filteredTokens.slice((page - 1) * perPage, page * perPage).map((token) => token.id)));

    function goToPage(next: number): void {
        page = Math.min(Math.max(next, 1), lastPage);
    }

    function abilityClass(ability: string): string {
        if (['root', 'delete'].includes(ability)) {
            return 'border-error/20 bg-error/10 text-error';
        }
        if (['write', 'write:sensitive'].includes(ability)) {
            return 'border-warning/20 bg-warning/10 text-warning';
        }
        if (ability === 'deploy') {
            return 'border-coollabs/20 bg-coollabs/10 text-coollabs dark:border-brand-light/20 dark:bg-brand/15 dark:text-brand-light';
        }

        return 'border-neutral-200 bg-neutral-100 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.06] dark:text-fg-dim';
    }

    let accessOf = $state<TokenRow | null>(null);
    let accessOpen = $state(false);

    // The create and edit dialogs.
    let createOpen = $state(false);
    let createValues = $state<ApiTokenFormValues>(emptyForm());
    let editOpen = $state(false);
    let editing = $state<EditValues | null>(null);
    let editValues = $state<ApiTokenFormValues>(emptyForm());
    let saving = $state(false);
    const editExpiryOptions = $derived([{ value: KEEP_EXPIRY, label: editing?.keepLabel ?? 'Keep current' }, ...expirationOptions]);

    let issuedToken = $state<string | null>(null);
    let issuedOpen = $state(false);

    $effect(() => {
        if (!issuedOpen) {
            issuedToken = null;
        }
    });

    function showIssuedToken(token: string): void {
        issuedToken = token;
        issuedOpen = true;
    }

    function openEdit(token: TokenRow): void {
        editing = token.editValues;
        editValues = {
            description: token.editValues.description,
            expiresInDays: KEEP_EXPIRY,
            permissions: [...token.editValues.permissions],
            scopeMode: token.editValues.scopeMode,
            selectedScopes: [...token.editValues.selectedScopes],
        };
        editOpen = true;
    }

    /**
     * Posts a form as JSON. Like handleError() of the Livewire component, a validation failure shows one error toast
     * ("… (and 1 more error)") instead of field errors.
     */
    async function send(url: string, values: ApiTokenFormValues): Promise<Record<string, unknown> | null> {
        const response = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify(values),
        });
        const body = (await response.json().catch(() => ({}))) as Record<string, unknown> & {
            message?: string;
            failed?: boolean;
            toast?: { type: 'success' | 'error'; title: string; description?: string };
        };
        if (!response.ok) {
            toast('error', 'Error', body.message ?? 'Something went wrong.');

            return null;
        }
        if (body.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description);
        }

        return body.failed ? null : body;
    }

    async function createToken(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (saving) {
            return;
        }
        saving = true;
        try {
            const body = await send(urls.store, createValues);
            if (body && typeof body.token === 'string') {
                createOpen = false;
                createValues = emptyForm();
                showIssuedToken(body.token);
                router.reload({ only: ['tokens'] });
            }
        } finally {
            saving = false;
        }
    }

    async function updateToken(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const token = tokens.find((row) => row.id === editing?.id);
        if (saving || !token) {
            return;
        }
        saving = true;
        try {
            if (await send(token.urls.update, editValues)) {
                editOpen = false;
                router.reload({ only: ['tokens', 'scopeLabels'] });
            }
        } finally {
            saving = false;
        }
    }

    async function setPaused(token: TokenRow, paused: boolean): Promise<void> {
        const body = await postAction(token.urls.pause, { paused }).catch(() => null);
        if (body && !body.failed) {
            router.reload({ only: ['tokens'] });
        }
    }

    async function roll(token: TokenRow): Promise<true> {
        const body = await postAction(token.urls.roll);
        if (typeof body.token === 'string') {
            showIssuedToken(body.token);
            router.reload({ only: ['tokens'] });
        }

        return true;
    }

    async function revoke(token: TokenRow): Promise<true> {
        const body = await postAction(token.urls.revoke);
        if (!body.failed) {
            router.reload({ only: ['tokens'] });
        }

        return true;
    }
</script>

<SecurityLayout {securityLayout}>
    <div class="application-settings-form flex flex-col gap-6">
        {#if apiDisabled}
            <Callout type="warning" title="API access is turned off">
                REST API requests are rejected. Tokens still authenticate the MCP endpoint when the MCP server is enabled.
                {#if apiDisabled.isInstanceAdmin}
                    <div class="mt-2">
                        <AppLink href={apiDisabled.settingsUrl} class="button">Enable API access</AppLink>
                    </div>
                {:else}
                    Ask an instance admin to enable API access.
                {/if}
            </Callout>
        {/if}

        <SettingsSection title="Issued tokens" flush>
            {#snippet actions()}
                {#if canCreate}
                    <button type="button" class="button button-highlighted" onclick={() => (createOpen = true)}>
                        <Reicon name="plus" class="size-3.5" />
                        New token
                    </button>
                {/if}
            {/snippet}
            <div>
                {#if tokens.length > 1}
                    <div class="flex items-center gap-2 border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                        <div class="relative w-full max-w-sm">
                            <Reicon name="search"
                                class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                            <input bind:value={searchInput} oninput={onSearchInput} type="search"
                                placeholder="Search tokens" aria-label="Search tokens"
                                class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                            {#if searchInput}
                                <button onclick={clearSearch} type="button"
                                    class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                                    aria-label="Clear search">
                                    <Reicon name="x" class="size-3" />
                                </button>
                            {/if}
                        </div>
                        <Helper label="Search help"
                            helper="Search by token name, ability, or the name of a project, environment, or resource that the token can use." />
                    </div>
                {/if}

                {#if tokens.length === 0}
                    <div class="p-4">
                        <Empty title="No API tokens" description="Create a token when an external client needs access." iconName="keys" size="sm" />
                    </div>
                {:else}
                    <div class="data-table" style:display={filteredTokens.length > 0 ? null : 'none'}>
                        <div class="data-table-header api-tokens-table-grid">
                            <span>Description</span>
                            <span>Permissions</span>
                            <span>Last used</span>
                            <span>Created</span>
                            <span>Expires</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each tokens as token (token.id)}
                            <div style:display={visibleIds.has(token.id) ? null : 'none'}
                                class="data-table-row api-tokens-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                <div class="min-w-0">
                                    <div class="flex min-w-0 items-center gap-1.5">
                                        <span class="truncate text-[12px] font-medium text-black dark:text-fg">{token.name}</span>
                                        {#if token.isPaused}
                                            <StatusBadge label="Paused" type="warning" size="sm" />
                                        {/if}
                                    </div>
                                    <div class="truncate text-[11px] text-neutral-500 dark:text-fg-dim">
                                        {#if token.scopes === null}
                                            All resources in the team
                                        {:else}
                                            <button type="button" onclick={() => { accessOf = token; accessOpen = true; }}
                                                class="max-w-full truncate underline decoration-dotted underline-offset-2 hover:text-black dark:hover:text-fg">
                                                {token.scopeSummary}
                                            </button>
                                        {/if}
                                    </div>
                                </div>
                                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                    {#each token.abilities as ability (ability)}
                                        <span class={['inline-flex min-h-5 items-center rounded-md border px-2 py-0.5 text-[10px] font-medium', abilityClass(ability)]}>{ability}</span>
                                    {/each}
                                </div>
                                <div class="text-[11px] text-neutral-500 dark:text-fg-dim">{token.lastUsed}</div>
                                <div class="text-[11px] text-neutral-500 dark:text-fg-dim">{token.createdAt}</div>
                                <div class="text-[11px] text-neutral-500 dark:text-fg-dim">
                                    {#if token.expires === null}
                                        <StatusBadge label="Expired" type="error" size="sm" />
                                    {:else}
                                        {token.expires}
                                    {/if}
                                </div>
                                <div class="flex items-center justify-end gap-1">
                                    {#if token.isOwn}
                                        <RowActions label="Actions for {token.name}">
                                            <RowAction onclick={() => openEdit(token)}>Edit</RowAction>
                                            <RowAction onclick={() => setPaused(token, !token.isPaused)}>{token.isPaused ? 'Resume' : 'Pause'}</RowAction>
                                            <ModalConfirmation title="Roll API Token?" buttonFullWidth onsubmit={() => roll(token)}
                                                actions={[
                                                    'A new secret replaces this token. The current secret stops working at once.',
                                                    'The description, permissions, scopes, and expiry do not change.',
                                                ]}
                                                confirmationText={token.name}
                                                confirmationLabel="Enter the token description to confirm"
                                                shortConfirmationLabel="Token description"
                                                confirmWithPassword={false} step2ButtonText="Roll token">
                                                {#snippet trigger()}
                                                    <RowAction>Roll</RowAction>
                                                {/snippet}
                                            </ModalConfirmation>
                                            {#snippet danger()}
                                                <ModalConfirmation title="Confirm API Token Revocation?" buttonFullWidth onsubmit={() => revoke(token)}
                                                    actions={['This API token will be permanently revoked.']}
                                                    confirmationText={token.name}
                                                    confirmationLabel="Enter the token description to confirm"
                                                    shortConfirmationLabel="Token description"
                                                    confirmWithPassword={false} step2ButtonText="Revoke token">
                                                    {#snippet trigger()}
                                                        <RowAction>Revoke</RowAction>
                                                    {/snippet}
                                                </ModalConfirmation>
                                            {/snippet}
                                        </RowActions>
                                    {/if}
                                </div>
                            </div>
                        {/each}
                    </div>

                    <div class="p-4" style:display={filteredTokens.length === 0 ? null : 'none'}>
                        <Empty size="sm" title="No matching tokens" description="Try a different description or permission." />
                    </div>

                    <ClientPagination total={filteredTokens.length} show={filteredTokens.length > 0}
                        summary="{firstVisibleRow}-{lastVisibleRow} of {filteredTokens.length}"
                        bind:page totalPages={lastPage} storageKey="coolify.page-size.api-tokens"
                        onpagesize={(size) => { perPage = size; goToPage(page); }} />
                {/if}
            </div>
        </SettingsSection>
    </div>

    <Modal title={accessOf ? `Access of ${accessOf.name}` : ''} subtitle="This token can use only these projects, environments, and resources."
        bind:open={accessOpen}>
        {#if accessOf?.scopes}
            <div class="divide-y divide-neutral-200 rounded-md border border-neutral-200 dark:divide-white/[0.06] dark:border-white/[0.08]">
                {#each accessOf.scopes as scope, index (index)}
                    <div class="flex min-h-8 items-center gap-3 px-3 py-1.5 text-[12px]">
                        <span class="w-20 shrink-0 text-[11px] capitalize text-neutral-500 dark:text-fg-dim">{scope.type}</span>
                        <span class="min-w-0 flex-1 break-words text-black dark:text-fg">{scope.label}</span>
                    </div>
                {/each}
            </div>
        {/if}
    </Modal>

    {#if canCreate}
        <Modal title="New API token" bind:open={createOpen} closeOutside={false}>
            <form onsubmit={createToken} id="api-token-create-form" class="lg:w-3xl">
                <ApiTokenFields bind:values={createValues} idPrefix="form" expiryOptions={expirationOptions}
                    {scopeOptions} {scopeLabels} {canUse} />
            </form>

            {#snippet footer()}
                <Button onclick={() => (createOpen = false)}>Cancel</Button>
                <Button isHighlighted type="submit" form="api-token-create-form" disabled={saving}>Create token</Button>
            {/snippet}
        </Modal>

        <Modal title="Edit API token" bind:open={editOpen} closeOutside={false}>
            <form onsubmit={updateToken} id="api-token-edit-form" class="lg:w-3xl">
                <p class="mb-4 text-[12px] text-neutral-500 dark:text-fg-dim">
                    The token value does not change. Clients that use it get the new access on their next request.
                </p>
                <ApiTokenFields bind:values={editValues} idPrefix="editForm" expiryOptions={editExpiryOptions}
                    {scopeOptions} {scopeLabels} {canUse} />
            </form>

            {#snippet footer()}
                <Button onclick={() => (editOpen = false)}>Cancel</Button>
                <Button isHighlighted type="submit" form="api-token-edit-form" disabled={saving}>Save changes</Button>
            {/snippet}
        </Modal>
    {/if}

    <Modal title="Copy your token" bind:open={issuedOpen} closeOutside={false}>
        <div class="flex flex-col gap-3 lg:w-2xl">
            <p class="text-sm text-neutral-500 dark:text-fg-dim">
                Copy the token now. It is not shown again after you close this window.
            </p>
            <div class="relative">
                <input type="text" value={issuedToken ?? ''} readonly onfocus={(event) => event.currentTarget.select()}
                    class="input w-full pr-12! font-mono text-[12px] text-black dark:text-fg">
                <CopyButton value={() => issuedToken} label="Copy token" class="absolute top-1/2 right-2 -translate-y-1/2" />
            </div>
        </div>

        {#snippet footer()}
            <Button isHighlighted onclick={() => (issuedOpen = false)}>Done</Button>
        {/snippet}
    </Modal>
</SecurityLayout>
