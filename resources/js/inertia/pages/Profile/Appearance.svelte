<script lang="ts">
    // livewire/profile/appearance.blade.php with components/theme-controls.blade.php. Every setting lives in this
    // browser. The state and every action are window.themeControls() of layouts/base.blade.php (the x-data of the
    // Blade page), so both stacks write the same localStorage keys, <html> attributes, and theme-color meta.
    import { onDestroy, tick } from 'svelte';
    import Swatch, { type CustomTheme } from '@/components/appearance/Swatch.svelte';
    import AlphaBadge from '@/components/ui/AlphaBadge.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { toast } from '@/lib/toast';

    type UiInterface = 'livewire' | 'svelte';

    // AppearanceController::show(): the interface of this browser (App\Support\UiStack::COOKIE) and the URL that saves it.
    let { interface: savedInterface, interfaceUrl }: { interface: UiInterface; interfaceUrl: string } = $props();

    type ColorKey = keyof CustomTheme;
    type Preset = { name: string; theme: CustomTheme | null; swatch?: CustomTheme };
    type ThemeControls = {
        theme: string;
        customTheme: CustomTheme;
        pageWidth: string;
        navStyle: string;
        navItems: string;
        chartTimes: string;
        uiScale: string;
        presets: Preset[];
        dialogOpen: boolean;
        draft: CustomTheme | null;
        readonly draftColors: CustomTheme;
        shareCode: string;
        shareCodeInvalid: boolean;
        shareCodeCopied: boolean;
        $refs: { readonly shareCode: HTMLInputElement | undefined };
        setTheme(type: string): void;
        openCustomDialog(): void;
        setDraft(theme: CustomTheme | null): void;
        setDraftColor(key: ColorKey, value: string): void;
        readShareCode(code: string): void;
        copyShareCode(): Promise<void>;
        isDraftPreset(preset: Preset): boolean;
        textOn(color: string): string;
        accentFill(color: string): string;
        accentTextOn(color: string): string;
        saveCustomTheme(): void;
        setWidth(width: string): void;
        setNavStyle(style: string): void;
        setNavItems(style: string): void;
        setUiScale(scale: string): void;
        setChartTimes(value: string): void;
    };

    let shareCodeInput = $state<HTMLInputElement>();
    const initial = (window as unknown as { themeControls: () => ThemeControls }).themeControls();
    // copyShareCode() selects the field through Alpine's $refs when the clipboard is not available.
    initial.$refs = {
        get shareCode() {
            return shareCodeInput;
        },
    };
    const c = $state(initial);

    const selectedClass = 'border-coollabs! bg-coollabs/[0.06]! ring-2 ring-coollabs/25 dark:border-brand-light! dark:bg-brand-light/[0.08]! dark:ring-brand-light/25';
    const cardClass = 'overflow-hidden rounded-[10px] border border-neutral-200 bg-white text-left transition-[border-color,box-shadow] hover:border-neutral-300 hover:shadow-sm dark:border-white/[0.07] dark:bg-white/[0.05] dark:hover:border-white/[0.12]';

    const themeOptions = [
        { value: 'light', label: 'Light', description: 'Bright surfaces and dark text.', preview: 'bg-white' },
        { value: 'system', label: 'System', description: 'Follow your operating system.', preview: 'bg-gradient-to-r from-white via-neutral-400 to-[#050505]' },
        { value: 'dark', label: 'Dark', description: 'Dark surfaces and soft contrast.', preview: 'bg-[#181818]' },
    ];
    const scaleOptions = [
        { value: '80', label: '80%', description: 'Show more content on the screen.', size: 'text-base' },
        { value: '90', label: '90%', description: 'Smaller text and controls.', size: 'text-lg' },
        { value: '100', label: '100%', description: 'The default size.', size: 'text-xl' },
    ];
    const widthOptions = [
        { value: 'full', label: 'Full width', description: 'Use all available space for page content.' },
        { value: 'centered', label: 'Centered', description: 'Keep content centered at a comfortable maximum width.' },
    ];
    const navStyleOptions = [
        { value: 'default', label: 'Default', description: 'Top bar and sidebars run edge to edge.' },
        { value: 'floating', label: 'Floating', description: 'Framed panels float on a dotted backdrop, like the canvas.' },
    ];
    const navItemOptions = [
        { value: '3d', label: '3D', description: 'Buttons and sidebar icons sit on a raised edge that lifts on hover.' },
        { value: 'flat', label: 'Flat', description: 'No raised edges. Sidebar items are plain rows with a highlight for the current page.' },
    ];
    const chartTimeOptions = [
        { value: 'local', label: 'Your time', description: 'Show the time in the time zone of this browser.', lines: ['Oct 24, 12:30:33'] },
        { value: 'utc', label: 'Your time and UTC', description: 'Also show the UTC time. Use it to compare with server logs.', lines: ['Your time: Oct 24, 12:30:33 GMT+2', 'UTC: Oct 24, 10:30:33 UTC'] },
    ];
    const navIcons = ['servers', 'projects'];
    const colorFields: [ColorKey, string, string][] = [
        ['sidebar', 'Sidebar', 'The navigation on the left'],
        ['selected', 'Selected', 'The current page in the sidebar'],
        ['accent', 'Accent', 'Buttons, links, and highlights'],
        ['background', 'Background', 'Pages, cards, and panels'],
    ];

    function onEnter(event: KeyboardEvent, action: () => void): void {
        if (event.key === 'Enter') {
            event.preventDefault();
            action();
        }
    }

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

    const interfaceOptions: { value: UiInterface; label: string; description: string; alpha: boolean }[] = [
        { value: 'livewire', label: 'Classic', description: 'The interface that Coolify uses by default.', alpha: false },
        { value: 'svelte', label: 'New', description: 'The same Coolify, rewritten in Svelte to make it faster.', alpha: true },
    ];
    let savingInterface = $state<UiInterface | null>(null);

    // The server opens each full page load in the saved interface, so the page loads itself in full after the save.
    async function chooseInterface(value: UiInterface): Promise<void> {
        if (value === savedInterface || savingInterface) {
            return;
        }
        savingInterface = value;
        try {
            const response = await fetch(interfaceUrl, {
                method: 'POST',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify({ interface: value }),
            });
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            const body = (await response.json()) as { redirect: string };
            // Drop the Inertia page state of this entry: keepSvelteUiInHistory() and the head script of
            // layouts/base.blade.php would load a page with that state in Svelte again (?ui=svelte).
            window.history.replaceState(null, '', window.location.pathname);
            window.location.assign(body.redirect);
        } catch {
            savingInterface = null;
            toast('error', 'Could not change the interface.');
        }
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (c.dialogOpen = false)} />

<div>
    <div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Color theme</h2>
                    <p>Choose the color scheme used in this browser.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                {#each themeOptions as option (option.value)}
                    <div role="button" tabindex="0"
                        onclick={() => c.setTheme(option.value)}
                        onkeydown={(event) => onEnter(event, () => c.setTheme(option.value))}
                        class={['group relative', cardClass, c.theme === option.value && selectedClass]}>
                        <div class="h-20 {option.preview} border-b border-neutral-200 dark:border-white/[0.07]">
                            <div class="flex h-full items-center justify-center">
                                <div
                                    class="h-8 w-20 rounded-md border border-black/10 bg-neutral-100/80 shadow-sm dark:border-white/10 dark:bg-black/20">
                                </div>
                            </div>
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">
                                    {option.label}
                                </span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.theme === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                {option.description}
                            </p>
                        </div>
                    </div>
                {/each}
                <div role="button" tabindex="0" onclick={() => c.openCustomDialog()}
                    onkeydown={(event) => onEnter(event, () => c.openCustomDialog())}
                    aria-haspopup="dialog" aria-expanded={c.dialogOpen}
                    class={['group block w-full', cardClass, c.theme === 'custom' && selectedClass]}>
                    <div class="flex h-20 items-center justify-center border-b border-neutral-200 bg-neutral-100 dark:border-white/[0.07] dark:bg-black/20">
                        <Swatch theme={c.customTheme} class="h-12 w-24" />
                    </div>
                    <div class="p-3">
                        <div class="flex items-center justify-between gap-2">
                            <span class="text-sm font-semibold text-black dark:text-fg">Custom</span>
                            <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                shown={c.theme === 'custom'} />
                        </div>
                        <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                            Pick a preset or your own colors.
                        </p>
                    </div>
                </div>
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>UI scale</h2>
                    <p>Choose the size of text and controls. Phones always use 100%.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-3">
                {#each scaleOptions as option (option.value)}
                    <button type="button" onclick={() => c.setUiScale(option.value)}
                        class={['group', cardClass, c.uiScale === option.value && selectedClass]}>
                        <div class="flex h-20 items-center justify-center border-b border-neutral-200 bg-neutral-50 px-4 dark:border-white/[0.07] dark:bg-black/15">
                            <span class="{option.size} font-semibold text-black dark:text-fg">Aa</span>
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">{option.label}</span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.uiScale === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Page width</h2>
                    <p>Choose how content uses the available browser width.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-2">
                {#each widthOptions as option (option.value)}
                    <button type="button" onclick={() => c.setWidth(option.value)}
                        class={['group', cardClass, c.pageWidth === option.value && selectedClass]}>
                        <div class="flex h-20 items-center border-b border-neutral-200 bg-neutral-50 px-4 dark:border-white/[0.07] dark:bg-black/15">
                            <div class="flex h-11 w-full gap-1.5 rounded-md border border-neutral-300 bg-white p-1.5 dark:border-white/15 dark:bg-[#181818]">
                                <div class="w-3 shrink-0 rounded-sm bg-neutral-200 dark:bg-white/10"></div>
                                <div class={['h-full rounded-sm bg-neutral-200 dark:bg-white/10', option.value === 'full' && 'w-full', option.value === 'centered' && 'mx-auto w-2/3']}></div>
                            </div>
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">{option.label}</span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.pageWidth === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Navigation style</h2>
                    <p>Choose how the top bar and sidebars sit on the page.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-2">
                {#each navStyleOptions as option (option.value)}
                    {@const floating = option.value === 'floating'}
                    <button type="button" onclick={() => c.setNavStyle(option.value)}
                        class={['group', cardClass, c.navStyle === option.value && selectedClass]}>
                        <div class={['flex h-20 border-b border-neutral-200 bg-neutral-50 dark:border-white/[0.07] dark:bg-black/15', floating && 'gap-1.5 p-1.5']}>
                            <div class={[
                                'flex flex-col items-center gap-1.5 bg-white px-2 py-2 dark:bg-white/[0.04]',
                                floating && 'rounded-lg border border-neutral-200 dark:border-white/[0.08]',
                                !floating && 'border-r border-neutral-200 dark:border-white/[0.07]',
                            ]}>
                                {#each navIcons as icon (icon)}
                                    <span class="flex size-6 items-center justify-center rounded-md border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                        <Reicon name={icon} class="size-3.5" />
                                    </span>
                                {/each}
                            </div>
                            <div class={[
                                'h-5 flex-1 bg-white dark:bg-white/[0.04]',
                                floating && 'rounded-lg border border-neutral-200 dark:border-white/[0.08]',
                                !floating && 'border-b border-neutral-200 dark:border-white/[0.07]',
                            ]}></div>
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">{option.label}</span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.navStyle === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Style</h2>
                    <p>Choose how buttons and sidebar items look.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-2">
                {#each navItemOptions as option (option.value)}
                    {@const tiles = option.value === '3d'}
                    <button type="button" onclick={() => c.setNavItems(option.value)}
                        class={['group', cardClass, c.navItems === option.value && selectedClass]}>
                        <div class="flex h-20 flex-col justify-center gap-1.5 border-b border-neutral-200 bg-neutral-50 px-4 dark:border-white/[0.07] dark:bg-black/15">
                            {#each navIcons as icon, index (icon)}
                                <div class={[
                                    'flex items-center gap-2 rounded-md text-neutral-500 dark:text-fg-dim',
                                    !tiles && 'px-1.5 py-1',
                                    !tiles && index === 0 && 'bg-neutral-200/70 dark:bg-white/[0.08]',
                                ]}>
                                    <span class={[
                                        'flex items-center justify-center',
                                        tiles && 'size-6 rounded-md border border-neutral-200 bg-white shadow-[0_2px_0_rgb(0_0_0/0.22)] dark:border-white/[0.09] dark:bg-white/[0.04] dark:shadow-[0_2px_0_rgb(255_255_255/0.08)]',
                                    ]}>
                                        <Reicon name={icon} class="size-3.5" />
                                    </span>
                                    <span class="h-1.5 w-16 rounded-full bg-neutral-200 dark:bg-white/10"></span>
                                </div>
                            {/each}
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">{option.label}</span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.navItems === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>

        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Chart times</h2>
                    <p>Choose which times chart tooltips show.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-3 sm:grid-cols-2">
                {#each chartTimeOptions as option (option.value)}
                    <button type="button" onclick={() => c.setChartTimes(option.value)}
                        class={['group', cardClass, c.chartTimes === option.value && selectedClass]}>
                        <div class="flex h-20 items-center justify-center border-b border-neutral-200 bg-neutral-50 px-4 dark:border-white/[0.07] dark:bg-black/15">
                            <div class="rounded-md border border-neutral-300 bg-white px-2.5 py-1.5 text-[11px] leading-4 dark:border-white/15 dark:bg-[#181818]">
                                <div class="text-black dark:text-fg">CPU: <span class="font-semibold">4.3%</span></div>
                                {#each option.lines as line (line)}
                                    <div class="text-neutral-500 dark:text-fg-dim">{line}</div>
                                {/each}
                            </div>
                        </div>
                        <div class="p-3">
                            <div class="flex items-center justify-between gap-2">
                                <span class="text-sm font-semibold text-black dark:text-fg">{option.label}</span>
                                <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                    shown={c.chartTimes === option.value} />
                            </div>
                            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                        </div>
                    </button>
                {/each}
            </div>
        </section>

        <!-- The interface lives in a cookie, so the server opens the next full page load in it (App\Support\UiStack). -->
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Interface</h2>
                    <p>Choose the interface of Coolify in this browser.</p>
                </div>
            </div>
            <div class="application-settings-section-body flex flex-col gap-3">
                <div class="grid gap-3 sm:grid-cols-2">
                    {#each interfaceOptions as option (option.value)}
                        <button type="button" onclick={() => chooseInterface(option.value)} disabled={savingInterface !== null}
                            aria-pressed={savedInterface === option.value}
                            class={['group disabled:cursor-wait', cardClass, savedInterface === option.value && selectedClass]}>
                            <div class="p-3">
                                <div class="flex items-center justify-between gap-2">
                                    <span class="flex items-center gap-1.5 text-sm font-semibold text-black dark:text-fg">
                                        {option.label}
                                        {#if option.alpha}
                                            <AlphaBadge />
                                        {/if}
                                    </span>
                                    <Reicon name="check-circle" class="text-coollabs dark:text-brand-light"
                                        shown={savedInterface === option.value} />
                                </div>
                                <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{option.description}</p>
                            </div>
                        </button>
                    {/each}
                </div>
                <Callout type="warning" title="The new interface is in alpha">
                    It has the same pages and functions as the classic interface, rewritten in Svelte for faster page loads and a smoother feel. Because it is new, some pages can still have bugs or small differences. Please
                    <a class="underline" href="https://github.com/coollabsio/coolify/issues" target="_blank" rel="noopener">report problems on GitHub</a>.
                    You can switch back here at any time.
                </Callout>
            </div>
        </section>

        <!-- Custom theme dialog: presets, a preview, four colors, and a share code. Save applies the draft. -->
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
                                Colors of Coolify in this browser. Text stays readable on every color.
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
                                <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
                                    {#each c.presets as preset (preset.name)}
                                        <button type="button" onclick={() => c.setDraft(preset.theme && { ...preset.theme })}
                                            aria-pressed={c.isDraftPreset(preset)}
                                            class="group flex flex-col gap-1.5 rounded-lg p-1 text-left outline-0 focus-visible:ring-1 focus-visible:ring-accent">
                                            <Swatch theme={(preset.theme ?? preset.swatch) as CustomTheme}
                                                class={['h-14 w-full transition-shadow group-hover:shadow-md', c.isDraftPreset(preset) && 'ring-2 ring-coollabs ring-offset-2 ring-offset-white dark:ring-brand-light dark:ring-offset-panel']} />
                                            <span class="truncate text-xs text-neutral-600 dark:text-fg-dim">{preset.name}</span>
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
                                    </div>
                                    <p class={['mt-1.5 text-xs', c.shareCodeInvalid ? 'text-error' : 'text-neutral-500 dark:text-fg-dim']}>{c.shareCodeInvalid
                                        ? 'Enter four hex colors, separated by commas.'
                                        : 'Paste a code that someone shared, or copy yours.'}</p>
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
    </div>
</div>
