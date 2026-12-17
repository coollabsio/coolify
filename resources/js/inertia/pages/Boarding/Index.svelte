<script module lang="ts">
    export { default as layout } from '@/components/boarding/BoardingLayout.svelte';
</script>

<script lang="ts">
    // livewire/boarding/index.blade.php (Livewire\Boarding\Index): the steps of the onboarding. The step and the
    // chosen records are the query of the page (Livewire #[Url]); each action posts them to
    // Web\Boarding\OnboardingController, which answers with the next step or with the page and an error.
    import { router } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import BoardingProgress from '@/components/boarding/Progress.svelte';
    import BoardingStep from '@/components/boarding/Step.svelte';
    import type { CloudProvider } from '@/components/cloud-provider-token/CreateForm.svelte';
    import TokenPicker, { type ProviderToken } from '@/components/server-create/TokenPicker.svelte';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import CheckpointItem from '@/components/server/CheckpointItem.svelte';
    import ValidateAndInstall from '@/components/server/ValidateAndInstall.svelte';
    import FeedbackForm from '@/components/shell/Feedback/FeedbackForm.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Collapsible from '@/components/ui/Collapsible.svelte';
    import Highlighted from '@/components/ui/Highlighted.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    type State = {
        step: string;
        selectedServerType: string | null;
        selectedExistingPrivateKey: number | null;
        privateKeyType: string | null;
        selectedExistingServer: number | null;
        selectedProject: number | null;
    };
    type Provider = { provider: CloudProvider; label: string; tokens: ProviderToken[]; tokenStoreUrl: string };

    let {
        state: boarding,
        isCloud,
        minDockerVersion,
        defaults,
        privateKeys,
        generatedKey,
        createdServer,
        projects,
        createdProject,
        providers,
        validation,
        errors = {},
        teamId = null,
        urls,
    }: {
        state: State;
        isCloud: boolean;
        minDockerVersion: string;
        defaults: { privateKeyName: string; remoteServerName: string };
        privateKeys: ListboxOption[];
        generatedKey: { name: string; description: string; private: string; public: string } | null;
        createdServer: {
            id: number;
            uuid: string;
            name: string;
            ip: string;
            port: number;
            user: string;
            publicKey: string | null;
            stepUrl: string;
            activityUrl: string;
        } | null;
        projects: ListboxOption[];
        createdProject: { id: number; name: string } | null;
        providers: Record<'hetzner' | 'vultr' | 'digital-ocean' | 'hostinger', Provider> | null;
        validation: { serverReachable: boolean; attempts: number; activityUrl: string | null };
        errors?: Record<string, string>;
        teamId?: number | null;
        urls: { onboarding: string; dashboard: string; actions: string; hetznerLogo: string };
    } = $props();

    // ---- Form state. It stays across the posts of the page (preserveState), like the Livewire component state.
    // svelte-ignore state_referenced_locally
    let privateKeyName = $state(generatedKey?.name ?? defaults.privateKeyName);
    let privateKeyDescription = $state<string>('');
    let privateKey = $state('');
    let publicKey = $state('');
    // svelte-ignore state_referenced_locally
    let remoteServerName = $state(defaults.remoteServerName);
    let remoteServerHost = $state('');
    let remoteServerDescription = $state('');
    // svelte-ignore state_referenced_locally
    let remoteServerPort = $state<string | number>(createdServer?.port ?? 22);
    // svelte-ignore state_referenced_locally
    let remoteServerUser = $state(createdServer?.user ?? 'root');
    // svelte-ignore state_referenced_locally
    let selectedPrivateKey = $state<ListboxValue>(boarding.selectedExistingPrivateKey);
    // svelte-ignore state_referenced_locally
    let selectedProject = $state<ListboxValue>(boarding.selectedProject);

    // A new generated key pair (setPrivateKey('create')) or a new chosen record replaces the fields, like the
    // Livewire actions that set them.
    $effect(() => {
        if (generatedKey) {
            privateKeyName = generatedKey.name;
            privateKeyDescription = generatedKey.description;
            privateKey = generatedKey.private;
            publicKey = generatedKey.public;
        } else if (boarding.privateKeyType === 'own') {
            privateKey = '';
            publicKey = '';
        }
    });
    $effect(() => {
        selectedPrivateKey = boarding.selectedExistingPrivateKey;
    });
    $effect(() => {
        selectedProject = boarding.selectedProject;
    });
    $effect(() => {
        if (createdServer) {
            remoteServerPort = createdServer.port;
            remoteServerUser = createdServer.user;
        }
    });

    let busy = $state<string | null>(null);

    function post(action: string, data: Record<string, unknown> = {}): void {
        if (busy) {
            return;
        }
        busy = action;
        router.post(urls.actions.replace('__action__', action), { state: boarding, attempts: validation.attempts, ...data }, {
            preserveState: true,
            preserveScroll: true,
            onFinish: () => (busy = null),
        });
    }

    function submit(action: string, data: () => Record<string, unknown>): (event: SubmitEvent) => void {
        return (event) => {
            event.preventDefault();
            post(action, data());
        };
    }

    // ---- Server validation (Livewire\Server\ValidateAndInstall in a process dialog).
    let validationOpen = $state(false);
    let validator = $state<ReturnType<typeof ValidateAndInstall>>();
    async function startValidation(): Promise<void> {
        validationOpen = true;
        await tick();
        // installServer() dispatches init with $install (true), so the tries start at 1.
        validator?.start(1);
    }

    const cardButton = 'group relative cursor-pointer min-h-36 rounded-[10px] border border-neutral-200 bg-white p-4 text-left shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]';
    const providerCard = 'group relative cursor-pointer flex h-full min-h-36 flex-col rounded-[10px] border border-neutral-200 bg-white p-4 text-left shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:hover:border-white/[0.14]';
    const infoBadge = 'absolute top-3 right-3 flex size-6 items-center justify-center rounded-full border border-neutral-200 text-[11px] font-semibold text-neutral-500 hover:border-coollabs/35 hover:text-coollabs dark:border-white/[0.1] dark:text-fg-dim dark:hover:border-brand-light/30 dark:hover:text-brand-light';
    const pillButton = 'inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-[12px] font-medium text-neutral-500 transition-colors hover:bg-white hover:text-coollabs dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-brand-light';
    const pillGroup = 'inline-flex flex-wrap items-center justify-center gap-0.5 rounded-lg border border-neutral-200 bg-neutral-50 p-0.5 dark:border-white/[0.08] dark:bg-white/[0.05]';
    const codeClass = 'text-xs bg-coolgray-300 dark:bg-coolgray-400 px-1 py-0.5 rounded';

    const welcomeItems = [
        { icon: 'servers', title: 'Server connection', description: 'Connect through SSH to host your resources.' },
        { icon: 'settings', title: 'Docker environment', description: 'Validate and configure the deployment runtime.' },
        { icon: 'projects', title: 'Project structure', description: 'Create a project and its first environment.' },
    ];
    const validationCheckpoints = $derived([
        { icon: 'keys', title: 'Test SSH connection', description: 'Verify key-based authentication' },
        { icon: 'servers', title: 'Check OS compatibility', description: 'Verify supported Linux distribution' },
        { icon: 'layers', title: 'Install Docker Engine', description: `Auto-install if version ${minDockerVersion}+ not found` },
        { icon: 'globe', title: 'Configure network', description: 'Set up Docker networks and proxy' },
    ]);

    function stopInfo(event: Event): void {
        event.stopPropagation();
    }
    function infoKeydown(event: KeyboardEvent): void {
        if (event.key === 'Enter') {
            event.stopPropagation();
        } else if (event.key === ' ') {
            event.preventDefault();
            event.stopPropagation();
        }
    }
</script>

{#snippet helpModal()}
    <Modal title="Need Help?">
        {#snippet trigger()}
            <button type="button" class={pillButton}>
                <Reicon name="feedback" class="size-3.5 shrink-0" />
                Contact support
            </button>
        {/snippet}
        <FeedbackForm />
    </Modal>
{/snippet}

{#snippet authorizedKeys()}<code class={codeClass}>~/.ssh/authorized_keys</code>{/snippet}

{#snippet providerModal(type: 'hetzner' | 'vultr' | 'digital-ocean' | 'hostinger', title: string, cardTitle: string, cardDescription: string, cardClass: string)}
    {#if providers}
        {@const provider = providers[type]}
        <Modal {title} isFullWidth>
            {#snippet trigger()}
                <div class="{providerCard} {cardClass}">
                    <div class="flex h-full flex-col gap-4 text-left">
                        {#if type === 'hetzner'}
                            <img src={urls.hetznerLogo} alt="Hetzner" class="size-10 shrink-0">
                        {:else if type === 'vultr'}
                            <img src="https://www.vultr.com/media/logo_ondark.svg" alt="Vultr"
                                class="h-10 w-28 shrink-0 object-contain object-left">
                        {:else if type === 'digital-ocean'}
                            <svg class="size-10 shrink-0" fill="#0080FF" role="img" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                <title>DigitalOcean</title>
                                <path
                                    d="M12.04 0C5.408-.02.005 5.37.005 11.992h4.638c0-4.923 4.882-8.731 10.064-6.855a6.95 6.95 0 014.147 4.148c1.889 5.177-1.924 10.055-6.84 10.064v-4.61H7.391v4.623h4.61V24c7.86 0 13.967-7.588 11.397-15.83-1.115-3.59-3.985-6.446-7.575-7.575A12.8 12.8 0 0012.039 0zM7.39 19.362H3.828v3.564H7.39zm-3.563 0v-2.978H.85v2.978z" />
                            </svg>
                        {:else}
                            <svg class="size-10 shrink-0 text-[#673de6]" viewBox="0 0 26 30" fill="none" xmlns="http://www.w3.org/2000/svg" role="img"
                                aria-label="Hostinger">
                                <title>Hostinger</title>
                                <path fill-rule="evenodd" clip-rule="evenodd"
                                    d="M0.000249566 14.046V0.000497794L6.99464 3.78046V10.1086L16.2538 10.1132L23.3617 14.046H0.000249566ZM18.1472 8.95059V0L25.3302 3.68591V13.1797L18.1472 8.95059ZM18.1472 26.1177V19.8441L8.81663 19.8376C8.82534 19.8793 1.59081 15.8418 1.59081 15.8418L25.3302 15.9547V30L18.1472 26.1177ZM0 26.1177L0.000248849 16.9393L6.99464 21.0683V29.8033L0 26.1177Z"
                                    fill="currentColor" />
                            </svg>
                        {/if}
                        <div class="min-h-0 flex-1">
                            <h3 class="mb-1 text-[14px] font-semibold">{cardTitle}</h3>
                            <p class="text-sm dark:text-neutral-400">
                                {cardDescription}
                            </p>
                        </div>
                    </div>
                </div>
            {/snippet}
            <!-- Step 1 of Livewire\Server\New\By*: the token. A chosen token opens the server form of "New server". -->
            <div class="w-full">
                <TokenPicker provider={provider.provider} providerLabel={provider.label} tokens={provider.tokens}
                    {teamId} tokenStoreUrl={provider.tokenStoreUrl} />
            </div>
        </Modal>
    {/if}
{/snippet}

<section class="application-settings-form w-full py-6">
    <div class="flex w-full flex-col items-center space-y-6">
        {#if boarding.step === 'welcome'}
            <div class="w-full max-w-3xl">
                <div class="mb-6 text-center">
                    <h1 class="text-2xl! font-semibold!">Welcome to Coolify</h1>
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        Connect your first server and start deploying in minutes.
                    </p>
                </div>

                <SettingsSection title="What you will set up" flush>
                    <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                        {#each welcomeItems as item (item.title)}
                            <div class="flex min-h-14 items-center gap-3 px-4 py-3">
                                <span
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                    <Reicon name={item.icon} class="size-4" />
                                </span>
                                <span class="min-w-0">
                                    <span class="block text-[13px] font-semibold">{item.title}</span>
                                    <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">{item.description}</span>
                                </span>
                            </div>
                        {/each}
                    </div>
                </SettingsSection>

                <div class="mt-5 flex flex-col items-center gap-4">
                    <Button class="w-full justify-center sm:w-auto sm:min-w-36" onclick={() => post('explanation')} isHighlighted>
                        Continue
                    </Button>
                    <div class={pillGroup}>
                        <button type="button" onclick={() => post('skip')} class={pillButton}>
                            <Reicon name="arrow-right" class="size-3.5 shrink-0" />
                            Skip setup
                        </button>
                        {@render helpModal()}
                    </div>
                </div>
            </div>
        {:else if boarding.step === 'explanation'}
            <BoardingProgress currentStep={0} />
            <BoardingStep title="Platform Overview">
                {#snippet question()}
                    Coolify automates deployment and infrastructure management on your own servers. Deploy applications
                    from Git, manage databases, and monitor everything without vendor lock-in.
                {/snippet}
                {#snippet explanation()}
                    <p>
                        <Highlighted text="Automation:" /> Coolify handles server configuration, Docker management,
                        and
                        deployments automatically.
                    </p>
                    <p>
                        <Highlighted text="Self-hosted:" /> All data and configurations live on your infrastructure.
                        Works offline except for external integrations.
                    </p>
                    <p>
                        <Highlighted text="Monitoring & Alerts:" /> Get real-time notifications via Discord, Telegram,
                        Email, and other platforms.
                    </p>
                {/snippet}
                {#snippet actions()}
                    <Button class="w-full justify-center lg:w-auto" onclick={() => post('explanation')} isHighlighted>
                        Continue
                    </Button>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'select-server-type'}
            <BoardingProgress currentStep={1} />
            <BoardingStep title="Choose Server Type">
                {#snippet question()}
                    Select where to deploy your applications and databases. You can add more servers later.
                {/snippet}
                {#snippet actions()}
                    <div class="w-full space-y-6">
                        <section>
                            <h3 class="text-base font-semibold">Add a server</h3>
                            <p class="mb-3 text-sm text-neutral-500 dark:text-neutral-400">Use this machine or connect a server you already manage.</p>
                            <div class="grid w-full grid-cols-1 gap-4 lg:grid-cols-2">
                                <button class={cardButton} onclick={() => post('server-type', { type: 'localhost' })}>
                                    <span role="button" tabindex="0" aria-label="About this machine"
                                        data-tooltip="The machine running Coolify. Not recommended for production workloads due to resource contention."
                                        onclick={stopInfo} onkeydown={infoKeydown} class={infoBadge}>i</span>
                                    <div class="flex flex-col gap-4 text-left">
                                        <svg class="size-10" xmlns="http://www.w3.org/2000/svg" fill="none"
                                            viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                            <path stroke-linecap="round" stroke-linejoin="round"
                                                d="M5.25 14.25h13.5m-13.5 0a3 3 0 01-3-3m3 3a3 3 0 100 6h13.5a3 3 0 100-6m-16.5-3a3 3 0 013-3h13.5a3 3 0 013 3m-19.5 0a4.5 4.5 0 01.9-2.7L5.737 5.1a3.375 3.375 0 012.7-1.35h7.126c1.062 0 2.062.5 2.7 1.35l2.587 3.45a4.5 4.5 0 01.9 2.7m0 0a3 3 0 01-3 3m0 3h.008v.008h-.008v-.008zm0-6h.008v.008h-.008v-.008zm-3 6h.008v.008h-.008v-.008zm0-6h.008v.008h-.008v-.008z" />
                                        </svg>
                                        <div>
                                            <h3 class="mb-1 text-[14px] font-semibold">This machine</h3>
                                            <p class="text-sm dark:text-neutral-400">
                                                Deploy on the server running Coolify. Best for testing and single-server setups.
                                            </p>
                                        </div>
                                    </div>
                                </button>

                                <button class={cardButton} onclick={() => post('server-type', { type: 'remote' })}>
                                    <span role="button" tabindex="0" aria-label="About remote servers"
                                        data-tooltip="Any SSH-accessible server, including cloud VPS, bare metal, and self-hosted infrastructure."
                                        onclick={stopInfo} onkeydown={infoKeydown} class={infoBadge}>i</span>
                                    <div class="flex flex-col gap-4 text-left">
                                        <svg class="size-10" xmlns="http://www.w3.org/2000/svg" fill="none"
                                            viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                            <path stroke-linecap="round" stroke-linejoin="round"
                                                d="M2.25 15a4.5 4.5 0 004.5 4.5H18a3.75 3.75 0 001.332-7.257 3 3 0 00-3.758-3.848 5.25 5.25 0 00-10.233 2.33A4.502 4.502 0 002.25 15z" />
                                        </svg>
                                        <div>
                                            <h3 class="mb-1 text-[14px] font-semibold">IP address or domain</h3>
                                            <p class="text-sm dark:text-neutral-400">
                                                Connect via SSH using a server IP address or domain.
                                            </p>
                                        </div>
                                    </div>
                                </button>
                            </div>
                        </section>

                        {#if providers}
                            <section>
                                <h3 class="text-base font-semibold">Provision a server</h3>
                                <p class="mb-3 text-sm text-neutral-500 dark:text-neutral-400">Create a server with a cloud provider.</p>
                                <div class="grid w-full grid-cols-1 gap-4 lg:grid-cols-2">
                                    {@render providerModal('hetzner', 'Connect a Hetzner Server', 'Hetzner Cloud', 'Deploy servers directly from your Hetzner Cloud account.', 'dark:bg-white/[0.05]')}
                                    {@render providerModal('vultr', 'Connect a Vultr Server', 'Vultr Cloud', 'Deploy servers directly from your Vultr account.', 'dark:bg-white/[0.05]')}
                                    {@render providerModal('digital-ocean', 'Connect a DigitalOcean Server', 'DigitalOcean', 'Deploy servers directly from your DigitalOcean account.', 'dark:bg-white/[0.05]')}
                                    {@render providerModal('hostinger', 'Connect a Hostinger Server', 'Hostinger', 'Deploy servers directly from your Hostinger account.', 'dark:bg-white/[0.025]')}
                                </div>
                            </section>
                        {/if}
                    </div>

                    {#if !validation.serverReachable}
                        <div class="mt-6 p-4 border border-error rounded-lg text-gray-800 dark:text-gray-200">
                            <h2 class="text-lg font-bold mb-2">Server is not reachable</h2>
                            <p class="mb-4">Please check the connection details below and correct them if they are
                                incorrect.</p>

                            <div class="grid grid-cols-1 md:grid-cols-2 gap-4 mb-4">
                                <Input placeholder="Default is 22" label="Port" id="remoteServerPort"
                                    bind:value={remoteServerPort} error={errors.remoteServerPort} />
                                <div>
                                    <Input placeholder="Default is root" label="User" id="remoteServerUser"
                                        bind:value={remoteServerUser} error={errors.remoteServerUser} />
                                    <p class="text-xs mt-1">
                                        Non-root user is experimental:
                                        <a class="font-bold underline" target="_blank"
                                            href="https://coolify.io/docs/knowledge-base/server/non-root-user">docs</a>
                                    </p>
                                </div>
                            </div>

                            <div class="mb-4">
                                <p class="mb-2">If the connection details are correct, please ensure:</p>
                                <ul class="list-disc list-inside">
                                    <li>The correct public key is in your <code
                                            class="bg-red-200 dark:bg-red-900 px-1 rounded-sm">~/.ssh/authorized_keys</code>
                                        file for the specified user</li>
                                    <li>Or skip the boarding process and manually add a new private key to Coolify and
                                        the server</li>
                                </ul>
                            </div>

                            <p class="mb-4">
                                For more help, check this <a target="_blank" class="underline font-semibold"
                                    href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a>.
                            </p>

                            <Input readonly id="serverPublicKey" class="mb-4" label="Current Public Key"
                                value={createdServer?.publicKey ?? ''} />

                            <Button class="w-full justify-center" isHighlighted
                                onclick={() => post('check-again', { remoteServerPort, remoteServerUser })}>
                                Check again
                            </Button>
                        </div>
                    {/if}
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'private-key'}
            <BoardingProgress currentStep={2} />
            <BoardingStep title="SSH Authentication">
                {#snippet question()}
                    Configure SSH key-based authentication for secure server access.
                {/snippet}
                {#snippet actions()}
                    {#if privateKeys.length > 0}
                        <div class="w-full space-y-4">
                            <div
                                class="rounded-[10px] border border-neutral-200 bg-neutral-50 p-4 dark:border-white/[0.08] dark:bg-white/[0.05]">
                                <form onsubmit={submit('existing-private-key', () => ({ privateKeyId: selectedPrivateKey }))}
                                    class="flex flex-col gap-3 sm:flex-row sm:items-end">
                                    <div class="min-w-0 flex-1">
                                        <Listbox id="selectedExistingPrivateKey" label="Existing SSH key" options={privateKeys}
                                            tooltip={false} bind:value={selectedPrivateKey} />
                                    </div>
                                    <Button type="submit">Use selected key</Button>
                                </form>
                            </div>
                            <div class="relative py-1">
                                <div class="absolute inset-0 flex items-center" aria-hidden="true">
                                    <div class="w-full border-t border-neutral-200 dark:border-white/[0.07]"></div>
                                </div>
                                <div class="relative flex justify-center">
                                    <span
                                        class="bg-[var(--coollabs-base)] px-2.5 text-[10px] font-semibold uppercase tracking-[0.08em] text-neutral-400 dark:text-fg-faint">
                                        Or
                                    </span>
                                </div>
                            </div>
                        </div>
                    {/if}
                    <div class="grid w-full grid-cols-1 gap-3 lg:grid-cols-2">
                        <button type="button"
                            class="group flex h-full min-h-28 items-start gap-3 rounded-[10px] border border-neutral-200 bg-white p-4 text-left shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                            onclick={() => post('private-key-type', { type: 'own' })}>
                            <span
                                class="flex size-9 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="keys" class="size-4" />
                            </span>
                            <span class="min-w-0">
                                <span class="block text-[13px] font-semibold">Use existing key</span>
                                <span class="mt-0.5 block text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                    Paste a private key you already manage.
                                </span>
                            </span>
                        </button>
                        <button type="button"
                            class="group flex h-full min-h-28 items-start gap-3 rounded-[10px] border border-neutral-200 bg-white p-4 text-left shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                            onclick={() => post('private-key-type', { type: 'create' })}>
                            <span
                                class="flex size-9 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="plus" class="size-4" />
                            </span>
                            <span class="min-w-0">
                                <span class="block text-[13px] font-semibold">Generate new key</span>
                                <span class="mt-0.5 block text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                    Create an ED25519 key pair in Coolify.
                                </span>
                            </span>
                        </button>
                    </div>
                {/snippet}
                {#snippet explanation()}
                    <p>
                        <Highlighted text="SSH Key Authentication:" /> Uses public-key cryptography for secure,
                        password-less server access.
                    </p>
                    <p>
                        <Highlighted text="Public Key Deployment:" /> Add the public key to your server's
                        {@render authorizedKeys()}
                        file.
                    </p>
                    <p>
                        <Highlighted text="Key Generation:" /> Coolify generates ED25519 keys by default for optimal
                        security and performance.
                    </p>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'create-private-key'}
            <BoardingProgress currentStep={2} />
            <BoardingStep title="SSH Key Configuration">
                {#snippet question()}
                    Configure your SSH key for server authentication.
                {/snippet}
                {#snippet actions()}
                    <form onsubmit={submit('private-key', () => ({ privateKeyName, privateKeyDescription, privateKey }))}
                        class="flex flex-col w-full gap-4">
                        <Input required placeholder="e.g., production-server-key" label="Key Name"
                            id="privateKeyName" bind:value={privateKeyName} error={errors.privateKeyName} />
                        <Input placeholder="Optional: Note what this key is used for" label="Description"
                            id="privateKeyDescription" bind:value={privateKeyDescription} error={errors.privateKeyDescription} />
                        {#if boarding.privateKeyType === 'create'}
                            <Textarea required readonly label="Private Key" id="privateKey" rows={8} bind:value={privateKey}
                                error={errors.privateKey} />
                            <Textarea rows={7} readonly label="Public Key" id="publicKey" bind:value={publicKey} />
                        {:else}
                            <Textarea required placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" label="Private Key"
                                id="privateKey" rows={8} bind:value={privateKey} error={errors.privateKey} />
                        {/if}
                        {#if boarding.privateKeyType === 'create'}
                            <div class="p-4 bg-warning/10 border border-warning rounded-lg">
                                <div class="flex gap-3">
                                    <svg class="size-5 text-warning flex-shrink-0 mt-0.5" xmlns="http://www.w3.org/2000/svg"
                                        viewBox="0 0 20 20" fill="currentColor">
                                        <path fill-rule="evenodd"
                                            d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495zM10 5a.75.75 0 01.75.75v3.5a.75.75 0 01-1.5 0v-3.5A.75.75 0 0110 5zm0 9a1 1 0 100-2 1 1 0 000 2z"
                                            clip-rule="evenodd" />
                                    </svg>
                                    <div>
                                        <p class="font-bold text-warning mb-1">Action Required</p>
                                        <p class="text-sm dark:text-white text-black">
                                            Copy the public key above and add it to your server's
                                            {@render authorizedKeys()}
                                            file.
                                        </p>
                                    </div>
                                </div>
                            </div>
                        {/if}
                        <Button type="submit" class="w-full lg:w-auto">Save SSH Key</Button>
                    </form>
                {/snippet}
                {#snippet explanation()}
                    <p>
                        <Highlighted text="Key Storage:" /> Private keys are encrypted at rest in Coolify's database.
                    </p>
                    <p>
                        <Highlighted text="Public Key Distribution:" /> Deploy the public key to
                        {@render authorizedKeys()}
                        on your target server for the specified user.
                    </p>
                    <p>
                        <Highlighted text="Key Format:" /> Supports ED25519, ECDSA, and RSA (2048 bits or more) key types in OpenSSH
                        format.
                    </p>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'create-server'}
            <BoardingProgress currentStep={2} />
            <BoardingStep title="Server Configuration">
                {#snippet question()}
                    Provide connection details for your remote server.
                {/snippet}
                {#snippet actions()}
                    <form onsubmit={submit('server', () => ({ remoteServerName, remoteServerHost, remoteServerDescription, remoteServerPort, remoteServerUser }))}
                        class="flex flex-col w-full gap-4">
                        <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
                            <Input required placeholder="e.g., production-app-server" label="Server Name"
                                id="remoteServerName" bind:value={remoteServerName} error={errors.remoteServerName} />
                            <Input required placeholder="IP address or hostname" label="IP Address/Hostname"
                                id="remoteServerHost" bind:value={remoteServerHost} error={errors.remoteServerHost} />
                        </div>
                        <Input placeholder="Optional: Note what this server hosts" label="Description"
                            id="remoteServerDescription" bind:value={remoteServerDescription} />

                        <Collapsible title="Advanced Settings" contentClass="grid grid-cols-1 gap-4 lg:grid-cols-2">
                            <Input placeholder="Default: 22" label="SSH Port" type="number"
                                id="remoteServerPort" bind:value={remoteServerPort} error={errors.remoteServerPort} />
                            <div>
                                <Input placeholder="Default: root" label="SSH User" id="remoteServerUser"
                                    bind:value={remoteServerUser} error={errors.remoteServerUser} />
                            </div>
                        </Collapsible>
                        <Button type="submit" class="w-full lg:w-auto">Validate Connection</Button>
                    </form>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'validate-server'}
            <BoardingProgress currentStep={2} />
            <BoardingStep title="Server Validation">
                {#snippet question()}
                    Coolify will automatically install Docker {minDockerVersion}+ if not present.
                {/snippet}
                {#snippet actions()}
                    <div class="flex w-full flex-col gap-4">
                        <div
                            class="overflow-hidden rounded-[10px] border border-neutral-200 dark:border-white/[0.08]">
                            <div
                                class="border-b border-neutral-200 px-4 py-2.5 dark:border-white/[0.08]">
                                <p
                                    class="text-[10px] font-semibold uppercase tracking-[0.08em] text-neutral-400 dark:text-fg-faint">
                                    Validation checkpoints
                                </p>
                            </div>
                            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                                {#each validationCheckpoints as checkpoint (checkpoint.title)}
                                    <CheckpointItem icon={checkpoint.icon} title={checkpoint.title}
                                        description={checkpoint.description} status="idle" />
                                {/each}
                            </div>
                        </div>

                        {#if validation.attempts > 0}
                            <section class="application-settings-section">
                                <header>
                                    <div class="flex items-center gap-2">
                                        <h3>Installing prerequisites</h3>
                                    </div>
                                </header>
                                <div class="application-settings-section-body">
                                    <ActivityLog url={validation.activityUrl} header="Prerequisites installation logs"
                                        onfinished={() => post('prerequisites-installed')} />
                                </div>
                            </section>
                        {/if}

                        {#if createdServer}
                            <ProcessDialog title="Server validation" closeWithX size="xl" bind:open={validationOpen}>
                                {#snippet content()}
                                    <ValidateAndInstall bind:this={validator} stepUrl={createdServer.stepUrl}
                                        activityUrl={createdServer.activityUrl} canUpdate dockerMinimumVersion={minDockerVersion}
                                        onclose={() => (validationOpen = false)} onvalidated={() => post('validate')} />
                                {/snippet}
                                <Button class="w-full justify-center" isHighlighted onclick={startValidation}>
                                    Start validation
                                </Button>
                            </ProcessDialog>
                        {/if}
                    </div>
                {/snippet}
                {#snippet explanation()}
                    <p>
                        <Highlighted text="Automated Setup:" /> Coolify installs Docker Engine, Docker Compose, and
                        configures system requirements automatically.
                    </p>
                    <p>
                        <Highlighted text="Version Requirements:" /> Minimum Docker Engine {minDockerVersion}.x
                        required.
                        <a target="_blank" class="underline hover:text-coollabs"
                            href="https://docs.docker.com/engine/install/#server">Manual installation guide</a>
                    </p>
                    <p>
                        <Highlighted text="System Configuration:" /> Sets up Docker networks, proxy configuration, and
                        resource monitoring.
                    </p>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'create-project'}
            <BoardingProgress currentStep={3} />
            <BoardingStep title="Project Setup">
                {#snippet question()}
                    {#if projects.length > 0}
                        You have existing projects. Select one or create a new project to organize your resources.
                    {:else}
                        Create your first project to organize applications, databases, and services.
                    {/if}
                {/snippet}
                {#snippet actions()}
                    <div class="w-full space-y-4">
                        <Button class="w-full justify-center" onclick={() => post('project')} isHighlighted>
                            Create "My First Project"
                        </Button>

                        {#if projects.length > 0}
                            <div class="relative">
                                <div class="absolute inset-0 flex items-center">
                                    <div class="w-full border-t border-neutral-300 dark:border-coolgray-400"></div>
                                </div>
                                <div class="relative flex justify-center text-sm">
                                    <span class="px-2 text-neutral-500 dark:text-neutral-400">Or use existing</span>
                                </div>
                            </div>
                            <form onsubmit={submit('existing-project', () => ({ projectId: selectedProject }))}
                                class="flex flex-col gap-3 sm:flex-row sm:items-end">
                                <div class="min-w-0 flex-1">
                                    <Listbox id="selectedProject" label="Existing project" options={projects}
                                        bind:value={selectedProject} />
                                </div>
                                <Button type="submit">Use selected project</Button>
                            </form>
                        {/if}
                    </div>
                {/snippet}
            </BoardingStep>
        {:else if boarding.step === 'create-resource'}
            <BoardingProgress currentStep={3} />
            <div class="w-full max-w-3xl">
                <div class="mb-6 text-center">
                    <div
                        class="mx-auto mb-4 flex size-12 items-center justify-center rounded-[10px] border border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
                        <Reicon name="check-circle" class="size-6" />
                    </div>
                    <h1 class="text-2xl! font-semibold!">Setup complete</h1>
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        Your server is connected and ready. Start deploying your first resource.
                    </p>
                </div>

                <div
                    class="overflow-hidden rounded-[10px] border border-neutral-200 dark:border-white/[0.08]">
                    <div class="border-b border-neutral-200 px-4 py-2.5 dark:border-white/[0.08]">
                        <p
                            class="text-[10px] font-semibold uppercase tracking-[0.08em] text-neutral-400 dark:text-fg-faint">
                            What's configured
                        </p>
                    </div>
                    <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                        <CheckpointItem status="success" title={`Server: ${createdServer?.name ?? ''}`}
                            description={createdServer?.ip ?? null} />
                        <CheckpointItem status="success" title={`Project: ${createdProject?.name ?? ''}`}
                            description="Production environment ready" />
                        <CheckpointItem status="success" title="Docker Engine"
                            description="Installed and running" />
                    </div>
                </div>

                <div class="mt-5 flex flex-col items-center gap-4">
                    <Button class="justify-center px-6" onclick={() => post('new-resource')} isHighlighted>
                        Deploy your first resource
                    </Button>
                    <div class={pillGroup}>
                        <button type="button" onclick={() => post('skip')} class={pillButton}>
                            <Reicon name="arrow-right" class="size-3.5 shrink-0" />
                            Go to dashboard
                        </button>
                        {@render helpModal()}
                    </div>
                </div>
            </div>
        {/if}
    </div>

    {#if boarding.step !== 'welcome' && boarding.step !== 'create-resource'}
        <div class="mx-auto mt-6 flex w-full max-w-3xl flex-col items-center gap-3">
            <div class={pillGroup}>
                <button type="button" onclick={() => post('skip')} class={pillButton}>
                    <Reicon name="arrow-right" class="size-3.5 shrink-0" />
                    Skip setup
                </button>
                <button type="button" onclick={() => router.visit(urls.onboarding)} class={pillButton}>
                    <Reicon name="restart" class="size-3.5 shrink-0" />
                    Restart
                </button>
                {@render helpModal()}
            </div>
        </div>
    {/if}
</section>
