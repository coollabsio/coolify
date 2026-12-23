<script lang="ts">
    // livewire/terminal/index.blade.php (Livewire Terminal\Index): pick a reachable server or one of its running
    // containers, then the terminal (livewire:project.shared.terminal) opens a session on it.
    import { onMount, tick } from 'svelte';
    import { requestJson } from '@/components/server/api';
    import { TerminalBridge, type TerminalConfig } from '@/components/terminal/bridge.svelte';
    import ModeSelector from '@/components/terminal/ModeSelector.svelte';
    import TerminalSession from '@/components/terminal/TerminalSession.svelte';
    import ThemeSelector from '@/components/terminal/ThemeSelector.svelte';
    import { themeAccents } from '@/components/terminal/themes';
    import { ConsoleToolbar } from '@/components/terminal/toolbar.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';

    type ServerOption = { uuid: string; name: string };
    type Target = { value: string; label: string; name: string; server: string; type: 'server' | 'container' };

    let { servers: initialServers, terminal }: {
        servers: ServerOption[];
        terminal: { config: TerminalConfig; urls: { targets: string; connect: string; keepAlive: string } };
    } = $props();

    const bridge = new TerminalBridge();
    // svelte-ignore state_referenced_locally
    let servers = $state<ServerOption[]>(initialServers);
    let containers = $state<{ uuid: string; name: string; serverUuid: string }[]>([]);
    let isLoadingContainers = $state(true);
    let selectedUuid = $state('default');
    let currentTargetLabel = $state('Select a server or container');
    let targetChosen = $state(false);
    let targetOpen = $state(false);
    let targetSearch = $state('');
    let searchDebounce: ReturnType<typeof setTimeout> | undefined;
    // Terminal::$currentIdentifier: the container that the mode switch reconnects to.
    let lastContainer: string | null = null;

    const toolbar = new ConsoleToolbar(bridge, (mode) => {
        if (lastContainer) {
            void bridge.start(terminal.urls.connect, { target: lastContainer, mode });
        }
    });

    // $terminalOptions of the Blade view.
    const targets = $derived.by<Target[]>(() => {
        if (isLoadingContainers) {
            return [];
        }
        return servers.flatMap((server) => [
            { value: server.uuid, label: `${server.name} · Server`, name: server.name, server: server.name, type: 'server' as const },
            ...containers
                .filter((container) => container.serverUuid === server.uuid)
                .map((container) => ({ value: container.uuid, label: `${server.name} · ${container.name}`, name: container.name, server: server.name, type: 'container' as const })),
        ]);
    });
    const multipleServers = $derived(servers.length > 1);
    const filteredTargetGroups = $derived.by(() => {
        const query = targetSearch.trim().toLowerCase();
        const matching = query ? targets.filter((target) => target.label.toLowerCase().includes(query)) : targets;

        return [
            { type: 'server', label: 'Servers', targets: matching.filter((target) => target.type === 'server') },
            { type: 'container', label: 'Containers', targets: matching.filter((target) => target.type === 'container') },
        ].filter((group) => group.targets.length > 0);
    });
    const sessionView = $derived(selectedUuid !== 'default');

    $effect(() => toolbar.listen());

    onMount(() => {
        void loadContainers();
    });

    /** Index::loadContainers(). */
    async function loadContainers(): Promise<void> {
        try {
            const body = await requestJson<{ servers: ServerOption[]; containers: { uuid: string; name: string; serverUuid: string }[]; error: string | null }>(
                terminal.urls.targets,
                { method: 'POST' },
            );
            if (body) {
                servers = body.servers;
                containers = body.containers;
                if (body.error) {
                    toast('error', 'Error', body.error);
                }
            }
        } finally {
            isLoadingContainers = false;
        }
    }

    // x-model.debounce.100ms="targetSearch"
    function onSearchInput(event: Event): void {
        const value = (event.target as HTMLInputElement).value;
        clearTimeout(searchDebounce);
        searchDebounce = setTimeout(() => (targetSearch = value), 100);
    }

    /** selectTarget() of the Blade view, then Index::updatedSelectedUuid() / connectToContainer(). */
    async function selectTarget(target: Target): Promise<void> {
        bridge.beginSessionStart();
        currentTargetLabel = target.label;
        targetChosen = true;
        targetOpen = false;
        targetSearch = '';
        selectedUuid = target.value;
        // The terminal of the session view must listen before the token arrives.
        await tick();
        const answer = await bridge.start(terminal.urls.connect, { target: target.value });
        if (answer?.target && target.type === 'container') {
            lastContainer = target.value;
        }
    }
</script>

{#snippet targetIcon(type: string, iconClass: string)}
    {#if type === 'server'}
        <Reicon name="servers" class={iconClass} />
    {:else}
        <Reicon name="layers" class={iconClass} />
    {/if}
{/snippet}

{#snippet emptyMatches(className: string)}
    {#if filteredTargetGroups.length === 0}
        <div class={className}>No matching targets</div>
    {/if}
{/snippet}

<div class={[sessionView && 'terminal-page', 'application-settings-form']}>
    <header class="terminal-page-header shrink-0">
        <div class="flex items-center gap-2">
            <h1 class="text-[24px]! leading-7! font-semibold! tracking-tight!">Terminal</h1>
            <Helper>
                {#snippet helper()}
                    If you cannot connect, confirm the server is reachable and that the terminal port is open on the firewall.<br><br><a class="underline" href="https://coolify.io/docs/knowledge-base/server/firewall/#terminal" target="_blank" rel="noopener noreferrer">Documentation</a>
                {/snippet}
            </Helper>
        </div>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            Run commands on reachable servers and containers from the browser.
        </p>
    </header>

    <section class={sessionView ? 'terminal-page-console min-h-0 w-full flex-1 overflow-hidden' : 'w-full'}>
        {#if !sessionView}
            <div data-terminal-target-canvas class="application-settings-workspace flex w-full min-w-0 flex-col">
                <SettingsSection class="terminal-target-card" title="Start a terminal session" flush
                    actions={!isLoadingContainers && servers.length > 0 ? targetFilter : undefined}>
                    {#if isLoadingContainers}
                        <div class="flex min-h-40 items-center justify-center gap-2 text-[13px] text-neutral-500 dark:text-fg-dim">
                            <Loading class="size-4" />
                            <span>Finding available servers and containers…</span>
                        </div>
                    {:else if servers.length === 0}
                        <Empty title="No terminal targets available" description="Connect a reachable server and enable terminal access to start a session." iconName="browser-terminal" />
                    {:else}
                        <div class="terminal-target-card-list">
                            {#each filteredTargetGroups as group (group.type)}
                                <section class="command-palette-section">
                                    <div class="terminal-target-group-label">
                                        <span>{group.label}</span>
                                        <span class="terminal-target-group-count">{group.targets.length}</span>
                                    </div>
                                    {#each group.targets as target (target.value)}
                                        <button type="button" class="command-palette-item cursor-pointer" onclick={() => selectTarget(target)}>
                                            {@render targetIcon(target.type, 'size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint')}
                                            <span class="command-palette-item-name min-w-0 flex-1">{target.name}</span>
                                            {#if multipleServers}
                                                <span class="terminal-target-item-server">{target.server}</span>
                                            {/if}
                                            <Reicon name="arrow-right" class="command-palette-item-chevron" />
                                        </button>
                                    {/each}
                                </section>
                            {/each}
                            {@render emptyMatches('px-3 py-8 text-center text-[13px] text-neutral-500 dark:text-fg-dim')}
                        </div>
                    {/if}
                </SettingsSection>
            </div>
        {:else}
            <div data-terminal-session-canvas class="application-console-shell flex h-full min-h-0 flex-col overflow-hidden rounded-lg"
                data-console-theme={toolbar.consoleTheme} style="--terminal-scrollbar: {themeAccents[toolbar.consoleTheme]};">
                <header class="terminal-session-toolbar flex items-center gap-3 text-white select-none">
                    <div class="relative flex min-w-0 flex-1 items-center gap-2" use:clickOutside={() => (targetOpen = false)}>
                        {#if isLoadingContainers}
                            <span class="min-w-0 truncate text-[11px] font-semibold text-white/55">Loading targets…</span>
                            <svg class="size-3 shrink-0 animate-spin text-white/40" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                                <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                            </svg>
                        {:else if servers.length === 0}
                            <Reicon name="browser-terminal" class="size-3.5 shrink-0 text-white/55" />
                            <span class="min-w-0 truncate text-[11px] font-semibold text-white/55">No terminal targets</span>
                        {:else}
                            {#if targetChosen}
                                <button type="button"
                                    class="terminal-session-target-trigger flex h-8 min-w-0 max-w-sm cursor-pointer items-center gap-2 rounded-md px-2.5 text-left text-xs font-medium text-white/70 transition-colors hover:bg-white/[0.08] hover:text-white"
                                    onclick={() => (targetOpen = !targetOpen)} aria-expanded={targetOpen} aria-label="Choose terminal target">
                                    <span class="min-w-0 truncate text-[11px] font-semibold text-white/80">{currentTargetLabel}</span>
                                    <svg class="size-2.5 shrink-0 text-white/35" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                        <path d="m3.5 4.75 2.5 2.5 2.5-2.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                </button>
                            {/if}

                            {#if targetOpen}
                                <div class="terminal-target-picker absolute top-11 left-0 z-50 w-80 overflow-hidden rounded-lg border shadow-[var(--shadow-dropdown)]">
                                    <div class="border-b border-white/[0.08] p-1.5">
                                        <div class="relative">
                                            <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2 size-3 -translate-y-1/2 text-white/35" />
                                            <input value={targetSearch} oninput={onSearchInput} type="search" placeholder="Filter targets…"
                                                class="h-7! w-full rounded-md! border-white/[0.08]! bg-white/[0.05]! py-0! pr-2! pl-7! text-[11px]! text-white! shadow-none! placeholder:text-white/30 focus:border-accent! focus:ring-0!">
                                        </div>
                                    </div>
                                    <div class="terminal-target-list max-h-72 overflow-y-auto p-1">
                                        {#each filteredTargetGroups as group (group.type)}
                                            <section class="not-last:mb-1">
                                                <div class="px-2 py-1.5 text-[9px] font-semibold tracking-wider text-white/35 uppercase">{group.label}</div>
                                                {#each group.targets as target (target.value)}
                                                    <button type="button"
                                                        class="flex min-h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[11px] text-white/65 transition-colors hover:bg-white/[0.07] hover:text-white"
                                                        onclick={() => selectTarget(target)}>
                                                        {@render targetIcon(target.type, 'size-3.5 shrink-0 text-white/35')}
                                                        <span class="min-w-0 flex-1 truncate">{target.label}</span>
                                                        {#if selectedUuid === target.value}
                                                            <svg class="size-3 text-[#fcd452]" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                                <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                                                            </svg>
                                                        {/if}
                                                    </button>
                                                {/each}
                                            </section>
                                        {/each}
                                        {@render emptyMatches('px-2 py-5 text-center text-[11px] text-white/35')}
                                    </div>
                                </div>
                            {/if}
                        {/if}
                    </div>

                    <div class="ml-auto flex items-center gap-2">
                        <ModeSelector attachAvailable={toolbar.attachAvailable} hasShell={toolbar.hasShell} mode={toolbar.terminalMode} bind:open={toolbar.modeOpen}
                            onselect={(mode) => toolbar.setTerminalMode(mode)} />
                        <ThemeSelector theme={toolbar.consoleTheme} bind:open={toolbar.themeOpen} onselect={(theme) => toolbar.setTheme(theme)} />
                    </div>
                </header>

                <div class="terminal-session-panel flex min-h-0 flex-1 flex-col overflow-hidden p-3 sm:p-6">
                    <div class="application-console-block min-h-0 flex-1 overflow-hidden">
                        {#if isLoadingContainers}
                            <div class="flex h-full min-h-0 items-center justify-center">
                                <div class="terminal-loading-label flex items-center gap-2">
                                    <svg class="size-3 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                        <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                                        <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                                    </svg>
                                    <span>Loading servers and containers…</span>
                                </div>
                            </div>
                        {:else if servers.length === 0}
                            <div class="flex h-full min-h-0 items-center justify-center bg-[#141414] px-4">
                                <Empty size="lg" title="No terminal targets available" description="Connect a reachable server and enable terminal access to start a session."
                                    iconName="browser-terminal" />
                            </div>
                        {:else}
                            <TerminalSession {bridge} config={terminal.config} keepAliveUrl={terminal.urls.keepAlive} />
                        {/if}
                    </div>
                </div>
            </div>
        {/if}
    </section>
</div>

{#snippet targetFilter()}
    <div class="relative w-full sm:w-64">
        <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
        <input value={targetSearch} oninput={onSearchInput} type="search" placeholder="Filter targets" aria-label="Filter terminal targets"
            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
        {#if targetSearch}
            <button onclick={() => (targetSearch = '')} type="button"
                class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                aria-label="Clear target filter">
                <span class="text-sm leading-none">×</span>
            </button>
        {/if}
    </div>
{/snippet}
