<script lang="ts">
    // livewire/project/shared/terminal.blade.php (variant "application"): the xterm terminal connected to the terminal
    // websocket server, run by the TerminalController of terminal-core.js. The bridge gives it the session token from
    // the JSON endpoints of the page.
    import { onDestroy, onMount, tick } from 'svelte';
    import { createTerminalState, terminalLoadingLabel, TerminalController } from '../../../terminal-core';
    import { createXterm } from '../../../terminal-xterm';
    import Empty from '@/components/ui/Empty.svelte';
    import { toast } from '@/lib/toast';
    import type { TerminalBridge, TerminalConfig } from './bridge.svelte';

    let { bridge, config, keepAliveUrl, autoStart = false }: {
        bridge: TerminalBridge;
        /** window.terminalConfig of the Blade view: the websocket address of the terminal server. */
        config: TerminalConfig;
        /** Terminal::keepTerminalPageAlive(): the poll that keeps the login session alive while a session runs. */
        keepAliveUrl: string;
        autoStart?: boolean;
    } = $props();

    const data = $state(createTerminalState());

    let root = $state<HTMLDivElement>();
    let terminalWrapper = $state<HTMLDivElement>();
    let terminalHost = $state<HTMLDivElement>();
    let consoleInput = $state<HTMLInputElement>();
    let keepAlive: ReturnType<typeof setInterval> | undefined;

    const consoleMode = $derived(bridge.terminalMode === 'attach');

    // svelte-ignore state_referenced_locally
    const controller = new TerminalController({
        state: data,
        autoStart,
        elements: {
            root: () => root,
            wrapper: () => terminalWrapper,
            terminal: () => terminalHost,
            consoleInput: () => consoleInput,
        },
        createXterm,
        nextTick: (callback) => void tick().then(callback),
        isConsoleMode: () => bridge.terminalMode === 'attach',
        getConfig: () => config,
        onError: (message) => toast('error', 'Error', message),
        onConnected: () => (bridge.connected = true),
        onDisconnected: () => (bridge.connected = false),
        onWebSocketReady: () => bridge.onWebSocketReady?.(),
        onConsoleModeApplied: () => bridge.modeApplied(),
    });
    // svelte-ignore state_referenced_locally
    const detach = bridge.attach(controller);

    // wire:poll.keep-alive.30s="keepTerminalPageAlive" while connected.
    $effect(() => {
        if (!bridge.connected) {
            return;
        }
        keepAlive = setInterval(() => {
            fetch(keepAliveUrl, {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
            }).catch(() => {});
        }, 30000);

        return () => clearInterval(keepAlive);
    });

    onMount(() => controller.mount());

    onDestroy(() => {
        detach();
        // The page change of Inertia closes the session; a reload ends it on the server.
        controller.dispose();
        clearInterval(keepAlive);
    });

    function onConsoleKeydown(event: KeyboardEvent): void {
        if (event.key === 'Enter') {
            event.preventDefault();
            controller.submitConsoleCommand();
        } else if (event.key === 'Escape') {
            event.preventDefault();
            event.stopPropagation();
            controller.cancelConsoleInput();
        } else if (event.ctrlKey && event.key.toLowerCase() === 'l') {
            event.preventDefault();
            controller.clearConsoleOutput();
        } else if (event.key === 'ArrowUp') {
            event.preventDefault();
            controller.recallConsoleCommand(-1);
        } else if (event.key === 'ArrowDown') {
            event.preventDefault();
            controller.recallConsoleCommand(1);
        }
    }

    const loadingLabel = $derived(terminalLoadingLabel(data));
    const showSpinner = $derived(data.starting || data.connectionState === 'connecting' || data.connectionState === 'reconnecting');
    const canSubmit = $derived(data.consolePendingLines.length > 0 || data.consoleCommand.trim() !== '');
    const mobileKeys: [string, string][] = [
        ['ESC', 'escape'],
        ['tab', 'tab'],
    ];
    const mobileKeysAfter: [string, () => void][] = [
        ['/', () => controller.sendTerminalKey('/')],
        ['|', () => controller.sendTerminalKey('|')],
        ['~', () => controller.sendTerminalKey('~')],
        ['-', () => controller.sendTerminalKey('-')],
        ['^C', () => controller.sendTerminalControl('ctrlC')],
        ['^D', () => controller.sendTerminalControl('ctrlD')],
        ['^\\', () => controller.sendTerminalControl('ctrlBackslash')],
        ['^S', () => controller.sendTerminalControl('ctrlS')],
        ['^Z', () => controller.sendTerminalControl('ctrlZ')],
    ];
</script>

<div id="terminal-container" bind:this={root} data-auto-start={autoStart ? 'true' : 'false'} class="group/terminal relative h-full min-h-0 bg-transparent">
    <!-- Attach (console) mode does not need a shell, so only warn while Shell mode is active. -->
    {#if !bridge.hasShell && bridge.terminalMode === 'shell'}
        <div class="flex h-full min-h-[32rem] items-center justify-center">
            <Empty size="lg" title="Shell unavailable" description="This container does not include Bash or sh. Install a supported shell to use the terminal."
                iconName="browser-terminal" />
        </div>
    {/if}

    <div bind:this={terminalWrapper} data-console-theme={data.fullscreen ? data.selectedTheme : undefined}
        class={data.fullscreen
            ? 'terminal-fullscreen-shell fixed inset-0 z-[100000] m-0 flex w-screen max-w-none flex-col overflow-hidden rounded-none p-0'
            : 'relative flex h-full min-h-0 w-full flex-col overflow-hidden bg-transparent'}>
        <div class="pointer-events-none absolute inset-0 z-10 flex items-center justify-center bg-transparent" style:display={data.terminalActive ? 'none' : undefined}>
            <div data-terminal-connection-error role="alert" style:display={data.connectionError ? undefined : 'none'}
                class="terminal-loading-label pointer-events-auto flex max-w-md flex-col items-center gap-3 px-4 text-center">
                <span>{data.connectionError ?? ''}</span>
                <button type="button" onclick={() => controller.reloadTerminalPage()}
                    class="cursor-pointer rounded-md border border-current/30 px-3 py-1 text-xs font-medium transition-colors hover:bg-current/10">Reload page</button>
            </div>
            <div class="terminal-loading-label flex items-center gap-2" style:display={data.connectionError ? 'none' : undefined}>
                <svg class="size-3 animate-spin" viewBox="0 0 24 24" fill="none" style:display={showSpinner ? undefined : 'none'}>
                    <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                    <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                </svg>
                <span>{loadingLabel}</span>
            </div>
        </div>

        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div id="terminal" bind:this={terminalHost} onmouseup={() => controller.focusConsoleFromOutput()} data-terminal-style="application"
            class={data.fullscreen
                ? 'terminal-host relative z-[1] min-h-0 flex-1 overflow-hidden px-1 py-[5px] bg-transparent'
                : 'terminal-host relative min-h-0 flex-1 overflow-hidden pt-[5px] pr-px pb-[5px] pl-1 bg-transparent'}>
        </div>

        <!-- Command box for console (attach) mode: a terminal input line, never raw keystrokes. -->
        <div class={['terminal-console-input relative z-[2] mt-2 shrink-0 border-t pt-2', data.fullscreen && 'mx-1 mb-1']}
            style:display={data.terminalActive && consoleMode ? undefined : 'none'} style="--console-fg: {data.consoleForegroundColor}">
            {#if data.consolePendingLines.length > 0}
                <div class="console-command-pending mb-1 flex items-center gap-2 pl-2 text-xs">
                    <span>{`${data.consolePendingLines.length} pasted lines ready to send`}</span>
                    <span class="opacity-60">· Enter to send · Esc to cancel</span>
                </div>
            {/if}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div class="console-command-row flex min-h-9 cursor-text items-center gap-3 rounded-md pr-1 pl-2" onclick={() => consoleInput?.focus()}>
                <span class="console-command-prompt shrink-0 font-mono text-sm leading-none select-none" data-sent={data.consoleSentFlash ? '' : undefined} aria-hidden="true">&gt;</span>
                <input type="text" bind:this={consoleInput} bind:value={data.consoleCommand} onkeydown={onConsoleKeydown}
                    onpaste={(event) => controller.pasteConsoleText(event)}
                    autocomplete="off" autocapitalize="off" spellcheck="false" enterkeyhint="send"
                    aria-label="Console command" placeholder="Send a command to the process…"
                    class="console-command-field min-w-0 flex-1 border-0! bg-transparent! px-0! py-1.5! font-mono text-[16px]! shadow-none! ring-0! outline-none! focus:border-0! focus:shadow-none! focus:ring-0! focus:outline-none! sm:text-[13px]!" />
                <button type="button" onclick={(event) => { event.stopPropagation(); controller.submitConsoleCommand(); }} disabled={!canSubmit}
                    title="Send (Enter) · Clear input (Esc) · Clear output (Ctrl+L)"
                    class="console-command-send inline-flex h-7 shrink-0 items-center gap-2 rounded px-2 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 disabled:pointer-events-none disabled:opacity-40">
                    Send
                    <span class="font-mono text-sm opacity-60" aria-hidden="true">↵</span>
                </button>
            </div>
        </div>

        <div class={['sm:hidden', data.fullscreen ? 'relative z-[2] shrink-0 px-2 pb-2' : data.keyboardInset > 0 ? 'fixed inset-x-0 z-[100002] px-2 pb-2' : 'relative z-[2] mt-2 shrink-0']}
            style:display={data.terminalActive && !consoleMode ? undefined : 'none'}
            style:top={!data.fullscreen && data.keyboardInset > 0 ? `${data.keyboardAnchorTop}px` : undefined}
            style:transform={!data.fullscreen && data.keyboardInset > 0 ? 'translateY(-100%)' : undefined}
            data-terminal-mobile-toolbar>
            <div class="terminal-key-row mx-auto flex max-w-3xl gap-1.5 overflow-x-auto whitespace-nowrap rounded-lg px-2 py-1.5 text-white [scrollbar-width:thin]">
                <button type="button" class="terminal-mobile-key" onclick={() => controller.pasteFromClipboard()}>paste</button>
                <button type="button" class="terminal-mobile-key" onclick={() => controller.copyTerminalSelection()}>copy</button>
                {#each mobileKeys as [label, control] (label)}
                    <button type="button" class="terminal-mobile-key" onclick={() => controller.sendTerminalControl(control)}>{label}</button>
                {/each}
                <button type="button" class={['terminal-mobile-key', data.terminalModifier === 'ctrl' && 'border-white/35 bg-white/20 text-white']}
                    onclick={() => controller.toggleTerminalModifier('ctrl')}>ctrl</button>
                <button type="button" class={['terminal-mobile-key', data.terminalModifier === 'alt' && 'border-white/35 bg-white/20 text-white']}
                    onclick={() => controller.toggleTerminalModifier('alt')}>alt</button>
                {#each mobileKeysAfter as [label, send] (label)}
                    <button type="button" class="terminal-mobile-key" onclick={send}>{label}</button>
                {/each}
            </div>
        </div>

        <!-- Enter/exit use identical chrome so toggle does not jump size or gain/lose a box. -->
        <button type="button" title="Exit fullscreen" class="terminal-fullscreen-btn fixed top-3 right-3 z-[100001]"
            style:display={data.fullscreen ? undefined : 'none'} onclick={() => controller.makeFullscreen()}>
            <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <path d="M9 4v5H4M15 20v-5h5M20 9h-5V4M4 15h5v5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </button>
        <button type="button" title="Fullscreen"
            class="terminal-fullscreen-btn absolute z-20 right-2 top-2 opacity-100 sm:opacity-0 sm:group-hover/terminal:opacity-100 sm:focus-visible:opacity-100"
            style:display={!data.fullscreen && data.terminalActive ? undefined : 'none'} onclick={() => controller.makeFullscreen()}>
            <svg class="size-3.5" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <path d="M9 4H4v5M15 4h5v5M20 15v5h-5M4 15v5h5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </button>
    </div>
</div>
