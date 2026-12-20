<script lang="ts">
    // livewire/project/service/index.blade.php (embedded) with advanced-settings.blade.php: the settings of one compose
    // application or database of a service, in its dialog on the General section (ServiceStackResourceController).
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import DomainConflictModal, { type DomainConflict } from '@/components/shared/DomainConflictModal.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { StackResource, StackResourceForm } from './types';

    let { resource }: { resource: StackResource } = $props();

    const settings = $derived(resource.settings);
    const isApplication = $derived(resource.type === 'application');
    const label = $derived(isApplication ? 'Service Application' : 'Service Database');
    const clone = (value: StackResourceForm): StackResourceForm => ({ ...value });

    // svelte-ignore state_referenced_locally
    let form = $state(clone(resource.settings.form));
    // A reload brings the saved state (Livewire syncApplicationData(false) / syncDatabaseData(false) after a save). A field
    // the user changed and did not save keeps its value, like the Livewire properties that instantSave() (public access)
    // does not touch.
    const same = (a: unknown, b: unknown): boolean => String(a ?? '') === String(b ?? '');
    let lastForm = untrack(() => clone(resource.settings.form));
    $effect(() => {
        const next = settings.form;
        if (JSON.stringify(next) === JSON.stringify(lastForm)) {
            return;
        }
        const previous = lastForm;
        lastForm = clone(next);
        untrack(() => {
            const current = form as Record<string, unknown>;
            const merged = { ...next } as Record<string, unknown>;
            for (const key of Object.keys(next)) {
                const edited = !same(current[key], (previous as Record<string, unknown>)[key]) && !same(current[key], (next as Record<string, unknown>)[key]);
                if (edited && key !== 'isPublic') {
                    merged[key] = current[key];
                }
            }
            form = merged as StackResourceForm;
        });
    });

    let saving = $state(false);
    let publicBusy = $state(false);
    let proxyLogsOpen = $state(false);
    let domainConflicts = $state<DomainConflict[]>([]);
    let showDomainConflictModal = $state(false);
    let portWarning = $state<{ requiredPort: number; requestedPort: number | null } | null>(null);
    let showPortWarningModal = $state(false);

    const bool = (value: boolean | undefined): string => (value ? 'true' : 'false');
    const toBool = (value: ListboxValue): boolean => value === 'true';
    const enabledOptions: ListboxOption[] = [{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }];
    const prefixOptions: ListboxOption[] = [{ value: 'true', label: 'Strip prefixes' }, { value: 'false', label: 'Keep prefixes' }];
    const statusOptions: ListboxOption[] = [{ value: 'false', label: 'Include in status' }, { value: 'true', label: 'Exclude from status' }];
    const drainOptions: ListboxOption[] = [{ value: 'true', label: 'Send logs to drain' }, { value: 'false', label: 'Do not drain logs' }];
    const resolverOptions = $derived<ListboxOption[]>([
        { value: 'server', label: `Server setting (${settings.serverCertificateResolver})` },
        { value: 'none', label: 'None (use your own certificates)' },
        { value: 'custom', label: 'Custom resolver' },
    ]);
    const domainSummary = $derived(settings.domainCount === 0 ? 'No domains set.' : settings.domainCount === 1 ? '1 domain set.' : `${settings.domainCount} domains set.`);

    async function submit(extra: Record<string, boolean> = {}): Promise<void> {
        saving = true;
        const result = await sectionRequest<{ domainConflicts?: DomainConflict[]; portWarning?: { requiredPort: number; requestedPort: number | null } }>(
            resource.urls.save, { ...form, ...extra }, { reload: [] },
        );
        saving = false;
        const body = result.body;
        if (body?.domainConflicts) {
            domainConflicts = body.domainConflicts;
            showDomainConflictModal = true;
            return;
        }
        if (body?.portWarning) {
            portWarning = body.portWarning;
            showPortWarningModal = true;
            return;
        }
        if (result.ok) {
            router.reload({ only: ['sectionProps', 'layout'] });
        }
    }

    function onsubmit(event: SubmitEvent): void {
        event.preventDefault();
        void submit();
    }

    /** confirmRemovePort(): saves with the port of the domain. */
    function confirmRemovePort(): void {
        showPortWarningModal = false;
        void submit({ forceRemovePort: true });
    }

    /** cancelRemovePort() (Keep port, X, Escape): closes the dialog; the unsaved edits of the form stay (the domain is
     *  not part of this form, and Livewire restores only it). */
    function cancelRemovePort(): void {
        showPortWarningModal = false;
    }

    async function setPublic(isPublic: boolean): Promise<void> {
        publicBusy = true;
        await sectionRequest(resource.urls.publicAccess, { isPublic, publicPort: form.publicPort ?? null });
        publicBusy = false;
    }
</script>

{#snippet imageHelper()}
    You can change the image you would like to deploy.<br><br><span class="dark:text-warning">WARNING. You could corrupt your data. Only do it if you know what you are doing.</span>
{/snippet}

{#snippet advanced()}
    <div class="grid gap-4 sm:grid-cols-2">
        {#if isApplication}
            {#if settings.gzipLocked}
                <Listbox id="isGzipEnabled" label="Gzip compression" helper="PocketBase keeps compression disabled so server-sent events continue to work."
                    disabled options={enabledOptions} value={bool(form.isGzipEnabled)} />
            {:else}
                <Listbox id="isGzipEnabled" label="Gzip compression" options={enabledOptions} value={bool(form.isGzipEnabled)}
                    onchange={(value) => { form.isGzipEnabled = toBool(value); }} />
            {/if}
            <Listbox id="isStripprefixEnabled" label="Path prefixes" options={prefixOptions} value={bool(form.isStripprefixEnabled)}
                onchange={(value) => { form.isStripprefixEnabled = toBool(value); }} />
            <Listbox id="excludeFromStatus" label="Service status" options={statusOptions} value={bool(form.excludeFromStatus)}
                onchange={(value) => { form.excludeFromStatus = toBool(value); }} />
            <Listbox id="isLogDrainEnabled" label="Log drain" options={drainOptions} value={bool(form.isLogDrainEnabled)}
                onchange={(value) => { form.isLogDrainEnabled = toBool(value); }} />
            <Input type="number" min="0" id="maxRestartCount" label="Max restart count" bind:value={form.maxRestartCount}
                helper="Maximum number of Docker restarts before Coolify stops this container. Set to 0 to disable the limit. Docker counts expected and unexpected restarts."
                disabled={!settings.canUpdate} />
            {#if settings.showCertificateResolver}
                <Listbox id="certificateResolverMode" label="Certificate resolver"
                    helper="Sets the Traefik certificate resolver for this service's HTTPS routes. Choose None for domains that use certificates from Traefik's dynamic configuration (for example Cloudflare Origin CA certificates). Restart or redeploy the service to apply the change."
                    disabled={!settings.canUpdate} options={resolverOptions} value={form.certificateResolverMode}
                    onchange={(value) => { form.certificateResolverMode = value as StackResourceForm['certificateResolverMode']; }} />
                {#if form.certificateResolverMode === 'custom'}
                    <Input id="certificateResolverName" label="Certificate resolver name" placeholder="cloudflare" required
                        helper="Name of a certificate resolver defined in the Traefik configuration of this server."
                        bind:value={form.certificateResolverName} disabled={!settings.canUpdate} />
                {/if}
            {/if}
        {:else}
            <Listbox id="excludeFromStatus" label="Service status" options={statusOptions} value={bool(form.excludeFromStatus)}
                onchange={(value) => { form.excludeFromStatus = toBool(value); }} />
            <Listbox id="isLogDrainEnabled" label="Log drain" options={drainOptions} value={bool(form.isLogDrainEnabled)}
                onchange={(value) => { form.isLogDrainEnabled = toBool(value); }} />
        {/if}
    </div>
{/snippet}

{#snippet actionsBar()}
    <div data-service-resource-actions
        class="flex flex-wrap items-center justify-between gap-3 border-t border-neutral-200 pt-5 dark:border-white/[0.08]">
        <div>
            {#if settings.canDelete}
                <ModalConfirmation title={`Confirm ${label} Deletion?`} buttonTitle="Delete" isErrorButton
                    actions={[`The selected ${label.toLowerCase()} container will be stopped and permanently deleted.`]}
                    confirmationText={resource.confirmationName}
                    confirmationLabel={`Please confirm the execution of the actions by entering the ${label} Name below`}
                    shortConfirmationLabel={`${label} Name`}
                    onsubmit={(payload) => submitConfirmation(resource.urls.delete, payload)} />
            {/if}
        </div>
        <div class="ml-auto flex items-center gap-2">
            {#if settings.canUpdate}
                {#if isApplication}
                    <ModalConfirmation title="Convert to Database" buttonTitle="Convert to Database"
                        actions={['The selected resource will be converted to a service database.']}
                        confirmationText={resource.confirmationName}
                        confirmationLabel="Please confirm the execution of the actions by entering the Service Application Name below"
                        shortConfirmationLabel="Service Application Name"
                        onsubmit={(payload) => submitConfirmation(resource.urls.convert, payload)} />
                {:else}
                    <ModalConfirmation title="Convert to Application" buttonTitle="Convert to Application"
                        actions={['The selected resource will be converted to an application.']}
                        confirmationText={resource.confirmationName}
                        confirmationLabel="Please confirm the execution of the actions by entering the Service Database Name below"
                        shortConfirmationLabel="Service Database Name"
                        onsubmit={(payload) => submitConfirmation(resource.urls.convert, payload)} />
                {/if}
                <Button type="submit" isHighlighted loading={saving}>Save changes</Button>
            {/if}
        </div>
    </div>
{/snippet}

{#if isApplication}
    <form {onsubmit} class="space-y-6">
        <div class="space-y-4">
            <div class="grid gap-4 sm:grid-cols-2">
                <Input label="Name" id="humanName" placeholder="Human readable name" bind:value={form.humanName} disabled={!settings.canUpdate} />
                <Input label="Description" id="description" bind:value={form.description} disabled={!settings.canUpdate} />
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
                {#if settings.showDomainSummary}
                    <div data-domain-summary class="rounded-lg border border-neutral-200 p-4 dark:border-white/[0.08]">
                        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">{domainSummary}</p>
                            <AppLink class="button shrink-0" href={settings.domainsUrl}>
                                <Reicon name="globe" />
                                Manage domains
                            </AppLink>
                        </div>
                    </div>
                {/if}
                <Input helper={imageHelper} label="Image" id="image" bind:value={form.image} disabled={!settings.canUpdate} />
            </div>
        </div>

        {@render advanced()}
        {@render actionsBar()}
    </form>

    <DomainConflictModal conflicts={domainConflicts} bind:open={showDomainConflictModal} onconfirm={() => submit({ forceSaveDomains: true })}>
        {#snippet consequences()}
            <ul class="mt-2 ml-4 list-disc">
                <li>Only one service will be accessible at this domain</li>
                <li>The routing behavior will be unpredictable</li>
                <li>You may experience service disruptions</li>
                <li>SSL certificates might not work correctly</li>
            </ul>
        {/snippet}
    </DomainConflictModal>

    {#if portWarning}
        <Modal title="Use a different port?" bind:open={showPortWarningModal}>
            <Callout type="warning" title="Port requirement" class="mb-4">
                This service requires port <strong>{portWarning.requiredPort}</strong> to function correctly.
                One or more of your domains use port <strong>{portWarning.requestedPort}</strong>.
            </Callout>

            <Callout type="danger" title="What will happen if you continue?" class="mb-4">
                <ul class="mt-2 ml-4 list-disc">
                    <li>The service may become unreachable</li>
                    <li>The proxy may not be able to route traffic correctly</li>
                    <li>Environment variables may not be generated properly</li>
                    <li>The service may fail to start or function</li>
                </ul>
            </Callout>

            <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button class="w-auto" isError onclick={confirmRemovePort}>
                    Use port {portWarning.requestedPort} anyway
                </Button>
                <Button class="w-auto" onclick={cancelRemovePort}>
                    Keep port {portWarning.requiredPort}
                </Button>
            </div>
        </Modal>
    {/if}
{:else}
    <form {onsubmit} class="space-y-6">
        <div class="space-y-5">
            <div class="grid gap-4 sm:grid-cols-2">
                <Input label="Name" id="humanName" placeholder="Name" bind:value={form.humanName} disabled={!settings.canUpdate} />
                <Input label="Description" id="description" bind:value={form.description} disabled={!settings.canUpdate} />
                <Input class="sm:col-span-2" required={settings.imageRequired} helper={imageHelper} label="Image" id="image"
                    bind:value={form.image} disabled={!settings.canUpdate} />
            </div>
            <div class="border-t border-neutral-200 pt-5 dark:border-white/[0.06]">
                <div class="mb-4 flex items-center justify-between gap-2">
                    <h3 class="text-sm font-semibold text-black dark:text-fg">Public access</h3>
                    <div class="flex items-center gap-2">
                        {#if publicBusy}<Loading />{/if}
                        {#if settings.proxyLogs}
                            {@const proxyLogs = settings.proxyLogs}
                            <ProcessDialog title="Proxy Logs" closeWithX size="xl" bind:open={proxyLogsOpen}>
                                {#snippet content()}
                                    {#if proxyLogsOpen}
                                        <LogViewer container={proxyLogs.container} timezone={proxyLogs.timezone} maxLines={proxyLogs.maxLines} urls={proxyLogs.urls} canExportRawLogs={proxyLogs.canExportRawLogs} />
                                    {/if}
                                {/snippet}
                                <Button onclick={() => (proxyLogsOpen = true)}>Logs</Button>
                            </ProcessDialog>
                        {/if}
                    </div>
                </div>
                <div class="space-y-4">
                    <div class="flex flex-col gap-2 sm:flex-row sm:items-end">
                        <div class="w-full sm:max-w-xs">
                            <Input type="number" placeholder="5432" disabled={!!form.isPublic || !settings.canUpdate} id="publicPort"
                                label="Public Port" bind:value={form.publicPort} />
                        </div>
                        <div class="flex shrink-0 flex-wrap items-center gap-2">
                            {#if form.isPublic}
                                <StatusBadge status="Public" type="success" />
                                <Button authDisabled={!settings.canUpdate} onclick={() => setPublic(false)}>Make private</Button>
                            {:else}
                                <Button authDisabled={!settings.canUpdate} disabled={!String(form.publicPort ?? '').trim()}
                                    onclick={() => setPublic(true)}>
                                    Make publicly available
                                </Button>
                            {/if}
                        </div>
                    </div>
                    {#if settings.publicUrl}
                        <Input label="Database IP:PORT (public)" helper="Your credentials are available in your environment variables."
                            type="password" readonly value={settings.publicUrl} />
                    {/if}
                </div>
            </div>
        </div>

        {@render advanced()}
        {@render actionsBar()}
    </form>
{/if}
