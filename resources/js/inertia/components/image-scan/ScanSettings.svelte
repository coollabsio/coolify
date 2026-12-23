<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type ScanSettingsScopeType = 'instance' | 'team' | 'server' | 'application' | 'database' | 'service';

    export type ScanSettingsValues = {
        gateMode: string;
        onScanError: string;
        countMedium: string;
        appScanEnabled: string;
        buildsByTeam: string;
        scanNewServers: string;
    };

    export type ScanSettingsIgnore = {
        uuid: string;
        vulnerabilityId: string | null;
        package: string | null;
        reason: string;
        expires: string;
        setFor: string;
        isTeamWide: boolean;
    };

    /** The JSON of Web\ImageScan\ScanSettingsController (state()). */
    export type ScanSettingsState = {
        values: ScanSettingsValues;
        canEdit: boolean;
        inheritLabels: { gate_mode: string; on_scan_error: string; count_medium: string } | null;
        gateModeOptions: ListboxOption[];
        onScanErrorOptions: ListboxOption[];
        countMediumOptions: ListboxOption[];
        appScanOn: boolean;
        isDockerImage: boolean;
        showsIgnores: boolean;
        showsTeamSettingsLink: boolean;
        teamSettingsUrl: string;
        ignores: ScanSettingsIgnore[];
    };
</script>

<script lang="ts">
    // livewire:image-scan.scan-settings (Livewire\ImageScan\ScanSettings with livewire/image-scan/scan-settings.blade.php
    // and the partials scan-rules and scan-ignores): the scan rules of one level, saved on change, and the ignores of
    // that level.
    //
    // Props:
    //   scopeType  'instance' | 'team' | 'server' | 'application' | 'database' | 'service'
    //   scopeUuid  the uuid of the server, application, database, or service; the team id (as a string) for 'team';
    //              null for 'instance'
    //   embedded   renders the rules without their own card (inside another card, like the server page)
    //   initial    optional: the state of ScanSettingsController::props() from the page props. Without it the
    //              component loads its state from GET /image-scan/settings/{scopeType}?scope_uuid=... first.
    //
    // A page that renders <livewire:image-scan.scan-settings scope-type="application" :scope-uuid="..."/> renders
    // <ScanSettings scopeType="application" scopeUuid={uuid} /> here. Changes go to Web\ImageScan\ScanSettingsController,
    // which authorizes like the Livewire component.
    import { requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import Empty from '@/components/ui/Empty.svelte';
    import InheritedListbox from '@/components/ui/InheritedListbox.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import SettingsSectionsSkeleton from '@/components/ui/skeleton/SettingsSections.svelte';
    import { visit } from '@/lib/shell.svelte';

    let { scopeType, scopeUuid = null, embedded = false, initial = null }: {
        scopeType: ScanSettingsScopeType;
        scopeUuid?: string | null;
        embedded?: boolean;
        initial?: ScanSettingsState | null;
    } = $props();

    // svelte-ignore state_referenced_locally (the state of mount(); later answers replace it)
    let data = $state<ScanSettingsState | null>(initial);
    // svelte-ignore state_referenced_locally
    let values = $state<ScanSettingsValues | null>(initial ? { ...initial.values } : null);
    let errors = $state<Record<string, string>>({});

    const baseUrl = $derived(`/image-scan/settings/${scopeType}`);
    const query = $derived(scopeUuid === null ? '' : `?scope_uuid=${encodeURIComponent(scopeUuid)}`);

    function apply(state: ScanSettingsState): void {
        data = state;
        values = { ...state.values };
    }

    $effect(() => {
        if (data === null) {
            requestJson<ScanSettingsState>(`${baseUrl}${query}`).then((state) => state && apply(state));
        }
    });

    async function post(url: string, body: Record<string, unknown>): Promise<boolean> {
        const response = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify({ ...body, scope_uuid: scopeUuid }),
        }).catch(() => null);
        if (!response) {
            return false;
        }
        const answer = (await response.json().catch(() => ({}))) as { toasts?: ServerToast[]; settings?: ScanSettingsState; errors?: Record<string, string[]> };
        if (response.status === 422 && answer.errors) {
            errors = Object.fromEntries(Object.entries(answer.errors).map(([key, messages]) => [key, messages[0]]));
            return false;
        }
        if (!response.ok) {
            showToasts([['error', null, 'Something went wrong.']]);
            return false;
        }
        errors = {};
        showToasts(answer.toasts);
        if (answer.settings) {
            apply(answer.settings);
        }
        return true;
    }

    // The updated{Property}() hooks: each field saves on change (onChange="$commit").
    function save(field: keyof ScanSettingsValues) {
        return (value: ListboxValue): Promise<boolean> => post(baseUrl, { field, value: value === null ? '' : String(value) });
    }

    async function removeIgnore(uuid: string): Promise<true> {
        await post(`${baseUrl}/remove-ignore`, { uuid });
        return true;
    }

    const isApplication = $derived(scopeType === 'application');
    const ignoresOnly = $derived(scopeType === 'database' || scopeType === 'service');
    const isResource = $derived(isApplication || ignoresOnly);
    const rulesHelper = $derived({
        instance: 'Defaults for every team. A team, server, or app can set its own value.',
        team: 'Defaults for the servers and apps of this team. A server or app can set its own value.',
        server: 'Defaults for the apps on this server. An app can set its own value.',
    }[scopeType as 'instance' | 'team' | 'server'] ?? 'Rules for this app.');
    const gateHelper = $derived(isApplication
        ? 'Stop a deploy when the new image has security problems.'
        : 'Default for apps. Stop a deploy when the new image has security problems.');
    const ignoresHelper = 'Ignored findings do not count for the status, alerts, or Block deploys. Ignore a finding from All findings on the Security page of a resource.';
    const onOff = [{ value: '0', label: 'Off' }, { value: '1', label: 'On' }];
</script>

{#snippet rules(state: ScanSettingsState, current: ScanSettingsValues)}
    <div class="flex flex-col gap-4">
        {#if isApplication || scopeType === 'team'}
            <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
                {#if isApplication}
                    <Listbox id="appScanEnabled" label="Scan this app" bind:value={current.appScanEnabled} onchange={save('appScanEnabled')}
                        disabled={!state.canEdit} helper="Off stops the scans of this app's image." error={errors.appScanEnabled}
                        options={[{ value: '1', label: 'On' }, { value: '0', label: 'Off' }]} />
                    {#if state.isDockerImage}
                        <Listbox id="buildsByTeam" label="Who builds this image" bind:value={current.buildsByTeam} onchange={save('buildsByTeam')}
                            disabled={!state.canEdit} error={errors.buildsByTeam}
                            helper="Coolify detects whether your team builds this image. Set it when the detection is wrong."
                            options={[
                                { value: '', label: 'Detect automatically' },
                                { value: '1', label: 'My team' },
                                { value: '0', label: 'Someone else' },
                            ]} />
                    {/if}
                {:else}
                    <Listbox id="scanNewServers" label="Scan images on new servers" bind:value={current.scanNewServers} onchange={save('scanNewServers')}
                        disabled={!state.canEdit} error={errors.scanNewServers}
                        helper="Pre-selects image scanning when someone adds a server to this team. They can change it."
                        options={onOff} />
                {/if}
            </div>
        {/if}

        <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
            <div class="min-w-0">
                <InheritedListbox id="gateMode" label="Block deploys" bind:value={current.gateMode} onchange={save('gateMode')}
                    disabled={!state.canEdit || !state.appScanOn} inheritLabel={state.inheritLabels?.gate_mode ?? null}
                    options={state.gateModeOptions} helper={gateHelper} error={errors.gateMode} />
                {#if !state.appScanOn}
                    <p class="mt-1.5 text-[12px] text-neutral-500 dark:text-fg-faint">Turn on the scan for this app first.</p>
                {/if}
            </div>
            <InheritedListbox id="onScanError" label="If the scan cannot run" bind:value={current.onScanError} onchange={save('onScanError')}
                disabled={!state.canEdit} inheritLabel={state.inheritLabels?.on_scan_error ?? null} options={state.onScanErrorOptions}
                helper="Applies when Block deploys is On or Strict." error={errors.onScanError} />
            <InheritedListbox id="countMedium" label="Count medium problems" bind:value={current.countMedium} onchange={save('countMedium')}
                disabled={!state.canEdit} inheritLabel={state.inheritLabels?.count_medium ?? null} options={state.countMediumOptions}
                helper="Medium problems that an update fixes give a security update. Problems that attackers are likely to use always count."
                error={errors.countMedium} />
        </div>

        {#if scopeType === 'instance' || scopeType === 'team' || scopeType === 'server'}
            <p class="text-[12px] text-neutral-500 dark:text-fg-faint">Block deploys applies only to apps.</p>
        {/if}
    </div>
{/snippet}

{#snippet ignoresTable(state: ScanSettingsState)}
    {#if state.ignores.length === 0}
        <Empty size="sm" title="No ignored findings." />
    {:else}
        <div class="data-table">
            <div class="data-table-header image-scan-ignores-table-grid">
                <span>Finding or package</span>
                <span>Reason</span>
                <span>Expires</span>
                <span>Set for</span>
                <span class="text-right">Actions</span>
            </div>
            {#each state.ignores as ignore (ignore.uuid)}
                <div class="data-table-row image-scan-ignores-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                    <div class="min-w-0 truncate text-[12px] text-black dark:text-fg">
                        {#if ignore.vulnerabilityId}
                            <span class="font-mono">{ignore.vulnerabilityId}</span>
                        {:else}
                            All findings in <span class="font-mono">{ignore.package}</span>
                        {/if}
                    </div>
                    <div class="min-w-0 truncate text-[12px] text-neutral-600 dark:text-fg-dim" title={ignore.reason}>{ignore.reason}</div>
                    <div class="text-[11px] text-neutral-500 dark:text-fg-dim">
                        {ignore.expires}
                    </div>
                    <div class="min-w-0 text-[11px] text-neutral-500 dark:text-fg-dim">
                        {ignore.setFor}
                    </div>
                    <div class="flex justify-end">
                        {#if isResource && ignore.isTeamWide}
                            {#if state.showsTeamSettingsLink}
                                <a href={state.teamSettingsUrl} use:visit
                                    class="inline-flex h-7 items-center rounded-md px-2 text-[11px] font-medium text-neutral-600 hover:bg-neutral-100 dark:text-fg-dim dark:hover:bg-white/[0.06]">
                                    Team settings
                                </a>
                            {/if}
                        {:else if state.canEdit}
                            <ModalConfirmation title="Remove this ignore?" actions={['The finding counts again for the status, alerts, and Block deploys.']}
                                confirmWithText={false} confirmWithPassword={false} temporaryDisableTwoStepConfirmation step2ButtonText="Remove"
                                onsubmit={() => removeIgnore(ignore.uuid)}>
                                {#snippet trigger()}
                                    <button type="button"
                                        class="inline-flex h-7 items-center rounded-md px-2 text-[11px] font-medium text-error transition-colors hover:bg-error/10">
                                        Remove
                                    </button>
                                {/snippet}
                            </ModalConfirmation>
                        {/if}
                    </div>
                </div>
            {/each}
        </div>
    {/if}
{/snippet}

{#if data === null || values === null}
    <SettingsSectionsSkeleton />
{:else}
    {@const state = data}
    <div class="flex flex-col gap-6">
        {#if ignoresOnly}
            <SettingsSection id="image-scan-ignores-section" title="Ignored findings" helper={ignoresHelper} collapsible flush>
                {@render ignoresTable(state)}
            </SettingsSection>
        {:else if isApplication}
            <SettingsSection id="image-scan-settings-section" title="Settings" collapsible open={!state.appScanOn}>
                <SettingsSubsection title="Rules" helper={rulesHelper} first>
                    {@render rules(state, values)}
                </SettingsSubsection>
                {#if state.showsIgnores}
                    <SettingsSubsection title="Ignored findings" helper={ignoresHelper}>
                        <div class="overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                            {@render ignoresTable(state)}
                        </div>
                    </SettingsSubsection>
                {/if}
            </SettingsSection>
        {:else if embedded}
            <SettingsSubsection id="image-scan-rules-section" title="Rules" helper={rulesHelper} first>
                {@render rules(state, values)}
            </SettingsSubsection>
        {:else}
            <SettingsSection id="image-scan-rules-section" title="Rules" helper={rulesHelper}>
                {@render rules(state, values)}
            </SettingsSection>

            {#if state.showsIgnores}
                <SettingsSection id="image-scan-ignores-section" title="Ignored findings" helper={ignoresHelper} flush>
                    {@render ignoresTable(state)}
                </SettingsSection>
            {/if}
        {/if}
    </div>
{/if}
