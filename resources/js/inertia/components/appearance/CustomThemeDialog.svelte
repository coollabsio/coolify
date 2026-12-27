<script lang="ts" module>
    import { copyText } from '../../../clipboard.js';
    import { parseItermColors } from '../../../iterm-colors.js';
    import type { CustomTheme } from '@/components/appearance/Swatch.svelte';

    type ColorKey = keyof CustomTheme;
    export type ThemePreset = { name: string; theme: CustomTheme | null; swatch?: CustomTheme };

    /** The state of window.customThemeEditor() (layouts/base.blade.php) that the dialog uses. */
    export type CustomThemeEditor = {
        presets: ThemePreset[];
        dialogOpen: boolean;
        draft: CustomTheme | null;
        readonly draftColors: CustomTheme;
        shareCode: string;
        shareCodeInvalid: boolean;
        shareCodeCopied: boolean;
        $refs: { readonly shareCode: HTMLInputElement | undefined };
        setDraft(theme: CustomTheme | null): void;
        setDraftColor(key: ColorKey, value: string): void;
        readShareCode(code: string): void;
        importItermFile(input: HTMLInputElement): Promise<void>;
        copyShareCode(): Promise<void>;
        isDraftPreset(preset: ThemePreset): boolean;
        textOn(color: string): string;
        accentFill(color: string): string;
        accentTextOn(color: string): string;
        saveCustomTheme(): void | Promise<void>;
    };

    // The editor reads iTerm2 files through window.parseItermColors and copies the share code through
    // window.copyText, which only the Livewire bundle (resources/js/app.js) sets.
    const globals = window as unknown as { copyText?: typeof copyText; parseItermColors?: typeof parseItermColors };
    globals.copyText ??= copyText;
    globals.parseItermColors ??= parseItermColors;
</script>

<script lang="ts">
    // components/theme-controls/custom-dialog.blade.php. `c` is the Svelte state of window.customThemeEditor();
    // its saveCustomTheme() applies the draft. The page binds `shareCodeInput` for the $refs of copyShareCode().
    import { onDestroy, tick } from 'svelte';
    import Swatch from '@/components/appearance/Swatch.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';

    let { c, description, shareCodeInput = $bindable() }: {
        c: CustomThemeEditor;
        description: string;
        shareCodeInput?: HTMLInputElement;
    } = $props();

    let itermFileInput = $state<HTMLInputElement>();

    const colorFields: [ColorKey, string, string][] = [
        ['sidebar', 'Sidebar', 'The navigation on the left'],
        ['selected', 'Selected', 'The current page in the sidebar'],
        ['accent', 'Accent', 'Buttons, links, and highlights'],
        ['background', 'Background', 'Pages, cards, and panels'],
    ];

    // The dialog: x-show on the wrapper (it stays in the DOM), x-transition on the backdrop and the panel,
    // x-trap.inert.noscroll on the panel, and x-if on the body.
    let shown = $state(false);
    let backdrop = $state<HTMLElement>();
    let panel = $state<HTMLElement>();
    let releaseTrap: (() => void) | null = null;
    let hiding: Promise<unknown> | null = null;

    const cssEase = (token: string, fallback: string): string =>
        getComputedStyle(document.documentElement).getPropertyValue(token).trim() || fallback;

    $effect(() => {
        if (c.dialogOpen) {
            void show();
        } else {
            void hide();
        }
    });

    async function show(): Promise<void> {
        backdrop?.getAnimations().forEach((animation) => animation.cancel());
        panel?.getAnimations().forEach((animation) => animation.cancel());
        hiding = null;
        // x-show without a transition shows the element in the next animation frame.
        await new Promise((resolve) => requestAnimationFrame(resolve));
        if (!c.dialogOpen) {
            return;
        }
        shown = true;
        await tick();
        if (!backdrop || !panel) {
            return;
        }
        // x-transition.opacity.duration.200ms, and "transition ease-out duration-200" with opacity-0 scale-95.
        backdrop.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 200, easing: 'cubic-bezier(0.4, 0, 0.2, 1)' });
        const enter = { duration: 200, easing: cssEase('--ease-out', 'cubic-bezier(0.23, 1, 0.32, 1)') };
        panel.animate([{ opacity: 0 }, { opacity: 1 }], enter);
        panel.animate([{ transform: 'scale(0.95)' }, { transform: 'scale(1)' }], enter);
        releaseTrap ??= trapFocus(panel);
    }

    async function hide(): Promise<void> {
        releaseTrap?.();
        releaseTrap = null;
        if (!shown || !backdrop || !panel) {
            return;
        }
        // The wrapper hides after the transitions of both children (200 ms and 150 ms).
        const animations = [
            backdrop.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 200, easing: 'cubic-bezier(0.4, 0, 0.2, 1)', fill: 'forwards' }),
            panel.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 150, easing: cssEase('--ease-in', 'cubic-bezier(0.4, 0, 1, 1)'), fill: 'forwards' }),
            panel.animate([{ transform: 'scale(1)' }, { transform: 'scale(0.95)' }], { duration: 150, easing: cssEase('--ease-in', 'cubic-bezier(0.4, 0, 1, 1)'), fill: 'forwards' }),
        ];
        const current = Promise.all(animations.map((animation) => animation.finished));
        hiding = current;
        await current.catch(() => {});
        if (hiding === current && !c.dialogOpen) {
            shown = false;
            animations.forEach((animation) => animation.cancel());
        }
    }

    onDestroy(() => releaseTrap?.());

    let backdropPressed = false;
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (c.dialogOpen = false)} />

<!-- Custom theme dialog: presets, a preview, four colors, a share code, and the iTerm2 import. Save applies the draft. -->
<div use:portal style={shown ? undefined : 'display: none;'} class="fixed inset-0 z-99 overflow-hidden">
    <div bind:this={backdrop} class="absolute inset-0 h-full w-full bg-black/50 backdrop-blur-[2px]"></div>
    <!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
    <div onmousedown={(event) => (backdropPressed = event.target === event.currentTarget)}
        onclick={(event) => event.target === event.currentTarget && backdropPressed && (c.dialogOpen = false)}
        class="relative flex min-h-full items-start justify-center p-2 sm:items-center sm:p-4">
        <div bind:this={panel} role="dialog" aria-modal="true"
            aria-labelledby="custom-theme-title"
            class="application-settings-form application-settings-section relative flex max-h-[calc(100dvh-1rem)] w-full max-w-5xl flex-col overflow-hidden sm:max-h-[calc(100dvh-2rem)]"
            style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
            <header class="shrink-0">
                <div class="min-w-0 flex-1 py-0.5">
                    <h3 id="custom-theme-title" class="truncate">Custom theme</h3>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                        {description}
                    </p>
                </div>
                <button type="button" onclick={() => (c.dialogOpen = false)}
                    class="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" />
                    <span class="sr-only">Close</span>
                </button>
            </header>
            {#if c.dialogOpen}
                <div class="application-settings-section-body grid min-h-0 flex-1 gap-6 overflow-y-auto lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
                    <div>
                        <div class="mb-2 text-xs font-medium text-neutral-500 dark:text-fg-dim">Presets</div>
                        <div class="grid grid-cols-3 gap-2 sm:gap-3">
                            {#each c.presets as preset (preset.name)}
                                <button type="button" onclick={() => c.setDraft(preset.theme && { ...preset.theme })}
                                    aria-pressed={c.isDraftPreset(preset)}
                                    class="group flex flex-col gap-1.5 rounded-lg p-1 text-left outline-0 focus-visible:ring-1 focus-visible:ring-accent">
                                    <Swatch theme={(preset.theme ?? preset.swatch) as CustomTheme}
                                        class={['h-14 w-full transition-shadow group-hover:shadow-md', c.isDraftPreset(preset) && 'ring-2 ring-coollabs ring-offset-2 ring-offset-white dark:ring-brand-light dark:ring-offset-panel']} />
                                    <span class="truncate text-xs text-neutral-600 dark:text-fg-dim" title={preset.name}>{preset.name}</span>
                                </button>
                            {/each}
                        </div>
                    </div>

                    <div class="flex min-w-0 flex-col gap-5">
                        <!-- Preview of a page with the draft colors. -->
                        <div class="flex h-48 overflow-hidden rounded-lg border border-neutral-200 text-xs dark:border-white/[0.08]"
                            aria-hidden="true">
                            <div class="flex w-2/5 flex-col gap-0.5 p-2.5"
                                style={`background: ${c.draftColors.sidebar}; color: ${c.textOn(c.draftColors.sidebar)}`}>
                                <div class="mb-2 px-2 text-sm font-semibold">Coolify</div>
                                <div class="flex items-center gap-2 rounded-md px-2 py-1.5 opacity-75">
                                    <Reicon name="dashboard" class="size-3.5" /> Dashboard
                                </div>
                                <div class="flex items-center gap-2 rounded-md px-2 py-1.5 font-medium"
                                    style={`background: ${c.draftColors.selected}; color: ${c.textOn(c.draftColors.selected)}`}>
                                    <Reicon name="projects" class="size-3.5" /> Projects
                                </div>
                                <div class="flex items-center gap-2 rounded-md px-2 py-1.5 opacity-75">
                                    <Reicon name="servers" class="size-3.5" /> Servers
                                    <span class="ml-auto rounded-full px-1.5 text-[10px] font-semibold"
                                        style={`background: ${c.accentFill(c.draftColors.accent)}; color: ${c.accentTextOn(c.draftColors.accent)}`}>3</span>
                                </div>
                            </div>
                            <div class="flex min-w-0 flex-1 flex-col gap-2 p-3"
                                style={`background: ${c.draftColors.background}; color: ${c.textOn(c.draftColors.background)}`}>
                                <div class="flex items-center justify-between gap-2">
                                    <span class="text-sm font-semibold">Projects</span>
                                    <span class="rounded-md px-2 py-1 text-[11px] font-medium"
                                        style={`background: ${c.accentFill(c.draftColors.accent)}; color: ${c.accentTextOn(c.draftColors.accent)}`}>+ New</span>
                                </div>
                                {#each [['My first project', 'production'], ['Website', 'staging']] as [name, environment] (name)}
                                    <div class="rounded-md border p-2.5"
                                        style={`background: color-mix(in oklab, ${c.textOn(c.draftColors.background)} 4%, ${c.draftColors.background}); border-color: color-mix(in oklab, ${c.textOn(c.draftColors.background)} 14%, ${c.draftColors.background})`}>
                                        <div class="font-medium">{name}</div>
                                        <div class="mt-0.5 opacity-60">{environment}</div>
                                    </div>
                                {/each}
                            </div>
                        </div>

                        <div>
                            <div class="mb-2 text-xs font-medium text-neutral-500 dark:text-fg-dim">Colors</div>
                            <div class="flex flex-col gap-2.5">
                                {#each colorFields as [key, label, description] (key)}
                                    <div class="flex items-center gap-3">
                                        <label class="relative size-9 shrink-0 cursor-pointer overflow-hidden rounded-md border border-black/10 shadow-sm dark:border-white/15">
                                            <span class="absolute inset-0" style={`background: ${c.draftColors[key]}`}></span>
                                            <!-- autocomplete="off": Firefox session restore otherwise replays the value (#11813). -->
                                            <input type="color" autocomplete="off" value={c.draftColors[key]}
                                                oninput={(event) => c.setDraftColor(key, event.currentTarget.value)}
                                                aria-label="{label} color"
                                                class="absolute inset-0 h-full w-full cursor-pointer opacity-0" />
                                        </label>
                                        <div class="min-w-0 flex-1">
                                            <div class="text-sm font-medium text-black dark:text-fg">{label}</div>
                                            <div class="truncate text-xs text-neutral-500 dark:text-fg-dim">{description}</div>
                                        </div>
                                        <input type="text" autocomplete="off" spellcheck="false" maxlength="7"
                                            value={c.draftColors[key]}
                                            onchange={(event) => {
                                                c.setDraftColor(key, event.currentTarget.value);
                                                event.currentTarget.value = c.draftColors[key];
                                            }}
                                            aria-label="{label} hex color"
                                            class="input w-28! shrink-0 font-mono text-sm" />
                                    </div>
                                {/each}
                            </div>
                        </div>

                        <div>
                            <label for="custom-theme-share-code"
                                class="mb-2 block text-xs font-medium text-neutral-500 dark:text-fg-dim">Share code</label>
                            <div class="flex gap-2">
                                <input id="custom-theme-share-code" bind:this={shareCodeInput} type="text" autocomplete="off"
                                    spellcheck="false" value={c.shareCode}
                                    oninput={(event) => c.readShareCode(event.currentTarget.value)}
                                    onblur={(event) => {
                                        event.currentTarget.value = c.shareCode;
                                        c.shareCodeInvalid = false;
                                    }}
                                    aria-invalid={c.shareCodeInvalid || undefined}
                                    class={['input min-w-0 flex-1 font-mono text-sm', c.shareCodeInvalid && 'border-error! ring-error!']} />
                                <button type="button" onclick={() => c.copyShareCode()} aria-label="Copy share code"
                                    class="button shrink-0 px-2.5">
                                    <Reicon name="copy" shown={!c.shareCodeCopied} />
                                    <Reicon name="check" shown={c.shareCodeCopied} class="text-success" />
                                </button>
                                <button type="button" onclick={() => itermFileInput?.click()} class="button shrink-0 normal-case">
                                    Import iTerm2
                                </button>
                                <input bind:this={itermFileInput} type="file" accept=".itermcolors,.xml,.plist" class="hidden"
                                    aria-label="iTerm2 color file" onchange={(event) => c.importItermFile(event.currentTarget)} />
                            </div>
                            <p class={['mt-1.5 text-xs', c.shareCodeInvalid ? 'text-error' : 'text-neutral-500 dark:text-fg-dim']}>{c.shareCodeInvalid
                                ? 'Enter four hex colors, separated by commas, or an iTerm2 color file.'
                                : 'Paste a code that someone shared or an iTerm2 .itermcolors file, or copy your code.'}</p>
                        </div>
                    </div>
                </div>
            {/if}
            <footer
                class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-neutral-200 px-4 py-3 dark:border-white/[0.08]">
                <button type="button" class="button" onclick={() => (c.dialogOpen = false)}>Cancel</button>
                <button type="button" {...{ ishighlighted: "" }} class="button" onclick={() => c.saveCustomTheme()}>Save theme</button>
            </footer>
        </div>
    </div>
</div>
