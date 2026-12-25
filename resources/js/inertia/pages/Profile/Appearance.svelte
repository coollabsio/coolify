<script lang="ts">
    // livewire/profile/appearance.blade.php with components/theme-controls.blade.php. Every setting lives in this
    // browser. The state and every action are window.themeControls() of layouts/base.blade.php (the x-data of the
    // Blade page), so both stacks write the same localStorage keys, <html> attributes, and theme-color meta.
    import CustomThemeDialog, { type CustomThemeEditor } from '@/components/appearance/CustomThemeDialog.svelte';
    import Swatch, { type CustomTheme } from '@/components/appearance/Swatch.svelte';
    import AlphaBadge from '@/components/ui/AlphaBadge.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { toast } from '@/lib/toast';

    type UiInterface = 'livewire' | 'svelte';

    // AppearanceController::show(): the interface of this browser (App\Support\UiStack::COOKIE) and the URL that saves it.
    // An installation without PHP has no classic interface and sends neither.
    let { interface: savedInterface, interfaceUrl }: { interface?: UiInterface; interfaceUrl?: string } = $props();

    type ThemeControls = CustomThemeEditor & {
        theme: string;
        customTheme: CustomTheme;
        /** The default theme of the instance (Settings > Advanced), or null. */
        instanceTheme: CustomTheme | null;
        usesInstanceTheme: boolean;
        pageWidth: string;
        navStyle: string;
        navItems: string;
        chartTimes: string;
        uiScale: string;
        setTheme(type: string): void;
        useInstanceTheme(): void;
        openCustomDialog(): void;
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

    function onEnter(event: KeyboardEvent, action: () => void): void {
        if (event.key === 'Enter') {
            event.preventDefault();
            action();
        }
    }

    const interfaceOptions: { value: UiInterface; label: string; description: string; alpha: boolean }[] = [
        { value: 'livewire', label: 'Classic', description: 'The interface that Coolify uses by default.', alpha: false },
        { value: 'svelte', label: 'New', description: 'The same Coolify, rewritten in Svelte to make it faster.', alpha: true },
    ];
    let savingInterface = $state<UiInterface | null>(null);

    // The server opens each full page load in the saved interface, so the page loads itself in full after the save.
    async function chooseInterface(value: UiInterface): Promise<void> {
        if (!interfaceUrl || value === savedInterface || savingInterface) {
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
                <!-- Shown when an instance admin set a default theme (Settings > Advanced). -->
                {#if c.instanceTheme}
                    <div class="flex flex-wrap items-center gap-3 rounded-[10px] border border-neutral-200 px-3 py-2.5 sm:col-span-2 lg:col-span-4 dark:border-white/[0.07]">
                        <Swatch theme={c.instanceTheme} class="h-8 w-14 shrink-0" />
                        <p class="min-w-0 flex-1 text-xs leading-5 text-neutral-600 dark:text-fg-dim">{c.usesInstanceTheme
                            ? 'You use the default theme of this instance. Pick another theme to use your own.'
                            : 'This instance has a default theme. Your own choice replaces it in this browser.'}</p>
                        {#if !c.usesInstanceTheme}
                            <button type="button" onclick={() => c.useInstanceTheme()} class="button shrink-0">
                                Use instance default
                            </button>
                        {/if}
                    </div>
                {/if}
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
        {#if interfaceUrl}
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
        {/if}

        <CustomThemeDialog {c} bind:shareCodeInput description="Colors of Coolify in this browser. Text stays readable on every color." />
    </div>
</div>
