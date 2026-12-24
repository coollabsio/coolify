<script lang="ts" module>
    import type { SecretManagerProps } from '@/components/env-vars/SecretManagerLinks.svelte';
    import type { EnvVarAutocomplete, EnvVarHardcodedRowData, EnvVarRowData, ProblematicVariables } from '@/components/env-vars/types';

    type Row =
        | { kind: 'managed'; scope: 'production' | 'preview'; env: EnvVarRowData }
        | { kind: 'hardcoded'; scope: 'production' | 'preview'; env: EnvVarHardcodedRowData };

    export type EnvironmentVariablesProps = {
        canManage: boolean;
        canUpdate: boolean;
        isApplication: boolean;
        /** A cluster application or database (ClusterEnvironmentVariablesSection). */
        isClusterWorkload: boolean;
        /** The prefix of the query parameters with the table state: `env_`, or one for each service of a stack. */
        queryPrefix: string;
        isDockerCompose: boolean;
        showPreview: boolean;
        /** Add::$canLeavePreviewValueEmpty: the "Preview value" field of the add form. */
        canLeavePreviewValueEmpty: boolean;
        settings: {
            isEnvSortingEnabled: boolean;
            useBuildSecrets: boolean;
            includeCoolifyDefaultVariables: boolean;
            hasLogRedactionSetting: boolean;
            redactAllEnvValuesInLogs: boolean;
        };
        view: 'normal' | 'dev';
        devView: { variables: string; variablesPreview: string | null } | null;
        table: {
            search: string;
            variableFilters: string[];
            serviceFilters: string[];
            environmentFilter: 'all' | 'production' | 'preview';
            tableSort: 'default' | 'name_asc' | 'name_desc';
            serviceFilterOptions: string[];
            total: number;
            currentPage: number;
            lastPage: number;
            perPage: number;
            from: number;
            to: number;
            rows: Row[];
        };
        autocomplete: EnvVarAutocomplete;
        problematicVariables: ProblematicVariables;
        secretManager: SecretManagerProps | null;
        urls: { settings: string; add: string; bulk: string; availability: string };
    };
</script>

<script lang="ts">
    // livewire/project/shared/environment-variable/all.blade.php (Livewire All with Show, ShowHardcoded, Add) and
    // livewire/project/shared/secret-manager-links.blade.php: Sections\EnvironmentVariablesSection.
    // The table state lives in the query string (env_*), so a reload of sectionProps after a mutation keeps it.
    import { router } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import EnvVarAddForm from '@/components/env-vars/EnvVarAddForm.svelte';
    import EnvVarBulkEditor from '@/components/env-vars/EnvVarBulkEditor.svelte';
    import EnvVarHardcodedRow from '@/components/env-vars/EnvVarHardcodedRow.svelte';
    import EnvVarRow from '@/components/env-vars/EnvVarRow.svelte';
    import SecretManagerLinks from '@/components/env-vars/SecretManagerLinks.svelte';
    import { postJson } from '@/components/env-vars/api';
    import type { EnvVarAddPayload } from '@/components/env-vars/types';
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableCheckbox from '@/components/ui/table/Checkbox.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableSort from '@/components/ui/table/Sort.svelte';
    import TableSortHeader from '@/components/ui/table/SortHeader.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import { configurationChangedReload, type SectionResource } from '../section';

    let { sectionProps }: { resource?: SectionResource; sectionProps: EnvironmentVariablesProps } = $props();

    const table = $derived(sectionProps.table);
    const groupByScope = $derived(sectionProps.showPreview);
    const filterLabels: Record<string, string> = {
        managed: 'Managed', user: 'User-defined', buildtime: 'Buildtime', runtime: 'Runtime', multiline: 'Multiline', literal: 'Literal',
    };
    const activeFilterCount = $derived(table.variableFilters.length + table.serviceFilters.length + (table.environmentFilter !== 'all' ? 1 : 0));
    const activeFilterText = $derived([
        ...table.variableFilters.map((filter) => filterLabels[filter] ?? filter),
        ...table.serviceFilters,
        ...(table.environmentFilter !== 'all' ? [table.environmentFilter === 'preview' ? 'Preview' : 'Production'] : []),
    ].join(', '));

    // svelte-ignore state_referenced_locally (the search field keeps its own text while a reload runs)
    let searchText = $state(sectionProps.table.search);
    let loading = $state<string | null>(null);
    let addOpen = $state(false);
    let sortBy = $state('default');
    $effect.pre(() => {
        sortBy = table.tableSort;
    });
    let switching = $state(false);
    // All: the Alpine `selectedIds` of the "Mass update" (rows of the current page). A reload of the rows clears it
    // (All::clearEnvironmentVariableCaches() dispatches the selection reset).
    let selectedIds = $state<number[]>([]);
    $effect.pre(() => {
        void table.rows;
        selectedIds = [];
    });
    const canBulkEdit = $derived(sectionProps.canManage);
    const pageIds = $derived(table.rows.flatMap((row) => (
        row.kind === 'managed' && row.env.canUpdate && !row.env.isMagic && !row.env.isRedisCredential ? [row.env.id] : []
    )));
    const allSelected = $derived(pageIds.length > 0 && pageIds.every((id) => selectedIds.includes(id)));
    const someSelected = $derived(selectedIds.length > 0 && !allSelected);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    type Query = {
        env_search?: string;
        env_filters?: string[];
        env_services?: string[];
        env_scope?: string;
        env_sort?: string;
        env_page?: number;
        env_per_page?: number;
        env_view?: string;
    };

    function currentQuery(): Query {
        return {
            env_search: table.search,
            env_filters: table.variableFilters,
            env_services: table.serviceFilters,
            env_scope: table.environmentFilter,
            env_sort: table.tableSort,
            env_page: table.currentPage,
            env_per_page: table.perPage,
            env_view: sectionProps.view,
        };
    }

    /** Loads the section with a new table state (a Livewire property change): the state goes into the query string. */
    function visit(changes: Query, target: string, only: string[] = ['sectionProps']): Promise<void> {
        const next = { ...currentQuery(), ...changes };
        const prefix = sectionProps.queryPrefix;
        const params = new URLSearchParams(window.location.search);
        for (const key of [...params.keys()]) {
            if (key.startsWith(prefix)) {
                params.delete(key);
            }
        }
        if (next.env_search) params.set(`${prefix}search`, next.env_search);
        for (const filter of next.env_filters ?? []) params.append(`${prefix}filters[]`, filter);
        for (const service of next.env_services ?? []) params.append(`${prefix}services[]`, service);
        if (next.env_scope && next.env_scope !== 'all') params.set(`${prefix}scope`, next.env_scope);
        if (next.env_sort && next.env_sort !== 'default') params.set(`${prefix}sort`, next.env_sort);
        if (next.env_page && next.env_page > 1) params.set(`${prefix}page`, String(next.env_page));
        if (next.env_per_page && next.env_per_page !== 10) params.set(`${prefix}per_page`, String(next.env_per_page));
        if (next.env_view === 'dev') params.set(`${prefix}view`, 'dev');
        const query = params.toString();

        loading = target;
        return new Promise((resolve) => {
            router.get(`${window.location.pathname}${query ? `?${query}` : ''}`, {}, {
                only,
                preserveState: true,
                preserveScroll: true,
                replace: true,
                onFinish: () => {
                    loading = null;
                    resolve();
                },
            });
        });
    }

    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => visit({ env_search: searchText.trim() === '' ? '' : searchText, env_page: 1 }, 'search'), 300);
    }

    function toggleVariableFilter(filter: string): void {
        let filters = [...table.variableFilters];
        if (filters.includes(filter)) {
            filters = filters.filter((item) => item !== filter);
        } else {
            if (filter === 'managed') filters = filters.filter((item) => item !== 'user');
            if (filter === 'user') filters = filters.filter((item) => item !== 'managed');
            filters.push(filter);
        }
        visit({ env_filters: filters, env_page: 1 }, 'filter');
    }

    function toggleServiceFilter(service: string): void {
        const services = table.serviceFilters.includes(service)
            ? table.serviceFilters.filter((item) => item !== service)
            : [...table.serviceFilters, service];
        visit({ env_services: services, env_page: 1 }, 'filter');
    }

    function clearFilters(): void {
        visit({ env_filters: [], env_services: [], env_scope: 'all', env_page: 1 }, 'filter');
    }

    function setSort(sort: string): void {
        visit({ env_sort: sort, env_page: 1 }, 'filter');
    }

    function setPage(page: number): void {
        visit({ env_page: Math.max(1, Math.min(page, table.lastPage)) }, 'page');
    }

    function setPerPage(perPage: number): void {
        if (perPage !== table.perPage) {
            visit({ env_per_page: perPage, env_page: 1 }, 'page');
        }
    }

    async function switchView(): Promise<void> {
        switching = true;
        await visit({ env_view: sectionProps.view === 'normal' ? 'dev' : 'normal' }, 'switch');
        switching = false;
    }

    /** Livewire dispatches configurationChanged after each change, so the configuration checker reloads too. */
    function reloadRows(): void {
        router.reload({ only: configurationChangedReload });
    }

    /** All::instantSave() (which also goes back to page 1), saveCoolifyDefaultVariables(), saveLogRedactionSetting(). */
    async function saveSetting(setting: string, value: boolean): Promise<void> {
        const result = await postJson(sectionProps.urls.settings, { setting, value });
        if (result.ok && (setting === 'is_env_sorting_enabled' || setting === 'use_build_secrets')) {
            await visit({ env_page: 1 }, 'settings', configurationChangedReload);
            return;
        }
        reloadRows();
    }

    async function addVariable(payload: EnvVarAddPayload): Promise<{ ok: boolean; errors?: Record<string, string> }> {
        const result = await postJson<{ saved?: boolean }>(sectionProps.urls.add, payload);
        if (result.ok) {
            reloadRows();
        }
        return { ok: result.ok && !!result.data?.saved, errors: result.errors };
    }

    async function saveBulk(data: { variables: string; variablesPreview: string | null }): Promise<boolean> {
        const result = await postJson<{ saved?: boolean }>(sectionProps.urls.bulk, data);
        if (result.ok) {
            reloadRows();
        }
        return result.ok && !!result.data?.saved;
    }

    function toggleSelected(id: number): void {
        selectedIds = selectedIds.includes(id) ? selectedIds.filter((selectedId) => selectedId !== id) : [...selectedIds, id];
    }

    /** All::bulkUpdateAvailability(). */
    async function applyAvailability(field: 'is_buildtime' | 'is_runtime', value: boolean): Promise<void> {
        if (selectedIds.length === 0) {
            return;
        }
        loading = 'filter';
        const result = await postJson(sectionProps.urls.availability, { field, value, ids: selectedIds });
        loading = null;
        if (result.ok) {
            reloadRows();
        }
    }

    /** focus-compose-environment-variable: open the row of the key, or search for it first (focusComposeEnvironmentVariable). */
    async function focusReference(key: string): Promise<void> {
        const focus = (): boolean => {
            const row = document.querySelector(`[data-env-key='${CSS.escape(key)}']`);
            if (!row) {
                return false;
            }
            row.scrollIntoView({ behavior: 'smooth', block: 'center' });
            row.querySelector<HTMLElement>('[data-env-settings-trigger]')?.click();
            return true;
        };
        if (focus() || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) {
            return;
        }
        searchText = key;
        await visit({ env_search: key, env_filters: [], env_services: [], env_scope: 'all', env_page: 1 }, 'search');
        await tick();
        requestAnimationFrame(focus);
    }

    const checkbox = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    const tableLoading = $derived(loading === 'filter' || loading === 'page');
</script>

{#snippet check(selected: boolean)}
    <span class={checkbox(selected)}>
        {#if selected}
            <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        {/if}
    </span>
{/snippet}

<div class="flex flex-col gap-4">
    {#snippet switchViewActions()}
        <Button onclick={switchView} disabled={switching}>
            {sectionProps.view === 'normal' ? 'Developer view' : 'Normal view'}
        </Button>
    {/snippet}
    <SettingsSection actions={sectionProps.canManage ? switchViewActions : undefined} id="environment-variables-section" title="Environment variables" helper="Environment variables (secrets) for this resource.">
        {#if sectionProps.view === 'normal'}
            <div class="flex w-full flex-col gap-4">
                {#if sectionProps.isApplication}
                    <div class="grid w-full items-end gap-4 sm:grid-cols-2">
                        {#if !sectionProps.isDockerCompose}
                            <Listbox id="is_env_sorting_enabled" label="Environment variable order" disabled={!sectionProps.canManage}
                                helper="Controls how environment variables are ordered in the list and written to the generated .env file on deploy."
                                value={String(sectionProps.settings.isEnvSortingEnabled)}
                                onchange={(value: ListboxValue) => saveSetting('is_env_sorting_enabled', value === 'true')}
                                options={[{ value: 'false', label: 'Creation order' }, { value: 'true', label: 'Alphabetical' }]} />
                        {/if}
                        <Listbox id="use_build_secrets" label="Build secrets" disabled={!sectionProps.canManage}
                            helper="Docker BuildKit secrets keep values out of the final image for enhanced security during builds. Requires Docker 18.09+ with BuildKit support."
                            value={String(sectionProps.settings.useBuildSecrets)}
                            onchange={(value: ListboxValue) => saveSetting('use_build_secrets', value === 'true')}
                            options={[{ value: 'false', label: 'Standard build arguments' }, { value: 'true', label: 'Docker BuildKit secrets' }]} />
                    </div>
                {:else if sectionProps.isClusterWorkload}
                    <div class="grid w-full items-end gap-4 sm:grid-cols-2">
                        <Listbox id="is_env_sorting_enabled" label="Environment variable order" disabled={!sectionProps.canManage}
                            helper="Controls how environment variables are ordered in the list and in the developer view."
                            value={String(sectionProps.settings.isEnvSortingEnabled)}
                            onchange={(value: ListboxValue) => saveSetting('is_env_sorting_enabled', value === 'true')}
                            options={[{ value: 'false', label: 'Creation order' }, { value: 'true', label: 'Alphabetical' }]} />
                    </div>
                {/if}
                <Checkbox id="include_coolify_default_variables" label="Include Coolify default variables" disabled={!sectionProps.canManage}
                    helper={sectionProps.isClusterWorkload
                        ? 'Adds COOLIFY_APP_NAME, COOLIFY_PROJECT_NAME and COOLIFY_ENVIRONMENT_NAME to the container at runtime. A variable that you define with the same name wins. Takes effect after the next deploy.'
                        : 'Adds COOLIFY_APP_NAME, COOLIFY_PROJECT_NAME, COOLIFY_ENVIRONMENT_NAME and COOLIFY_SERVER_IP to the container at runtime. A variable that you define with the same name wins. Takes effect after the next deploy or restart.'}
                    checked={sectionProps.settings.includeCoolifyDefaultVariables}
                    onchange={(checked) => saveSetting('include_coolify_default_variables', checked)} />
                {#if sectionProps.settings.hasLogRedactionSetting}
                    <div class="grid w-full items-end gap-4 sm:grid-cols-2">
                        <Listbox id="redact_all_env_values_in_logs" label="Environment values in logs" disabled={!sectionProps.canManage}
                            helper="Hide environment variable values in deployment logs, scheduled task output, copied or downloaded logs, and logs from the API and MCP. Live log streaming is not changed. Numbers, IP addresses, environment names such as production, and generated service URLs stay visible, unless the key looks sensitive. Locked variables and known secret formats are always hidden."
                            value={String(sectionProps.settings.redactAllEnvValuesInLogs)}
                            onchange={(value: ListboxValue) => saveSetting('redact_all_env_values_in_logs', value === 'true')}
                            options={[{ value: 'true', label: 'Hide all values' }, { value: 'false', label: 'Hide locked values only' }]} />
                    </div>
                {/if}
            </div>
        {:else if sectionProps.devView}
            <EnvVarBulkEditor production={sectionProps.devView.variables} preview={sectionProps.showPreview ? (sectionProps.devView.variablesPreview ?? '') : null}
                canEdit={sectionProps.canManage} onsubmit={saveBulk} />
        {/if}
    </SettingsSection>

    {#if sectionProps.view === 'normal'}
        <TableToolbar class="mt-2">
            {#snippet search()}
                <TableSearch placeholder="Search environment variables" bind:value={searchText} oninput={onSearchInput} loading={loading === 'search'} />
            {/snippet}
            {#if canBulkEdit && selectedIds.length > 0}
                <div class="table-availability">
                    <TableDropdown panelClass="w-60!">
                        {#snippet trigger(open)}
                            <button type="button" aria-haspopup="listbox" aria-expanded={open}
                                title="Change build time / runtime availability of {selectedIds.length} selected {selectedIds.length === 1 ? 'variable' : 'variables'}"
                                class="button button-highlighted">
                                <Reicon name="sliders" class="size-3.5 shrink-0" />
                                <span>Mass update</span>
                                <span class="shrink-0 rounded-full bg-neutral-100 px-1.5 py-0.5 text-[10px] font-medium text-neutral-500 dark:bg-white/[0.07] dark:text-fg-dim">{selectedIds.length}</span>
                            </button>
                        {/snippet}
                        {#snippet children(close)}
                            <span class="block px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">Build time</span>
                            <button type="button" class="listbox-option" onclick={() => { applyAvailability('is_buildtime', true); close(); }}>
                                <span>Available during build</span>
                            </button>
                            <button type="button" class="listbox-option" onclick={() => { applyAvailability('is_buildtime', false); close(); }}>
                                <span>Not available during build</span>
                            </button>
                            <div class="my-1 border-t border-neutral-200 dark:border-white/10"></div>
                            <span class="block px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">Runtime</span>
                            <button type="button" class="listbox-option" onclick={() => { applyAvailability('is_runtime', true); close(); }}>
                                <span>Available in the container</span>
                            </button>
                            <button type="button" class="listbox-option" onclick={() => { applyAvailability('is_runtime', false); close(); }}>
                                <span>Not available in the container</span>
                            </button>
                        {/snippet}
                    </TableDropdown>
                </div>
            {/if}
            <TableFilter activeCount={activeFilterCount} activeText={activeFilterText} onreset={clearFilters}>
                {#snippet children(close)}
                    {#each Object.entries(filterLabels) as [value, label] (value)}
                        <button type="button" class="listbox-option" onclick={() => toggleVariableFilter(value)}>
                            <span>{label}</span>
                            {@render check(table.variableFilters.includes(value))}
                        </button>
                    {/each}
                    {#if sectionProps.showPreview}
                        <div class="my-1 border-t border-neutral-200 dark:border-white/10"></div>
                        {#each [['all', 'All environments'], ['production', 'Production'], ['preview', 'Preview']] as [value, label] (value)}
                            <button type="button" class="listbox-option" onclick={() => { visit({ env_scope: value, env_page: 1 }, 'filter'); close(); }}>
                                <span>{label}</span>
                                {@render check(table.environmentFilter === value)}
                            </button>
                        {/each}
                    {/if}
                    {#if table.serviceFilterOptions.length > 0}
                        <div class="my-1 border-t border-neutral-200 dark:border-white/10"></div>
                        <div class="px-3 py-1 text-[11px] font-medium uppercase tracking-wide text-neutral-400 dark:text-fg-faint">Services</div>
                        {#each table.serviceFilterOptions as serviceName (serviceName)}
                            <button type="button" class="listbox-option" onclick={() => toggleServiceFilter(serviceName)}>
                                <span class="truncate">{serviceName}</span>
                                {@render check(table.serviceFilters.includes(serviceName))}
                            </button>
                        {/each}
                    {/if}
                {/snippet}
            </TableFilter>
            <!-- The table header, with its Name sort, is hidden on small screens (app.css, max-width: 768px). -->
            <div class="min-[769px]:hidden">
                <TableSort>
                    {#snippet children(close)}
                        {#each [['default', 'Default order'], ['name_asc', 'Name A–Z'], ['name_desc', 'Name Z–A']] as [value, label] (value)}
                            <button type="button" class="listbox-option" onclick={() => { setSort(value); close(); }}>
                                <span>{label}</span>
                                {#if table.tableSort === value}<span>✓</span>{/if}
                            </button>
                        {/each}
                    {/snippet}
                </TableSort>
            </div>
            {#if sectionProps.canManage}
                <ModalInput title="New Environment Variable" closeOutside={false} bind:open={addOpen}>
                    {#snippet content()}
                        <button type="button" class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            Add
                        </button>
                    {/snippet}
                    <EnvVarAddForm autocomplete={sectionProps.autocomplete} problematicVariables={sectionProps.problematicVariables}
                        canLeavePreviewValueEmpty={sectionProps.canLeavePreviewValueEmpty}
                        canChooseEnvironment={sectionProps.isClusterWorkload && sectionProps.showPreview} onsubmit={addVariable} onsaved={() => (addOpen = false)} />
                </ModalInput>
            {/if}
        </TableToolbar>

        <div id="environment-table-section"
            class={['application-settings-section-body relative mt-1 scroll-mt-28 w-full', table.total > 0 && 'is-flush']}>
            {#if table.search.trim() !== '' && table.total === 0}
                <Empty size="sm" title="No environment variables found" description="No variables match your search." />
            {:else if table.total > 0}
                <div class={['data-table w-full', selectedIds.length > 0 && 'env-table-has-selection']}>
                    <div class="environment-table-scroll relative">
                        <div class={['transition-all', tableLoading && 'pointer-events-none opacity-40 blur-[2px]']}>
                            <div class={['data-table-header env-table-grid env-table-grid-no-type', canBulkEdit && 'env-table-grid-selectable']}>
                                {#if canBulkEdit}
                                    <TableCheckbox label="Select all environment variables on this page" checked={allSelected} indeterminate={someSelected}
                                        onchange={() => (selectedIds = allSelected ? [] : [...pageIds])} />
                                {/if}
                                <TableSortHeader label="Name" asc="name_asc" desc="name_desc" bind:sortBy
                                    then={() => setSort(sortBy)} />
                                <span class="text-center">Managed</span>
                                <span class="text-center">Literal</span>
                                <span class="text-center">Multiline</span>
                                <span class="text-center">Buildtime</span>
                                <span class="text-center">Runtime</span>
                                <span class="text-right">Actions</span>
                            </div>
                            {#each table.rows as row, index (row.kind === 'managed' ? `environment-${row.env.id}` : row.env.id)}
                                {#if groupByScope && (index === 0 || table.rows[index - 1].scope !== row.scope)}
                                    <div class="flex items-center gap-2 border-b border-neutral-200 bg-neutral-50 px-4 py-2 text-[12px] font-semibold text-neutral-700 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-fg">
                                        {row.scope === 'preview' ? 'Preview deployments' : 'Production'}
                                    </div>
                                {/if}
                                {#if row.kind === 'managed'}
                                    <EnvVarRow env={row.env} scopeLabel={row.scope === 'preview' ? 'Preview' : 'Production'} showEnvironmentType={false}
                                        autocomplete={sectionProps.autocomplete} problematicVariables={sectionProps.problematicVariables}
                                        onchanged={reloadRows} selectable={canBulkEdit} selected={selectedIds.includes(row.env.id)}
                                        ontoggleselect={toggleSelected} />
                                {:else}
                                    <EnvVarHardcodedRow env={row.env} scopeLabel={row.scope === 'preview' ? 'Preview' : 'Production'}
                                        showEnvironmentType={false} onfocusreference={focusReference} selectable={canBulkEdit} />
                                {/if}
                            {/each}
                        </div>
                        <TableLoading loading={tableLoading} text="Loading environment variables..." />
                    </div>
                    <TablePagination from={table.from} to={table.to} total={table.total} currentPage={table.currentPage}
                        lastPage={table.lastPage} loading={loading === 'page'}
                        onprevious={() => setPage(table.currentPage - 1)} onnext={() => setPage(table.currentPage + 1)}>
                        {#snippet pageSize()}
                            <PageSizeSelect selected={table.perPage} storageKey="coolify.page-size.environment-variables" onapply={setPerPage} />
                        {/snippet}
                    </TablePagination>
                </div>
            {:else}
                <div class="relative min-h-40">
                    <div class={[loading === 'filter' && 'pointer-events-none opacity-40 blur-[2px]']}>
                        <Empty size="sm" title="No environment variables" description="Add your first variable with the + Add button above."
                            iconName="variables" />
                    </div>
                    <TableLoading loading={loading === 'filter'} text="Loading environment variables..." />
                </div>
            {/if}
        </div>
    {/if}
</div>

{#if sectionProps.secretManager}
    <SecretManagerLinks secretManager={sectionProps.secretManager} onchanged={reloadRows} />
{/if}
