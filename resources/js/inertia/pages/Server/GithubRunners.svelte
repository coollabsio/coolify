<script lang="ts" module>
    /** SaveGithubRunnerConfig::DEFAULTS (the Livewire properties of Livewire\Server\GithubRunners). */
    export type GithubRunnerForm = {
        githubAppId: number | string | null;
        labels: string | null;
        maxRunners: number | string | null;
        dockerMode: string | null;
        runnerImage: string | null;
        cpuLimit: string | null;
        memoryLimit: string | null;
        capacityWaitTimeout: number | string | null;
        idleTimeout: number | string | null;
        jobTimeout: number | string | null;
        isDedicated: boolean | string | null;
        allowPullRequests: boolean | string | null;
    };
</script>

<script lang="ts">
    // livewire/server/github-runners.blade.php (Livewire\Server\GithubRunners) with github-runner-executions.blade.php
    // (GithubRunnerExecutions, reloaded every 10 seconds) and sysbox-status.blade.php (SysboxStatus).
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import GithubRunnerExecutions, { type GithubRunnerExecutionPage } from '@/components/server/maintenance/GithubRunnerExecutions.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { requestJson } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { toast, type ToastType } from '@/lib/toast';

    type RunnerApp = { value: number; label: string; missing: string[]; links: { github: string; permissions: string } | null };
    type JsonToast = { type: ToastType; title: string; description?: string };

    let {
        serverLayout, canUpdate, canBuild, isBuildServer, enabled, apps, form: serverForm, runnerImagePlaceholder, sysboxVersion,
        executions, urls, errors = {},
    }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        canBuild: boolean;
        isBuildServer: boolean;
        enabled: boolean;
        apps: RunnerApp[];
        form: GithubRunnerForm;
        runnerImagePlaceholder: string;
        sysboxVersion: string;
        executions: GithubRunnerExecutionPage | null;
        urls: { general: string; save: string; toggle: string; executions: string; cancel: string; sysbox: string; sysboxInstall: string };
        errors?: Partial<Record<keyof GithubRunnerForm, string>>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<GithubRunnerForm>({ ...serverForm });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<GithubRunnerForm>({ ...serverForm });
    let saving = $state(false);
    let toggling = $state(false);
    let sysboxInstalled = $state<boolean | null>(null);
    let sysboxChecking = false;
    let installing = $state(false);
    let logsOpen = $state(false);
    let activityUrl = $state<string | null>(null);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof GithubRunnerForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof GithubRunnerForm)[]).some(isDirty));
    const isTrue = (value: boolean | string | null): boolean => value === true || value === 'true' || value === '1';
    const selectedApp = $derived(apps.find((app) => String(app.value) === String(form.githubAppId)) ?? null);
    const appOptions = $derived<ListboxOption[]>(apps.map((app) => ({ value: app.value, label: app.label })));

    function save(): void {
        snapshot = { ...form };
        saving = true;
        router.post(urls.save, { ...form }, { preserveScroll: true, preserveState: true, onFinish: () => (saving = false) });
    }

    async function toggleEnabled(): Promise<true> {
        toggling = true;
        const body = await requestJson<{ toasts: JsonToast[] }>(urls.toggle, { method: 'POST' });
        toggling = false;
        for (const item of body?.toasts ?? []) {
            toast(item.type, item.title, item.description ?? '');
        }
        router.reload();
        return true;
    }

    async function checkSysbox(): Promise<void> {
        sysboxChecking = true;
        const body = await requestJson<{ installed: boolean }>(urls.sysbox, { method: 'POST' });
        sysboxChecking = false;
        if (body) {
            sysboxInstalled = body.installed;
        }
    }

    // SysboxStatus is #[Lazy]: it checks the server when it shows (Isolated Docker selected).
    $effect(() => {
        if (enabled && canBuild && form.dockerMode === 'sysbox' && sysboxInstalled === null && !sysboxChecking) {
            untrack(() => checkSysbox());
        }
    });

    async function installSysbox(): Promise<void> {
        installing = true;
        const body = await requestJson<{ activityId: number }>(urls.sysboxInstall, { method: 'POST' });
        installing = false;
        if (body) {
            activityUrl = `${serverLayout.urls.activity}/${body.activityId}`;
            logsOpen = true;
        }
    }

    const choose = (field: 'githubAppId' | 'dockerMode') => (value: ListboxValue) => {
        if (field === 'githubAppId') {
            form.githubAppId = value as number | string | null;
        } else {
            form.dockerMode = value === null ? null : String(value);
        }
    };
    const chooseBoolean = (field: 'isDedicated' | 'allowPullRequests') => (value: ListboxValue) => {
        form[field] = value === 'true';
    };
</script>

<ServerLayout {serverLayout} activeMenu="github-runners">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if !canBuild}
            <SettingsSection id="github-runners-section" title="GitHub Actions runners"
                helper="Each workflow job runs in a new container that is deleted after the job.">
                {#snippet actions()}
                    <ExperimentalBadge />
                    <AppLink class="button" href={urls.general}>
                        General settings
                        <ExternalLink />
                    </AppLink>
                {/snippet}
                <Empty size="sm" title="This server is not enabled for builds"
                    description="GitHub Actions runners need the Builds only or the Deployments and builds role. Change the server role in the General settings."
                    iconName="play-circle" />
            </SettingsSection>
        {:else if apps.length === 0}
            <Callout type="info" title="No organization GitHub App">
                Runners are registered at organization level. Add a GitHub App that belongs to an organization
                under Sources, and select "Run workflow jobs on your servers" when you register it.
            </Callout>
        {:else if !enabled}
            <SettingsSection id="github-runners-section" title="GitHub Actions runners"
                helper="Each workflow job runs in a new container that is deleted after the job.">
                {#snippet actions()}
                    <ExperimentalBadge />
                {/snippet}
                <Empty size="sm" title="Runners are disabled" description="Enable runners to take GitHub Actions workflow jobs on this server."
                    iconName="play-circle">
                    {#if isBuildServer}
                        <Button isHighlighted authDisabled={!canUpdate} disabled={!canUpdate} loading={toggling} onclick={toggleEnabled}>
                            Enable runners
                        </Button>
                    {:else}
                        <ModalConfirmation title="Enable runners on this server?" confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Enable runners"
                            warningMessage="This server also runs your resources. We do not recommend GitHub Actions runners here: workflow jobs use the same CPU, memory, and disk, and a heavy job can slow down or stop your resources. Use a server with the Builds only role for runners when you can."
                            actions={['Workflow jobs of the GitHub organization will run on this server next to your resources.']}
                            onsubmit={toggleEnabled}>
                            {#snippet trigger()}
                                <Button isHighlighted authDisabled={!canUpdate} disabled={!canUpdate}>
                                    Enable runners
                                </Button>
                            {/snippet}
                        </ModalConfirmation>
                    {/if}
                </Empty>
            </SettingsSection>
        {:else}
            <form onsubmit={(event) => { event.preventDefault(); save(); }} class="contents">
                <UnsavedBar dirty={formDirty} {saving} onsave={save} />
                <SettingsSection id="github-runners-section" title="GitHub Actions runners"
                    helper="Each workflow job runs in a new container that is deleted after the job. Use runs-on: [self-hosted, <your label>] in the workflow.">
                    {#snippet actions()}
                        <ExperimentalBadge />
                        {#if canUpdate}
                            <Button onclick={toggleEnabled} loading={toggling}>
                                Disable runners
                            </Button>
                        {/if}
                    {/snippet}

                    {#if !isBuildServer}
                        <Callout type="warning" title="Runners share this server with your resources" class="mb-4">
                            Workflow jobs use the same CPU, memory, and disk as the resources on this server. A heavy
                            job can slow down or stop them. Use a server with the Builds only role for runners when
                            you can.
                        </Callout>
                    {/if}
                    <div style={form.dockerMode === 'dind' ? undefined : 'display: none;'}>
                        <Callout type="warning" title="Use only for trusted repositories">
                            In the privileged Docker mode, a malicious workflow can take control of this server.
                            Use Isolated Docker (Sysbox) or No Docker to keep jobs away from the server. Every
                            repository of the organization can use these runners, public ones too.
                        </Callout>
                    </div>
                    <div style={isTrue(form.allowPullRequests) ? undefined : 'display: none;'} class="mt-4">
                        <Callout type="warning" title="Pull request jobs run on this server">
                            In a public repository, anyone can open a pull request and change its workflow. Turn
                            on approval for fork pull request workflows in the organization's Actions settings on
                            GitHub, and do not use the privileged Docker mode.
                        </Callout>
                    </div>

                    {#if selectedApp && selectedApp.missing.length > 0}
                        <Callout type="danger" title="The GitHub App is not ready" class="mt-4">
                            Update the App on GitHub, then click Refetch on the App's Permissions page. Missing:
                            <ul class="mt-1 list-disc pl-4">
                                {#each selectedApp.missing as requirement (requirement)}
                                    <li>{requirement}</li>
                                {/each}
                            </ul>
                            {#if selectedApp.links}
                                <div class="mt-2 flex flex-wrap gap-2">
                                    <a href={selectedApp.links.github} class="button" target="_blank" rel="noopener noreferrer">
                                        Update on GitHub
                                        <ExternalLink />
                                    </a>
                                    <AppLink href={selectedApp.links.permissions} class="button">
                                        Open App permissions
                                    </AppLink>
                                </div>
                            {/if}
                        </Callout>
                    {/if}

                    <div class="mt-4 grid gap-4 lg:grid-cols-2">
                        <Listbox id="githubAppId" label="GitHub App" required disabled={!canUpdate} options={appOptions}
                            value={form.githubAppId === null ? null : Number(form.githubAppId)} onchange={choose('githubAppId')}
                            helper="Organization GitHub App that receives the Workflow job webhook events." error={errors.githubAppId} />
                        <Input id="labels" label="Labels" required disabled={!canUpdate} placeholder="coolify"
                            helper="Comma-separated custom labels. Coolify also registers self-hosted and linux. Jobs must ask for at least one custom label."
                            bind:value={form.labels} dirty={isDirty('labels')} error={errors.labels} />
                        {#if isBuildServer}
                            <Listbox id="isDedicated" label="Application builds" disabled={!canUpdate}
                                options={[
                                    { value: 'false', label: 'Also build applications' },
                                    { value: 'true', label: 'Dedicated to runners' },
                                ]}
                                value={isTrue(form.isDedicated) ? 'true' : 'false'} onchange={chooseBoolean('isDedicated')}
                                helper="Dedicated servers are not used for application builds while runners are enabled." error={errors.isDedicated} />
                        {/if}
                        <Listbox id="allowPullRequests" label="Pull request jobs" disabled={!canUpdate}
                            options={[
                                { value: 'false', label: 'Refuse pull request jobs' },
                                { value: 'true', label: 'Run pull request jobs' },
                            ]}
                            value={isTrue(form.allowPullRequests) ? 'true' : 'false'} onchange={chooseBoolean('allowPullRequests')}
                            helper="Runners fail jobs that a pull request started (pull_request, pull_request_target, and review events) before any step runs. Push, schedule, and manual jobs always run. Applies to runners that start after you save."
                            error={errors.allowPullRequests} />
                    </div>
                </SettingsSection>

                <SettingsSection id="github-runners-resources-section" title="Resources" helper="Limits apply to the runner container and to its Docker sidecar.">
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input id="maxRunners" type="number" min="1" max="32" label="Parallel runners" required disabled={!canUpdate}
                            helper="Jobs wait in the queue when all runners are busy."
                            bind:value={form.maxRunners} dirty={isDirty('maxRunners')} error={errors.maxRunners} />
                        <Input id="cpuLimit" label="CPU limit" placeholder="2" disabled={!canUpdate}
                            helper="Number of CPUs for each runner. Empty means no limit."
                            bind:value={form.cpuLimit} dirty={isDirty('cpuLimit')} error={errors.cpuLimit} />
                        <Input id="memoryLimit" label="Memory limit" placeholder="4g" disabled={!canUpdate}
                            helper="Memory for each runner, for example 4g. Empty means no limit."
                            bind:value={form.memoryLimit} dirty={isDirty('memoryLimit')} error={errors.memoryLimit} />
                        <Listbox id="dockerMode" label="Docker in jobs" disabled={!canUpdate}
                            options={[
                                { value: 'dind', label: 'Docker (privileged, full host access)' },
                                { value: 'sysbox', label: 'Isolated Docker (Sysbox)' },
                                { value: 'none', label: 'No Docker (isolated, no container actions)' },
                            ]}
                            value={form.dockerMode} onchange={choose('dockerMode')}
                            error={errors.dockerMode}>
                            {#snippet helper()}
                                Docker: each job gets a private Docker daemon. The daemon runs privileged, so a job can get root access to this server. Use it only for trusted repositories.<br><br>Isolated Docker: each job gets a private Docker daemon in an unprivileged Sysbox container. Everything that needs Docker works, and root in the job has no rights on this server. Needs Sysbox on the server.<br><br>No Docker: jobs run in an unprivileged container. JavaScript actions, composite actions, and shell steps work. Docker container actions, services, container jobs, and docker commands fail.<br><br>The host Docker socket is never shared.
                            {/snippet}
                        </Listbox>
                        <Input id="runnerImage" label="Runner image" disabled={!canUpdate} placeholder={runnerImagePlaceholder}
                            helper="Empty uses the latest official runner image, which Coolify pulls for every runner. Set a tag, for example ghcr.io/actions/actions-runner:2.337.0, to pin a version, or use a custom image based on the official one to add tools. GitHub stops sending jobs to runners that are more than 30 days old."
                            bind:value={form.runnerImage} dirty={isDirty('runnerImage')} error={errors.runnerImage} />
                    </div>
                    <div style={form.dockerMode === 'sysbox' ? undefined : 'display: none;'} class="mt-4">
                        <div>
                            {#if sysboxInstalled === null}
                                <div>
                                    <Callout type="info" title="Checking Sysbox">
                                        Coolify checks if Sysbox is installed on this server.
                                    </Callout>
                                </div>
                            {:else if sysboxInstalled}
                                <Callout type="success" title="Sysbox is installed">
                                    Jobs get a private Docker daemon in an unprivileged container.
                                </Callout>
                            {:else}
                                <Callout type="warning" title="Sysbox is not installed">
                                    Isolated Docker needs the Sysbox runtime. Coolify installs Sysbox
                                    {sysboxVersion} from the official package
                                    (Debian and Ubuntu, kernel 5.12 or newer). Docker reloads its configuration, and
                                    running containers are not restarted.
                                    {#if canUpdate}
                                        <div class="mt-3">
                                            <Button onclick={installSysbox} loading={installing}>
                                                Install Sysbox
                                            </Button>
                                        </div>
                                    {/if}
                                </Callout>
                            {/if}
                        </div>
                    </div>
                </SettingsSection>

                <SettingsSection id="github-runners-timeouts-section" title="Timeouts" helper="All values are in minutes.">
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input id="capacityWaitTimeout" type="number" min="1" max="1440" label="Queue wait" required disabled={!canUpdate}
                            helper="A job that waits longer for a free runner is dropped."
                            bind:value={form.capacityWaitTimeout} dirty={isDirty('capacityWaitTimeout')} error={errors.capacityWaitTimeout} />
                        <Input id="idleTimeout" type="number" min="1" max="1440" label="Idle runner" required disabled={!canUpdate}
                            helper="A runner that gets no job in this time is removed."
                            bind:value={form.idleTimeout} dirty={isDirty('idleTimeout')} error={errors.idleTimeout} />
                        <Input id="jobTimeout" type="number" min="1" max="7200" label="Job" required disabled={!canUpdate}
                            helper="A job that runs longer is stopped."
                            bind:value={form.jobTimeout} dirty={isDirty('jobTimeout')} error={errors.jobTimeout} />
                    </div>
                </SettingsSection>
            </form>
            {#if canUpdate}
                <ProcessDialog title="Sysbox Installation Logs" closeWithX size="xl" bind:open={logsOpen} onclose={() => (activityUrl = null)}>
                    {#snippet content()}
                        <ActivityLog url={activityUrl} fullHeight onfinished={() => checkSysbox()} />
                    {/snippet}
                </ProcessDialog>
            {/if}
        {/if}

        {#if canBuild && enabled && executions}
            <SettingsSection id="github-runners-executions-section" title="Runner history"
                helper="Queued jobs, active runners, and their results. The first page updates every 10 seconds." flush>
                <GithubRunnerExecutions {executions} {canUpdate} urls={{ executions: urls.executions, cancel: urls.cancel }} />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
