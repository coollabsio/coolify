<script lang="ts">
    // livewire/server/validate-and-install.blade.php (Livewire\Server\ValidateAndInstall): the checkpoints of
    // "Validate and configure". Each step is one request to ServerShowController::validationStep(); an installation
    // shows its logs, and when it finished the validation starts again with the next try.
    import Button from '@/components/ui/Button.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import ActivityLog from './ActivityLog.svelte';
    import HtmlSegments, { type HtmlSegment } from '@/components/ui/HtmlSegments.svelte';
    import CheckpointItem, { type CheckpointStatus } from './CheckpointItem.svelte';
    import { requestJson } from '@/lib/http';
    import { showToasts, type ServerToast } from '@/lib/toast';

    type StepAnswer = {
        step: string;
        passed: boolean;
        dockerInstalled: boolean | null;
        composeInstalled: boolean | null;
        error: HtmlSegment[] | null;
        next: string | null;
        tries: number;
        installation: { step: string; activityId: number } | null;
        swarm: boolean;
        toasts: ServerToast[];
    };

    let {
        stepUrl,
        activityUrl,
        ask: initialAsk = false,
        canUpdate = false,
        dockerMinimumVersion,
        onclose,
        onvalidated,
    }: {
        stepUrl: string;
        /** The activity endpoint of ServerLayoutController (append /{id}). */
        activityUrl: string;
        /** Livewire $ask: a functional server asks before it is configured again. */
        ask?: boolean;
        canUpdate?: boolean;
        dockerMinimumVersion: string;
        onclose?: () => void;
        /** The server is validated (refreshServerShow). */
        onvalidated?: () => void;
    } = $props();

    // svelte-ignore state_referenced_locally
    let ask = $state(initialAsk);
    let uptime = $state<boolean | null>(null);
    let supportedOs = $state<boolean | null>(null);
    let prerequisites = $state<boolean | null>(null);
    let docker = $state<boolean | null>(null);
    let compose = $state<boolean | null>(null);
    let dockerVersion = $state<boolean | null>(null);
    let error = $state<HtmlSegment[] | null>(null);
    let isInstalling = $state(false);
    let installationStep = $state('Prerequisites');
    let installationUrl = $state<string | null>(null);
    let tries = 0;
    let run = 0;

    const showOs = $derived(!!uptime);
    const showPrerequisites = $derived(!!(uptime && supportedOs));
    const showDocker = $derived(!!(uptime && supportedOs && prerequisites));
    const showVersion = $derived(showDocker && !!compose);
    const validationComplete = $derived(!!(uptime && supportedOs && prerequisites && docker && compose && dockerVersion));

    function resolveStatus(value: boolean | null, visible: boolean, hasError: boolean): CheckpointStatus {
        if (!visible) {
            return 'pending';
        }
        if (value === true) {
            return 'success';
        }
        return hasError ? 'error' : 'running';
    }

    // Like the @continue of the Blade view, a step shows only when the step before it passed (`pending` = not shown).
    const checkpoints = $derived([
        { title: 'Server is reachable', description: 'Verify SSH connectivity and key-based authentication', status: resolveStatus(uptime, true, !!error && !uptime) },
        { title: 'Supported OS type', description: 'Confirm a supported Linux distribution', status: resolveStatus(supportedOs, showOs, !!error && showOs && !supportedOs) },
        { title: 'Prerequisites are installed', description: 'Install required system packages when missing', status: resolveStatus(prerequisites, showPrerequisites, !!error && showPrerequisites && !prerequisites) },
        { title: 'Docker is installed', description: 'Install or detect Docker Engine', status: resolveStatus(docker, showDocker, !!error && showDocker && !docker) },
        { title: 'Docker Compose is installed', description: 'Install or detect Docker Compose', status: resolveStatus(compose, showDocker, !!error && showDocker && !compose) },
        {
            title: 'Minimum Docker version',
            description: `Require Docker Engine ${dockerMinimumVersion} or newer`,
            status: resolveStatus(dockerVersion, showVersion, !!error && showVersion && dockerVersion !== null && !dockerVersion),
        },
    ]);

    /** Livewire init($data): resets the checkpoints and starts with the connection (unless it asks first). */
    export function start(numberOfTries = 0): void {
        run++;
        isInstalling = false;
        installationUrl = null;
        uptime = supportedOs = prerequisites = docker = compose = dockerVersion = null;
        error = null;
        tries = numberOfTries;
        if (!ask) {
            step('connection', run);
        }
    }

    async function step(name: string, currentRun: number): Promise<void> {
        const answer = await requestJson<StepAnswer>(stepUrl, { method: 'POST', data: { step: name, tries } });
        if (!answer || currentRun !== run) {
            return;
        }
        showToasts(answer.toasts);
        tries = answer.tries;
        if (name === 'connection') {
            uptime = answer.passed;
        } else if (name === 'os') {
            supportedOs = answer.passed;
        } else if (name === 'prerequisites') {
            prerequisites = answer.passed;
        } else if (name === 'docker') {
            docker = answer.dockerInstalled;
            compose = answer.composeInstalled;
        } else if (name === 'version' && !answer.swarm) {
            dockerVersion = answer.passed;
            if (answer.passed) {
                onvalidated?.();
            }
        }
        if (answer.error) {
            error = answer.error;
            return;
        }
        if (answer.installation) {
            installationStep = answer.installation.step;
            isInstalling = true;
            installationUrl = `${activityUrl}/${answer.installation.activityId}`;
            return;
        }
        if (answer.next) {
            step(answer.next, currentRun);
        }
    }

    /** The activity monitor sends `init` with the number of tries when the installation finished without an error. */
    function installationFinished(exitCode: number): void {
        if (exitCode === 0) {
            start(tries);
        }
    }

    function continueAfterAsking(): void {
        ask = false;
        start();
    }
</script>

<div class="flex h-full min-h-0 flex-col gap-4 overflow-y-auto scrollbar">
    {#if ask}
        <div class="rounded-[10px] border border-neutral-200 bg-neutral-50 px-4 py-3 text-[13px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-dim">
            This will revalidate the server, install or update Docker Engine, Docker Compose, and related
            configuration. Docker Engine will restart, so running containers may be briefly unreachable.
        </div>
        <Button isHighlighted onclick={continueAfterAsking}>Continue</Button>
    {:else}
        <div data-validation-checkpoints class="shrink-0 overflow-hidden rounded-[10px] border border-neutral-200 dark:border-white/[0.08]">
            <div class="border-b border-neutral-200 px-4 py-2.5 dark:border-white/[0.08]">
                <h3 class="text-[13px] font-medium text-neutral-600 dark:text-fg-dim">Validation checkpoints</h3>
            </div>
            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]" role="list" aria-label="Validation checkpoints">
                {#each checkpoints.filter((checkpoint) => checkpoint.status !== 'pending') as checkpoint (checkpoint.title)}
                    <CheckpointItem role="listitem" title={checkpoint.title} description={checkpoint.description} status={checkpoint.status} />
                {/each}
            </div>
        </div>

        {#if validationComplete}
            <div class="mt-auto flex shrink-0 items-center justify-between gap-3 rounded-[10px] border border-emerald-500/20 bg-emerald-500/[0.06] px-4 py-3">
                <div class="flex items-center gap-2 text-[13px] font-medium text-emerald-700 dark:text-emerald-300">
                    <Reicon name="check-circle" class="shrink-0" />
                    Validation complete
                </div>
                <Button onclick={() => onclose?.()}>Close</Button>
            </div>
        {:else if isInstalling}
            <section class="application-settings-section validation-installation-logs">
                <div class="application-settings-section-body">
                    <ActivityLog url={installationUrl} header="{installationStep} Installation Logs" onfinished={installationFinished} />
                </div>
            </section>
        {/if}

        {#if error !== null}
            <div class="rounded-[10px] border border-red-500/20 bg-red-500/[0.06] px-4 py-3 text-[13px] leading-5 text-red-700 dark:text-red-300">
                <div class="mb-1 flex items-center gap-2 text-[12px] font-semibold uppercase tracking-[0.06em]">
                    <Reicon name="alert-circle" class="size-3.5 shrink-0" />
                    Validation failed
                </div>
                <div class="font-mono text-[12px] leading-5 whitespace-pre-line"><HtmlSegments segments={error} /></div>
            </div>
            <Button authDisabled={!canUpdate} disabled={!canUpdate} onclick={() => start(0)}>
                <Reicon name="refresh" class="size-3.5" />
                Retry validation
            </Button>
        {/if}
    {/if}
</div>
