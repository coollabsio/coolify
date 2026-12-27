<script lang="ts">
    // livewire/project/environment-configuration.blade.php with livewire/project/partials/config-connect-form.blade.php
    // (Livewire\Project\EnvironmentConfiguration; App\Http\Controllers\Web\Project\EnvironmentConfigurationController):
    // the coolify.json link of an environment, its plans, approvals, history, and actions. Each Livewire action is a
    // JSON endpoint; after a change the page reloads its props, like the Livewire render.
    import { router } from '@inertiajs/svelte';
    import PlanGroups, { type ConfigPlanGroup } from '@/components/project-config/PlanGroups.svelte';
    import SyncBadge, { type ConfigSyncStatus } from '@/components/project-config/SyncBadge.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import { toast, type ToastType } from '@/lib/toast';
    import { onPropReload } from '@/lib/propReload';

    type SourceType = 'public' | 'github_app' | 'gitlab_app' | 'gitea_app' | 'deploy_key';
    type Destination = { uuid: string; server_uuid: string; name: string };
    type PlanError = { path: string; message: string };
    type PreviewPlan = { commit: string | null; errors: PlanError[]; warnings: string[]; groups: ConfigPlanGroup[] };
    type Revision = {
        uuid: string;
        status: string;
        statusLabel: string;
        statusType: StatusBadgeType;
        pulse: boolean;
        commit: string | null;
        changeCount: number;
        trigger: string;
        createdAt: string;
        createdAgo: string | null;
        error: string | null;
        groups: ConfigPlanGroup[];
        canRelease: boolean;
        canRetry: boolean;
    };

    let props: {
        environment: { uuid: string; name: string };
        link: {
            isGit: boolean;
            isSuspended: boolean;
            repository: string | null;
            branch: string | null;
            filePath: string | null;
            server: { name: string; network: string | null } | null;
            lastApplied: { commit: string; ago: string | null } | null;
            autoApply: boolean;
        } | null;
        status: ConfigSyncStatus | null;
        polls: boolean;
        latest: { uuid: string; error: string | null; canRetry: boolean; missingRequired: Record<string, string[]>; warnings: string[] } | null;
        waiting: { uuid: string; commit: string | null; changeCount: number; groups: ConfigPlanGroup[] } | null;
        revisions: Revision[];
        isTeamAdmin: boolean;
        canApprove: boolean;
        webhook: { webhook_secret: string | null; webhook_urls: Record<string, string> } | null;
        connectServers: Destination[];
        connectSources: Partial<Record<Exclude<SourceType, 'public'>, { uuid: string; name: string }[]>>;
        urls: Record<'export' | 'previewConnect' | 'connect' | 'previewServer' | 'changeServer' | 'autoApply' | 'disconnect' | 'suspend' | 'previewResume' | 'resume' | 'approve' | 'release' | 'retry', string>;
    } = $props();
    const link = $derived(props.link);
    const status = $derived(props.status);

    const revisionUrl = (template: string, uuid: string): string => template.replace('__revision__', encodeURIComponent(uuid));
    const reload = (): void => router.reload();

    type Answer = { toast?: { type: ToastType; title: string; description?: string }; message?: string; errors?: Record<string, string[]> } & Record<string, unknown>;

    /** Sends a JSON request to an endpoint of the page, shows its toast (or its error), and returns the body. */
    async function send(url: string, data: Record<string, unknown> = {}): Promise<{ ok: boolean; body: Answer }> {
        let response: Response;
        try {
            response = await fetch(url, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify(data),
            });
        } catch {
            toast('error', 'Something went wrong.');
            return { ok: false, body: {} };
        }
        const body = (await response.json().catch(() => ({}))) as Answer;
        if (body.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description);
        } else if (!response.ok) {
            const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
            toast('error', 'Error', firstError ?? body.message ?? 'Something went wrong.');
        }

        return { ok: response.ok && body.toast?.type !== 'error', body };
    }

    // After a server change of a Git link, the newest revision before the change (awaitingPlanAfter). The page
    // polls until a newer revision exists.
    let awaitingPlanAfter = $state<string | null | undefined>(undefined);
    const awaitingPlan = $derived(awaitingPlanAfter !== undefined && (props.revisions[0]?.uuid ?? null) === awaitingPlanAfter);

    // wire:poll.3s while a sync applies, after a server change until the new plan exists, or shortly after a link
    // that waits for its first file was created.
    $effect(() => {
        if (!props.polls && !awaitingPlan) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload();
            }
        }, 3000);

        return () => clearInterval(timer);
    });

    // Export (downloadExport()).
    function downloadExport(): void {
        window.location.href = props.urls.export;
    }

    // Pause sync, Release, Retry.
    async function runAction(url: string): Promise<void> {
        await send(url);
        reload();
    }

    // Apply safe changes automatically (instantSave="saveAutoApply").
    // svelte-ignore state_referenced_locally
    let autoApply = $state(props.link?.autoApply ?? true);
    onPropReload('link', () => (autoApply = props.link?.autoApply ?? true));
    async function saveAutoApply(checked: boolean): Promise<void> {
        await send(props.urls.autoApply, { auto_apply: checked });
        router.reload({ only: ['link'] });
    }

    // Resume sync (previewResume(), then confirmResume()).
    let resumeOpen = $state(false);
    let resumeGroups = $state<ConfigPlanGroup[]>([]);
    let resumeBusy = $state(false);
    async function previewResume(): Promise<void> {
        resumeBusy = true;
        const { ok, body } = await send(props.urls.previewResume);
        resumeBusy = false;
        if (ok && Array.isArray(body.groups)) {
            resumeGroups = body.groups as ConfigPlanGroup[];
            resumeOpen = true;
        }
    }
    async function confirmResume(): Promise<void> {
        resumeBusy = true;
        const { ok } = await send(props.urls.resume);
        resumeBusy = false;
        if (ok) {
            resumeOpen = false;
            resumeGroups = [];
        }
        reload();
    }

    // Connect repository (previewConnect(), connect()).
    const sourceLabels: Record<SourceType, string> = {
        public: 'Public repository',
        github_app: 'GitHub App',
        gitlab_app: 'GitLab App',
        gitea_app: 'Gitea App',
        deploy_key: 'Deploy key',
    };
    let connectOpen = $state(false);
    let connect = $state({ sourceType: 'public' as string | null, sourceUuid: null as string | null, repository: '', branch: 'main', filePath: 'coolify.json', destinationUuid: null as string | null });
    let connectPlan = $state<PreviewPlan | null>(null);
    let connectError = $state<string | null>(null);
    let connectBusy = $state(false);
    const sourceOptions = $derived((Object.keys(sourceLabels) as SourceType[]).map((value) => ({
        value,
        label: sourceLabels[value],
        disabled: value !== 'public' && (props.connectSources[value] ?? []).length === 0,
    })));
    const serverOptions = $derived(props.connectServers.map((server) => ({ value: server.uuid, label: server.name })));
    const connectBody = (): Record<string, unknown> => ({
        source_type: connect.sourceType,
        source_uuid: connect.sourceUuid,
        repository: connect.repository,
        branch: connect.branch,
        file_path: connect.filePath,
        destination_uuid: connect.destinationUuid,
    });
    async function previewConnect(): Promise<void> {
        connectPlan = null;
        connectError = null;
        connectBusy = true;
        const { ok, body } = await send(props.urls.previewConnect, connectBody());
        connectBusy = false;
        if (ok) {
            connectPlan = (body.plan as PreviewPlan | null) ?? null;
            connectError = (body.error as string | null) ?? null;
        }
    }
    async function submitConnect(): Promise<void> {
        connectBusy = true;
        const { ok } = await send(props.urls.connect, connectBody());
        connectBusy = false;
        if (ok) {
            connectPlan = null;
            connectError = null;
            connectOpen = false;
            reload();
        }
    }

    // Change server (previewServerChange(), changeServer()).
    let serverOpen = $state(false);
    let serverDestinationUuid = $state<string | null>(null);
    let serverPlan = $state<PreviewPlan | null>(null);
    let serverError = $state<string | null>(null);
    let serverBusy = $state(false);
    async function previewServer(): Promise<void> {
        serverPlan = null;
        serverError = null;
        serverBusy = true;
        const { ok, body } = await send(props.urls.previewServer, { destination_uuid: serverDestinationUuid });
        serverBusy = false;
        if (ok) {
            serverPlan = (body.plan as PreviewPlan | null) ?? null;
            serverError = (body.error as string | null) ?? null;
        }
    }
    async function changeServer(): Promise<void> {
        serverBusy = true;
        const { ok, body } = await send(props.urls.changeServer, { destination_uuid: serverDestinationUuid });
        serverBusy = false;
        if (ok) {
            awaitingPlanAfter = props.link?.isGit ? ((body.latestRevision as string | null | undefined) ?? null) : undefined;
            serverPlan = null;
            serverError = null;
            serverDestinationUuid = null;
            serverOpen = false;
            reload();
        }
    }

    // Approve and apply: the removed resources whose data the approval deletes (deleteData).
    let deleteData = $state<string[]>([]);

    // History rows that are open.
    let openRevisions = $state<Record<string, boolean>>({});
    let webhookOpen = $state(false);

    const steps: [string, string, string][] = [
        ['download', 'Download the file', 'Coolify writes the current settings of this environment. Secret values stay out of it.'],
        ['upload', 'Commit it', 'Put coolify.json in the repository and branch that this environment follows.'],
        ['link', 'Connect the repository', 'Coolify plans the file. Safe changes apply on each push; removals wait for you.'],
    ];
    const providerLabel = (provider: string): string => ({ github: 'GitHub', gitlab: 'GitLab' } as Record<string, string>)[provider] ?? provider.charAt(0).toUpperCase() + provider.slice(1);
</script>

{#snippet previewPlanBox(plan: PreviewPlan, header: boolean)}
    <div class="overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]">
        {#if header}
            <p class="border-b border-neutral-200 px-3 py-2 text-[12px] font-medium dark:border-white/[0.08]">
                Plan of commit <code>{plan.commit ?? ''}</code>
            </p>
        {/if}
        {#each plan.errors as error, index (index)}
            <p class="px-3 pt-2 text-[12px] text-red-600 dark:text-red-400"><code>{error.path}</code>: {error.message}</p>
        {/each}
        {#if !header}
            {#each plan.warnings as warning, index (index)}
                <p class="px-3 pt-2 text-[12px] text-amber-700 dark:text-amber-300">{warning}</p>
            {/each}
            {#if plan.groups.length === 0}
                <p class="px-3 py-2 text-[12px] text-neutral-500 dark:text-fg-dim">No resource moves.</p>
            {:else}
                <PlanGroups groups={plan.groups} compact />
            {/if}
        {:else}
            <PlanGroups groups={plan.groups} compact />
        {/if}
    </div>
{/snippet}

<div>
    <div class="w-full max-w-none">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <div class="flex items-center gap-3">
                    <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Config as code</h1>
                    <!-- components/experimental-icon.blade.php (label="Beta") -->
                    <span role="img" aria-label="Beta" data-tooltip="Beta"
                        class="inline-flex cursor-help text-coollabs dark:text-brand-light shrink-0 [&>svg]:size-4">
                        <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor"
                            class="size-3.5" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round"
                                d="M9.75 3.104v5.714a2.25 2.25 0 0 1-.659 1.591L5 14.5M9.75 3.104c-.251.023-.501.05-.75.082m.75-.082a24.301 24.301 0 0 1 4.5 0m0 0v5.714c0 .597.237 1.17.659 1.591L19.8 15.3M14.25 3.104c.251.023.501.05.75.082M19.8 15.3l-1.57.393A9.065 9.065 0 0 1 12 15a9.065 9.065 0 0 0-6.23-.693L5 14.5m14.8.8 1.402 1.402c1.232 1.232.65 3.318-1.067 3.611A48.309 48.309 0 0 1 12 21c-2.773 0-5.491-.235-8.135-.687-1.718-.293-2.3-2.379-1.067-3.61L5 14.5" />
                        </svg>
                    </span>
                </div>
                {#if link && status}
                    <div class="mt-1 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        <SyncBadge {status} />
                        {#if link.isGit}
                            <span class="min-w-0 truncate">
                                <span class="text-neutral-700 dark:text-fg">{link.repository}</span>
                                · {link.branch} · {link.filePath}
                            </span>
                        {:else}
                            <span>Applied through the API</span>
                        {/if}
                    </div>
                {:else}
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        Manage {props.environment.name} with a coolify.json file in a git repository.
                    </p>
                {/if}
            </div>
            <div class="flex w-fit shrink-0 items-center gap-2">
                {#if props.isTeamAdmin}
                    <Button onclick={downloadExport} title="Download coolify.json with the current settings">
                        <Reicon name="download" class="size-3.5" />
                        Export
                    </Button>
                {/if}
                {#if link && props.isTeamAdmin}
                    {#if link.isSuspended}
                        <ModalInput title="Resume the sync" bind:open={resumeOpen} contentClicks={false} isLarge>
                            {#snippet content()}
                                <Button onclick={previewResume} loading={resumeBusy && !resumeOpen}>Resume sync</Button>
                            {/snippet}
                            <div class="flex flex-col gap-4">
                                <PlanGroups groups={resumeGroups} />
                                <div class="flex justify-end gap-2">
                                    <Button onclick={() => (resumeOpen = false)}>Cancel</Button>
                                    <Button isHighlighted onclick={confirmResume} loading={resumeBusy && resumeOpen}>Resume and apply</Button>
                                </div>
                            </div>
                        </ModalInput>
                    {:else}
                        <Button onclick={() => runAction(props.urls.suspend)} title="Edits in Coolify work again while the sync is paused.">
                            Pause sync
                        </Button>
                    {/if}
                {/if}
                {#if !link && props.isTeamAdmin}
                    <ModalInput title="Connect repository" buttonTitle="Connect repository" isHighlightedButton isLarge bind:open={connectOpen}>
                        <div class="flex flex-col gap-4">
                            <div class="grid gap-4 sm:grid-cols-2">
                                <Listbox id="connectSourceType" label="Source" options={sourceOptions} bind:value={connect.sourceType} />
                                {#if connect.sourceType !== 'public'}
                                    <Listbox id="connectSourceUuid" label={sourceLabels[connect.sourceType as SourceType] ?? 'Source'}
                                        options={(props.connectSources[connect.sourceType as Exclude<SourceType, 'public'>] ?? []).map((item) => ({ value: item.uuid, label: item.name }))}
                                        bind:value={connect.sourceUuid} />
                                {/if}
                            </div>
                            <Input id="connectRepository" label="Repository" placeholder="https://github.com/acme/infra or acme/infra" required bind:value={connect.repository} />
                            <div class="grid gap-4 sm:grid-cols-3">
                                <Input id="connectBranch" label="Branch" required bind:value={connect.branch} />
                                <Input id="connectFilePath" label="File" helper="Path in the repository." bind:value={connect.filePath} />
                                <Listbox id="connectDestinationUuid" label="Server" helper="Coolify reads the file on this server. Resources that name no server in the file run on it."
                                    options={serverOptions} bind:value={connect.destinationUuid} />
                            </div>

                            {#if connectError}
                                <p class="text-[13px] text-red-600 dark:text-red-400">{connectError}</p>
                            {/if}

                            {#if connectPlan}
                                {@render previewPlanBox(connectPlan, true)}
                                <Callout type="warning" title="Who can change this environment">
                                    Anyone who can push to {connect.branch} of {connect.repository} can change these resources and use the shared variables of this team.
                                </Callout>
                            {/if}

                            <div class="flex justify-end gap-2">
                                <Button onclick={previewConnect} loading={connectBusy}>Show plan</Button>
                                {#if connectPlan && connectPlan.errors.length === 0}
                                    <Button isHighlighted onclick={submitConnect} loading={connectBusy}>Connect</Button>
                                {/if}
                            </div>
                        </div>
                    </ModalInput>
                {/if}
            </div>
        </header>

        <div class="flex flex-col gap-6">
            {#if !link}
                <SettingsSection title="How it works"
                    helper="The file describes every resource of this environment. A push changes them, and Coolify shows every change first.">
                    <ol class="grid gap-4 text-[13px] sm:grid-cols-3">
                        {#each steps as [icon, title, text], index (title)}
                            <li class="flex gap-3">
                                <span class="flex size-7 shrink-0 items-center justify-center rounded-md border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <Reicon name={icon} class="size-3.5" />
                                </span>
                                <div class="min-w-0">
                                    <p class="font-medium text-black dark:text-fg">{index + 1}. {title}</p>
                                    <p class="mt-0.5 text-[12px] leading-4 text-neutral-500 dark:text-fg-dim">{text}</p>
                                </div>
                            </li>
                        {/each}
                    </ol>
                    {#if !props.isTeamAdmin}
                        <p class="mt-4 text-[12px] text-neutral-500 dark:text-fg-faint">Only a team admin can connect a repository.</p>
                    {/if}
                </SettingsSection>
            {:else}
                {#if link.isSuspended}
                    <Callout type="warning" title="Sync paused">
                        Pushes are planned but not applied, and the settings can be edited in Coolify. Resume the sync to let the file manage them again.
                    </Callout>
                {/if}

                {#if status?.state === 'failed' && props.latest}
                    {@const latest = props.latest}
                    <Callout type="danger" title="The last sync failed">
                        {latest.error ?? ''}
                        {#if latest.canRetry}
                            <button type="button" onclick={() => runAction(revisionUrl(props.urls.retry, latest.uuid))}
                                class="ml-1 font-semibold underline-offset-2 hover:underline">Try again</button>
                        {/if}
                    </Callout>
                {/if}

                {#if props.waiting}
                    {@const waiting = props.waiting}
                    <SettingsSection title="Changes waiting for approval" flush
                        helper="{waiting.commit ? `Commit ${waiting.commit}. ` : ''}Removed resources stop and leave Coolify. Their data stays unless you select it.">
                        <PlanGroups groups={waiting.groups} bind:deleteData canDelete={props.canApprove} />
                        <div class="flex items-center justify-between gap-3 border-t border-neutral-200 px-4 py-3 dark:border-white/[0.06]">
                            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                {waiting.changeCount} {waiting.changeCount === 1 ? 'change' : 'changes'}. Deploys from this push wait for the approval.
                            </p>
                            {#if props.canApprove}
                                <!-- wire:key: a new plan closes the open dialog, so nobody approves a plan that they did not see. -->
                                {#key waiting.uuid}
                                    <ModalConfirmation title="Approve and apply?" buttonTitle="Approve and apply" isErrorButton
                                        actions={['Apply every change of this plan to the environment.']} confirmWithText={false}
                                        onsubmit={async (payload) => {
                                            const result = await submitConfirmation(revisionUrl(props.urls.approve, waiting.uuid), payload, { data: { delete_data: deleteData } });
                                            if (result === true) {
                                                deleteData = [];
                                            }
                                            return result;
                                        }} />
                                {/key}
                            {:else}
                                <Button disabled tooltip="Approving needs delete access to this environment.">Approve and apply</Button>
                            {/if}
                        </div>
                    </SettingsSection>
                {/if}

                {#if props.latest && Object.keys(props.latest.missingRequired).length > 0}
                    <Callout type="warning" title="Values needed">
                        Set these variables in Coolify, then deploy:
                        {#each Object.entries(props.latest.missingRequired) as [key, names] (key)}
                            <span class="block"><code>{key}</code>: {names.join(', ')}</span>
                        {/each}
                    </Callout>
                {/if}

                <SettingsSection title="Source" helper="Where Coolify reads the file.">
                    <dl class="grid gap-x-6 gap-y-3 text-[13px] sm:grid-cols-2 lg:grid-cols-3">
                        {#if link.isGit}
                            <div class="min-w-0"><dt class="text-[11px] text-neutral-500 dark:text-fg-faint">Repository</dt><dd class="truncate" title={link.repository}>{link.repository}</dd></div>
                            <div><dt class="text-[11px] text-neutral-500 dark:text-fg-faint">Branch</dt><dd>{link.branch}</dd></div>
                            <div><dt class="text-[11px] text-neutral-500 dark:text-fg-faint">File</dt><dd>{link.filePath}</dd></div>
                        {:else}
                            <div><dt class="text-[11px] text-neutral-500 dark:text-fg-faint">Mode</dt><dd>Applied through the API</dd></div>
                        {/if}
                        <div>
                            <dt class="text-[11px] text-neutral-500 dark:text-fg-faint">Server</dt>
                            <dd>{link.server?.name ?? 'No server'} {#if link.server?.network}<span class="text-neutral-500 dark:text-fg-dim">({link.server.network})</span>{/if}</dd>
                        </div>
                        <div>
                            <dt class="text-[11px] text-neutral-500 dark:text-fg-faint">Last applied</dt>
                            <dd>
                                {#if link.lastApplied}
                                    <code>{link.lastApplied.commit}</code>
                                    <span class="text-neutral-500 dark:text-fg-dim">{link.lastApplied.ago ?? ''}</span>
                                {:else}
                                    Never
                                {/if}
                            </dd>
                        </div>
                    </dl>
                    {#if props.isTeamAdmin}
                        <div class="mt-4">
                            <ModalInput title="Change server" buttonTitle="Change server" isLarge bind:open={serverOpen}>
                                <div class="flex flex-col gap-4">
                                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                                        Resources that name no server in the file run on this server. When they move, the plan waits for approval. Volumes and their data stay on the old server.
                                    </p>
                                    <Listbox id="serverDestinationUuid" label="Server" helper={link.isGit ? 'Coolify also reads the file on this server.' : ''}
                                        options={serverOptions} bind:value={serverDestinationUuid} />
                                    {#if serverError}
                                        <p class="text-[13px] text-red-600 dark:text-red-400">{serverError}</p>
                                    {/if}
                                    {#if serverPlan}
                                        {@render previewPlanBox(serverPlan, false)}
                                    {/if}
                                    <div class="flex justify-end gap-2">
                                        <Button onclick={previewServer} loading={serverBusy}>Show plan</Button>
                                        {#if serverPlan && serverPlan.errors.length === 0}
                                            <Button isHighlighted onclick={changeServer} loading={serverBusy}>Change server</Button>
                                        {/if}
                                    </div>
                                </div>
                            </ModalInput>
                        </div>
                    {/if}
                    <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.06]">
                        <Checkbox id="autoApply" bind:checked={autoApply} onchange={saveAutoApply} disabled={!props.isTeamAdmin}
                            label="Apply safe changes automatically"
                            helper="When this is off, every push waits for an approval. Removals always wait." />
                    </div>
                    {#if props.webhook}
                        <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.06]">
                            <button type="button" onclick={() => (webhookOpen = !webhookOpen)} class="flex items-center gap-1.5 text-[13px] font-medium text-black dark:text-fg" aria-expanded={webhookOpen}>
                                <Reicon name="chevron-down" class={['size-3.5 transition-transform duration-150 ease-out', !webhookOpen && '-rotate-90']} />
                                Set up a webhook
                            </button>
                            <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                                Needed when the repository does not use a GitHub App. Add one push webhook with this secret.
                            </p>
                            {#if webhookOpen}
                                <div class="mt-3 grid gap-3 sm:grid-cols-2">
                                    <Input type="password" label="Secret" value={props.webhook.webhook_secret} readonly copyable />
                                    {#each Object.entries(props.webhook.webhook_urls) as [provider, url] (provider)}
                                        <CopyInput label="{providerLabel(provider)} URL" text={url} />
                                    {/each}
                                </div>
                            {/if}
                        </div>
                    {/if}
                </SettingsSection>

                {#if props.latest && props.latest.warnings.length > 0}
                    <SettingsSection title="Not in the file" collapsible
                        helper="These resources are in the environment but not in coolify.json, so Coolify leaves them alone.">
                        <ul class="space-y-1 text-[13px] text-neutral-600 dark:text-fg-dim">
                            {#each props.latest.warnings as warning, index (index)}
                                <li>{warning}</li>
                            {/each}
                        </ul>
                    </SettingsSection>
                {/if}

                <SettingsSection title="History" flush helper="One row for each push or API call.">
                    {#if props.revisions.length === 0}
                        <Empty title="No syncs yet" description="Push to {link.branch ?? 'the branch'} to plan the file." />
                    {:else}
                        <table class="w-full text-left text-[13px]">
                            <thead class="text-[11px] text-neutral-500 dark:text-fg-faint">
                                <tr>
                                    <th class="px-4 py-2 font-medium">Status</th>
                                    <th class="px-2 py-2 font-medium">Commit</th>
                                    <th class="px-2 py-2 font-medium">Changes</th>
                                    <th class="hidden px-2 py-2 font-medium sm:table-cell">From</th>
                                    <th class="px-2 py-2 font-medium">When</th>
                                    <th class="px-4 py-2"></th>
                                </tr>
                            </thead>
                            {#each props.revisions as revision (revision.uuid)}
                                {@const expandable = revision.groups.length > 0 || !!revision.error}
                                <tbody class="border-t border-neutral-200 dark:border-white/[0.06]">
                                    <tr onclick={expandable ? () => (openRevisions[revision.uuid] = !openRevisions[revision.uuid]) : undefined}
                                        class={expandable ? 'cursor-pointer hover:bg-neutral-50 dark:hover:bg-white/[0.02]' : undefined}>
                                        <td class="px-4 py-2">
                                            <StatusBadge size="sm" label={revision.statusLabel} type={revision.statusType} pulse={revision.pulse} />
                                        </td>
                                        <td class="px-2 py-2"><code class="text-[12px]">{revision.commit ?? '-'}</code></td>
                                        <td class="px-2 py-2 text-neutral-600 dark:text-fg-dim">{revision.changeCount || '-'}</td>
                                        <td class="hidden px-2 py-2 text-neutral-600 sm:table-cell dark:text-fg-dim">{revision.trigger}</td>
                                        <td class="px-2 py-2 text-neutral-600 dark:text-fg-dim" title={revision.createdAt}>{revision.createdAgo ?? ''}</td>
                                        <td class="px-4 py-2 text-right" onclick={(event) => event.stopPropagation()}>
                                            {#if revision.canRelease}
                                                <button type="button" onclick={() => runAction(revisionUrl(props.urls.release, revision.uuid))} class="text-[12px] font-medium text-neutral-600 hover:text-black dark:text-fg-dim dark:hover:text-fg">Release</button>
                                            {:else if revision.canRetry}
                                                <button type="button" onclick={() => runAction(revisionUrl(props.urls.retry, revision.uuid))} class="text-[12px] font-medium text-neutral-600 hover:text-black dark:text-fg-dim dark:hover:text-fg">Retry</button>
                                            {/if}
                                        </td>
                                    </tr>
                                    {#if openRevisions[revision.uuid]}
                                        <tr>
                                            <td colspan="6" class="bg-neutral-50/60 pb-2 dark:bg-white/[0.015]">
                                                {#if revision.error}
                                                    <p class="px-4 pt-2 text-[12px] text-red-600 dark:text-red-400">{revision.error}</p>
                                                {/if}
                                                {#if revision.groups.length > 0}
                                                    <PlanGroups groups={revision.groups} compact />
                                                {/if}
                                            </td>
                                        </tr>
                                    {/if}
                                </tbody>
                            {/each}
                        </table>
                    {/if}
                </SettingsSection>

                {#if props.isTeamAdmin}
                    <DangerZone title="Disconnect coolify.json">
                        <p>The resources stay and can be edited in Coolify again. The history of this link is deleted.</p>
                        {#snippet action()}
                            <ModalConfirmation title="Disconnect coolify.json?" buttonTitle="Disconnect" isErrorButton
                                actions={['Stop managing this environment with coolify.json.']} confirmWithText={false}
                                onsubmit={(payload) => submitConfirmation(props.urls.disconnect, payload, { method: 'DELETE' })} />
                        {/snippet}
                    </DangerZone>
                {/if}
            {/if}
        </div>
    </div>
</div>
