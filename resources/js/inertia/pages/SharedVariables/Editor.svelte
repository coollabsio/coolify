<script lang="ts">
    // components/shared-variables/editor.blade.php for livewire/shared-variables/{team/index,project/show,
    // environment/show,server/show}.blade.php (Livewire\SharedVariables\{Team\Index,Project\Show,Environment\Show,
    // Server\Show}): the shared variables of one owner, as a table (search, sort, add, edit) or as the developer view.
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Dropdown from '@/components/ui/table/Dropdown.svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import EnvVarAddForm from '@/components/env-vars/EnvVarAddForm.svelte';
    import EnvVarBulkEditor from '@/components/env-vars/EnvVarBulkEditor.svelte';
    import EnvVarRow from '@/components/env-vars/EnvVarRow.svelte';
    import { postJson } from '@/components/env-vars/api';
    import type { EnvVarAddPayload, EnvVarRowData, EnvVarSubmitResult } from '@/components/env-vars/types';
    import SharedVariablesLayout from '@/components/shared-variables/SharedVariablesLayout.svelte';

    type Scope = 'team' | 'project' | 'environment' | 'server';
    type ReadOnlyVariable = { id: number; key: string; value: string | null; comment: string | null };

    let { scope, heading, variablesLabel, canUpdate, variables, readOnlyVariables, positions, devView, urls, searchItems }: {
        scope: Scope;
        heading: string;
        variablesLabel: string;
        /** `update` on the owner: the "Add variable" button and the developer view save. */
        canUpdate: boolean;
        /** The editable rows (EnvVarRowData, without values). */
        variables: EnvVarRowData[];
        /** The built-in server variables (COOLIFY_SERVER_UUID / COOLIFY_SERVER_NAME): read-only. */
        readOnlyVariables: ReadOnlyVariable[];
        /** Row ids in creation order and by key, over all rows (the CSS `order` of each row). */
        positions: { creation: number[]; alphabetical: number[] };
        /** The developer view text (formatEnvVariableForDevView, hidden and locked values redacted). */
        devView: string;
        urls: { list: string; canvas: string; store: string; devView: string };
        searchItems: unknown[];
    } = $props();

    let view = $state<'normal' | 'dev'>('normal');
    let sharedSearch = $state('');
    let sharedSort = $state<'alphabetical' | 'creation'>('alphabetical');
    let addOpen = $state(false);

    const scopeLabel = $derived(scope.charAt(0).toUpperCase() + scope.slice(1));
    const total = $derived(variables.length + readOnlyVariables.length);
    const query = $derived(sharedSearch.trim().toLowerCase());

    function matches(key: string, comment: string | null): boolean {
        return `${key} ${comment ?? ''} ${scopeLabel}`.toLowerCase().includes(query);
    }

    // The Blade counter filters the rows by key, comment, and scope (also the read-only rows).
    const filteredCount = $derived(
        !query ? total : [...variables, ...readOnlyVariables].filter((row) => [row.key.toLowerCase(), (row.comment ?? '').toLowerCase(), scope].some((value) => value.includes(query))).length,
    );

    function rowStyle(id: number, key: string, comment: string | null): string {
        const order = sharedSort === 'alphabetical' ? positions.alphabetical.indexOf(id) : positions.creation.indexOf(id);

        return `order: ${order}${matches(key, comment) ? '' : '; display: none'}`;
    }

    function reload(): void {
        router.reload({ only: ['variables', 'readOnlyVariables', 'positions', 'devView'] });
    }

    async function addVariable(payload: EnvVarAddPayload): Promise<EnvVarSubmitResult> {
        // The Blade submit button closes the dialog on click (@click="modalOpen = false"), also before a validation error.
        addOpen = false;
        const result = await postJson<{ saved?: boolean }>(urls.store, {
            key: payload.key,
            value: payload.value,
            comment: payload.comment,
            is_multiline: payload.is_multiline,
            is_literal: payload.is_literal,
        });
        if (!result.ok) {
            return { ok: false, errors: result.errors };
        }
        // Like Livewire Add::submit(): the form clears, also when saveKey() fails with a toast.
        reload();

        return { ok: true };
    }

    async function saveDevView(data: { variables: string }): Promise<boolean> {
        const result = await postJson<{ saved?: boolean }>(urls.devView, { variables: data.variables });
        if (result.data?.saved) {
            reload();
            return true;
        }

        return false;
    }
</script>

<SharedVariablesLayout {searchItems}>
    <div class="application-settings-form w-full">
        <SettingsSection title={heading} flush>
            {#snippet actions()}
                <Button class="whitespace-nowrap" onclick={() => (view = view === 'normal' ? 'dev' : 'normal')}>
                    <Reicon name={view === 'normal' ? 'browser-code' : 'unordered-list'} class="size-3.5" />
                    <span class="max-sm:hidden">{view === 'normal' ? 'Developer view' : 'Normal view'}</span>
                    <span class="sm:hidden">{view === 'normal' ? 'Developer' : 'Normal'}</span>
                </Button>
                <CanvasViewToggle viewMode="table" canvasUrl={urls.canvas} showViews={false} onchange={() => {}} />
            {/snippet}

            {#if view === 'normal'}
                <div
                    class="flex flex-col gap-3 border-b border-neutral-200 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.08]">
                    <div class="relative w-full sm:max-w-sm">
                        <Reicon name="search"
                            class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                        <input bind:value={sharedSearch} type="search" placeholder="Search variables"
                            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                        {#if sharedSearch}
                            <button onclick={() => (sharedSearch = '')} type="button"
                                class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                                aria-label="Clear search">
                                <Reicon name="x" class="size-3" />
                            </button>
                        {/if}
                    </div>

                    <div class="flex items-center gap-2">
                        <Dropdown panelClass="w-48!">
                            {#snippet trigger(open)}
                                <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                                    <Reicon name="sort-direction" class="size-3.5" />
                                    Sort
                                </button>
                            {/snippet}
                            {#snippet children(close)}
                                {#each [['alphabetical', 'Alphabetical'], ['creation', 'Creation order']] as const as [sort, label] (sort)}
                                    <button type="button" class="listbox-option" onclick={() => { sharedSort = sort; close(); }}>
                                        <span>{label}</span>
                                        {#if sharedSort === sort}
                                            <svg class="size-3.5 shrink-0" viewBox="0 0 24 24" fill="none">
                                                <path d="M5 12l5 5 9-11" stroke="currentColor" stroke-width="2"
                                                    stroke-linecap="round" stroke-linejoin="round" />
                                            </svg>
                                        {/if}
                                    </button>
                                {/each}
                            {/snippet}
                        </Dropdown>

                        {#if canUpdate}
                            <ModalInput title="New Shared Variable" bind:open={addOpen}>
                                {#snippet content()}
                                    <button type="button" class="button button-highlighted">
                                        <Reicon name="plus" class="size-3.5" />
                                        Add variable
                                    </button>
                                {/snippet}
                                <EnvVarAddForm shared onsubmit={addVariable} />
                            </ModalInput>
                        {/if}
                    </div>
                </div>

                {#if total === 0}
                    <div class="p-3">
                        <Empty title="No shared variables"
                            description="Add a variable to make it available to resources in this scope."
                            iconName="variables" size="sm" />
                    </div>
                {:else}
                    <div class="data-table flex w-full flex-col">
                        <div class="data-table-header env-table-grid-shared order-[-1]">
                            <span>Name</span>
                            <span>Scope</span>
                            <span>{scope === 'server' ? 'Value / comment' : 'Comment'}</span>
                            <span class="text-center">Multiline</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each readOnlyVariables as env (env.id)}
                            <div class="env-table-item" style={rowStyle(env.id, env.key, env.comment)}>
                                <div class="data-table-row env-table-grid-shared">
                                    <div class="min-w-0">
                                        <div class="env-key-label truncate font-mono text-[13px]" title={env.key}>{env.key}</div>
                                        <div class="text-[11px] text-neutral-500 dark:text-fg-dim">Built-in · Read-only</div>
                                    </div>
                                    <span class="env-type-desktop text-[13px] text-neutral-500 dark:text-fg-dim">{scopeLabel}</span>
                                    <span class="min-w-0 truncate font-mono text-[13px]" title={env.value ?? ''}>{env.value ?? ''}</span>
                                    <span class="data-table-cell-dash">-</span>
                                    <span class="justify-self-end text-neutral-400 dark:text-fg-faint" title="Built-in variable, managed by Coolify"><Reicon name="keys" class="size-3.5" /></span>
                                </div>
                            </div>
                        {/each}
                        {#each variables as env (env.id)}
                            <EnvVarRow {env} variant="shared" {scopeLabel} style={rowStyle(env.id, env.key, env.comment)} onchanged={reload} />
                        {/each}
                        <div
                            class="order-[9999] flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                            <span>{filteredCount} {filteredCount === 1 ? 'variable' : 'variables'}</span>
                        </div>
                    </div>
                {/if}
            {:else}
                {#if readOnlyVariables.length > 0}
                    <div class="border-b border-neutral-200 p-4 dark:border-white/[0.08]">
                        <div class="mb-2 text-[12px] text-neutral-500 dark:text-fg-dim">Built-in · Read-only</div>
                        {#each [...readOnlyVariables].sort((a, b) => a.key.localeCompare(b.key)) as env (env.id)}
                            <div class="break-all font-mono text-[13px]">{env.key}={env.value ?? ''}</div>
                        {/each}
                    </div>
                {/if}
                <div class="p-4">
                    <EnvVarBulkEditor reloadProp="devView" production={devView} productionLabel={variablesLabel} canEdit={canUpdate} rows={20} monospace
                        onsubmit={saveDevView}>
                        {#snippet note()}
                            <Callout type="info" title="Note">
                                To make a variable literal, put <code class="font-mono"># coolify: literal</code> directly above
                                its line. Without this line, the flag does not change.
                            </Callout>
                        {/snippet}
                    </EnvVarBulkEditor>
                </div>
            {/if}
        </SettingsSection>
    </div>
</SharedVariablesLayout>
