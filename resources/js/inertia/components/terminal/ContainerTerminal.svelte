<script lang="ts" module>
    import type { TerminalConfig } from './bridge.svelte';

    /** The `terminal` prop of Web\Terminal\ContainerTerminalController. */
    export type ContainerTerminalProps = {
        config: TerminalConfig;
        /** Server and Node pages only: the server and whether its terminal can open. */
        serverName?: string;
        available?: boolean;
        urls: { containers?: string; connect: string; keepAlive: string };
    };
</script>

<script lang="ts">
    // livewire/project/shared/execute-container-command.blade.php without the heading and the sidebar: the container
    // picker (or the server) in the toolbar, the mode and theme selectors, and the terminal.
    import { onMount } from 'svelte';
    import { requestJson } from '@/components/server/api';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { TerminalBridge, type TerminalMode } from './bridge.svelte';
    import ModeSelector from './ModeSelector.svelte';
    import TerminalSession from './TerminalSession.svelte';
    import ThemeSelector from './ThemeSelector.svelte';
    import { themeAccents } from './themes';
    import { ConsoleToolbar } from './toolbar.svelte';

    type ContainerOption = { value: string; label: string; name: string; server: string };

    let { type, terminal }: { type: 'application' | 'database' | 'service' | 'server' | 'node' | 'cluster-application' | 'cluster-stack'; terminal: ContainerTerminalProps } = $props();

    const bridge = new TerminalBridge();
    // A host terminal: a server, or a Node of a cluster.
    // svelte-ignore state_referenced_locally
    const isServer = type === 'server' || type === 'node';
    let containersLoaded = $state(isServer);
    let containers = $state<ContainerOption[]>([]);
    let selectedContainer = $state('default');
    let targetChosen = $state(false);
    let containerOpen = $state(false);
    // Terminal::$currentIdentifier: the container that the mode switch reconnects to.
    let lastTarget: string | null = null;

    const toolbar = new ConsoleToolbar(bridge, (mode) => {
        if (lastTarget) {
            void connect(lastTarget, mode);
        }
    });

    const consoleUnavailable = $derived(isServer ? !terminal.available : containersLoaded && containers.length === 0);
    const selectedContainerLabel = $derived(containers.find((option) => option.value === selectedContainer)?.label ?? 'Choose a container');

    $effect(() => toolbar.listen());

    onMount(() => {
        if (isServer) {
            if (!terminal.available) {
                return;
            }
            // x-on:terminal-websocket-ready.window: connect to the server once the websocket is open.
            let connected = false;
            bridge.onWebSocketReady = () => {
                if (!connected) {
                    connected = true;
                    void connectToServer();
                }
            };

            return () => (bridge.onWebSocketReady = null);
        }
        void loadContainers();
    });

    /** ExecuteContainerCommand::loadContainers(). */
    async function loadContainers(): Promise<void> {
        const body = terminal.urls.containers ? await requestJson<{ containers: ContainerOption[] }>(terminal.urls.containers, { method: 'POST' }) : null;
        containers = body?.containers ?? [];
        containersLoaded = true;
        if (containers.length === 1) {
            selectedContainer = containers[0].value;
            void connect(selectedContainer);
        } else if (containers.length > 1) {
            bridge.cancelAutoStart();
        }
    }

    /** ExecuteContainerCommand::connectToContainer() and Terminal::setMode(). */
    async function connect(target: string, mode: TerminalMode | null = null): Promise<void> {
        const answer = await bridge.start(terminal.urls.connect, { target, mode });
        if (answer?.target) {
            lastTarget = target;
        }
        if (answer?.token) {
            bridge.focus();
        }
    }

    /** ExecuteContainerCommand::connectToServer(). */
    async function connectToServer(): Promise<void> {
        const answer = await bridge.start(terminal.urls.connect, {});
        if (answer?.token) {
            bridge.focus();
        }
    }

    function selectContainer(value: string): void {
        bridge.beginSessionStart();
        selectedContainer = value;
        targetChosen = true;
        containerOpen = false;
        if (value !== 'default') {
            void connect(value);
        }
    }
</script>

{#if consoleUnavailable}
    <section class="mt-8 w-full max-w-none xl:mt-0">
        {#if isServer}
            <Empty size="lg" title="Terminal unavailable" description={type === 'node'
                ? 'This server is not ready for terminal access.'
                : 'This server is not functional or terminal access is disabled.'} iconName="browser-terminal" />
        {:else}
            <Empty size="lg" title="Terminal unavailable" description="No containers are running, or terminal access is disabled on the destination server."
                iconName="browser-terminal" />
        {/if}
    </section>
{:else}
    <section class="mt-8 mb-0! h-[calc(100dvh-8rem)] min-h-[32rem] w-full max-w-none xl:mt-0">
        <div data-terminal-session-canvas class="application-console-shell flex h-full min-h-0 flex-col overflow-hidden rounded-lg"
            data-console-theme={toolbar.consoleTheme} style="--terminal-scrollbar: {themeAccents[toolbar.consoleTheme]};">
            <header class="terminal-session-toolbar flex items-center gap-3 text-white select-none">
                {#if isServer}
                    <div class="terminal-session-target-trigger flex h-8 min-w-0 max-w-sm flex-1 items-center gap-2 rounded-md px-2.5 text-xs font-medium text-white/70">
                        <Reicon name="browser-terminal" class="size-3.5 shrink-0 text-white/55" />
                        <span class="min-w-0 truncate font-semibold text-white/80">{terminal.serverName}</span>
                    </div>
                {:else}
                    <div class="flex min-w-0 flex-1 items-center gap-2">
                        {#if containers.length === 1}
                            <div class="terminal-session-target-trigger flex h-8 min-w-0 max-w-sm items-center gap-2 rounded-md px-2.5 text-xs font-medium text-white/70">
                                <Reicon name="browser-terminal" class="size-3.5 shrink-0 text-white/55" />
                                <span class="min-w-0 truncate font-semibold text-white/80">{containers[0].name} · {containers[0].server}</span>
                            </div>
                        {:else if targetChosen}
                            <div class="relative min-w-0" use:clickOutside={() => (containerOpen = false)}>
                                <button type="button"
                                    class="terminal-session-target-trigger flex h-8 max-w-[34rem] min-w-48 items-center gap-2 rounded-md px-2.5 text-xs font-medium text-white/70 transition-colors hover:bg-white/[0.08] hover:text-white"
                                    onclick={() => (containerOpen = !containerOpen)}>
                                    <span class="min-w-0 flex-1 truncate text-left">{selectedContainerLabel}</span>
                                    <svg class="size-2.5 shrink-0 text-white/35" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                        <path d="m3.5 4.75 2.5 2.5 2.5-2.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                </button>
                                {#if containerOpen}
                                    <div class="terminal-target-picker terminal-target-list absolute top-11 left-0 z-50 max-h-72 w-80 overflow-y-auto rounded-lg border p-1 shadow-[var(--shadow-dropdown)]">
                                        {#each containers as option (option.value)}
                                            <button type="button"
                                                class="flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-[11px] text-white/65 transition-colors hover:bg-white/[0.07] hover:text-white"
                                                onclick={() => selectContainer(option.value)}>
                                                <span class="min-w-0 flex-1 truncate">{option.label}</span>
                                                {#if option.value === selectedContainer}
                                                    <svg class="size-3 shrink-0 text-[#fcd452]" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                                        <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                                                    </svg>
                                                {/if}
                                            </button>
                                        {/each}
                                    </div>
                                {/if}
                            </div>
                        {/if}
                    </div>
                {/if}

                <div class="ml-auto flex items-center gap-2">
                    <ModeSelector attachAvailable={toolbar.attachAvailable} hasShell={toolbar.hasShell} mode={toolbar.terminalMode} bind:open={toolbar.modeOpen}
                        onselect={(mode) => toolbar.setTerminalMode(mode)} />
                    <ThemeSelector theme={toolbar.consoleTheme} bind:open={toolbar.themeOpen} onselect={(theme) => toolbar.setTheme(theme)} />
                </div>
            </header>

            <div class="terminal-session-panel flex min-h-0 flex-1 flex-col overflow-hidden p-3 sm:p-6">
                <div class="application-console-block min-h-0 flex-1">
                    {#if !isServer && containers.length > 1 && !targetChosen}
                        <div data-terminal-target-picker="launcher" class="absolute inset-0 z-20 flex items-start justify-start p-6 sm:p-10">
                            <div class="terminal-target-picker w-full max-w-md rounded-lg border p-2 shadow-[var(--shadow-dropdown)]">
                                <div class="px-2 pt-1 pb-2">
                                    <div class="text-sm font-semibold text-white/80">Start a terminal session</div>
                                    <div class="mt-0.5 text-[11px] text-white/45">Choose a container to start a session</div>
                                </div>
                                <div class="max-h-64 overflow-y-auto">
                                    {#each containers as option (option.value)}
                                        <button type="button"
                                            class="flex h-9 w-full items-center gap-2 rounded-md px-2 text-left text-[11px] text-white/65 transition-colors hover:bg-white/[0.07] hover:text-white"
                                            onclick={() => selectContainer(option.value)}>
                                            <Reicon name="layers" class="size-3.5 shrink-0 text-white/35" />
                                            <span class="min-w-0 flex-1 truncate">{option.label}</span>
                                        </button>
                                    {/each}
                                </div>
                            </div>
                        </div>
                    {/if}
                    <!-- Rendered once with auto-start, like the Livewire terminal: before the containers are known, or for the server. -->
                    <TerminalSession {bridge} config={terminal.config} keepAliveUrl={terminal.urls.keepAlive} autoStart />
                </div>
            </div>
        </div>
    </section>
{/if}
