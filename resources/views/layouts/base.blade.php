<!DOCTYPE html>
<html data-theme="dark" lang="{{ str_replace('_', '-', app()->getLocale()) }}">
<script data-navigate-once>
    // Immediate theme application - runs before any rendering
    (function () {
        // The OS color picker only speaks hex. Convert it once so the whole theme
        // cascade is authored in OKLCH (sRGB -> linear -> OKLab -> OKLCH).
        const srgbToLinear = (c) => c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        // localStorage can hold values from older versions or manual edits, so accept
        // only #rgb / #rrggbb and fall back to the default color for anything else.
        window.normalizeThemeColor = (color) => {
            const hex = String(color ?? '').trim().replace(/^#/, '').toLowerCase();
            if (/^[a-f\d]{6}$/.test(hex)) return `#${hex}`;
            if (/^[a-f\d]{3}$/.test(hex)) return `#${hex.replace(/./g, '$&$&')}`;
            return '#6b16ed';
        };
        const hexToOklab = (hex) => {
            const [r, g, b] = window.normalizeThemeColor(hex).match(/[a-f\d]{2}/gi).map((channel) => srgbToLinear(parseInt(channel, 16) / 255));
            const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
            const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
            const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
            return [
                0.2104542553 * l + 0.7936177850 * m - 0.0040720468 * s,
                1.9779984951 * l - 2.4285922050 * m + 0.4505937099 * s,
                0.0259040371 * l + 0.7827717662 * m - 0.8086757660 * s,
            ];
        };
        // OKLab -> sRGB hex. Out-of-gamut channels are clipped.
        const oklabToHex = (okL, okA, okB) => {
            const l = (okL + 0.3963377774 * okA + 0.2158037573 * okB) ** 3;
            const m = (okL - 0.1055613458 * okA - 0.0638541728 * okB) ** 3;
            const s = (okL - 0.0894841775 * okA - 1.2914855480 * okB) ** 3;
            return `#${[
                4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
                -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
                -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s,
            ].map((c) => {
                const linear = Math.min(1, Math.max(0, c));
                const encoded = linear <= 0.0031308 ? 12.92 * linear : 1.055 * linear ** (1 / 2.4) - 0.055;
                return Math.round(encoded * 255).toString(16).padStart(2, '0');
            }).join('')}`;
        };
        window.hexToOklch = (hex) => {
            const [okL, okA, okB] = hexToOklab(hex);
            const chroma = Math.sqrt(okA * okA + okB * okB);
            let hue = Math.atan2(okB, okA) * 180 / Math.PI;
            if (hue < 0) hue += 360;
            return `oklch(${(okL * 100).toFixed(2)}% ${chroma.toFixed(4)} ${hue.toFixed(2)})`;
        };
        // Custom theme: four colors. Its share code is "#sidebar,#selected,#accent,#background".
        // Every text color is derived from the color under it, so text stays readable.
        const strictHex = (color) => {
            const hex = String(color ?? '').trim().replace(/^#/, '').toLowerCase();
            if (/^[a-f\d]{6}$/.test(hex)) return `#${hex}`;
            if (/^[a-f\d]{3}$/.test(hex)) return `#${hex.replace(/./g, '$&$&')}`;
            return null;
        };
        const relativeLuminance = (hex) => hex.match(/[a-f\d]{2}/gi)
            .map((channel) => srgbToLinear(parseInt(channel, 16) / 255))
            .reduce((sum, channel, index) => sum + channel * [0.2126, 0.7152, 0.0722][index], 0);
        const mixHex = (from, to, amount) => `#${[1, 3, 5].map((offset) => {
            const start = parseInt(from.slice(offset, offset + 2), 16);
            const end = parseInt(to.slice(offset, offset + 2), 16);
            return Math.round(start + (end - start) * amount).toString(16).padStart(2, '0');
        }).join('')}`;
        // The color of accent fills: the accent with 15% white, like --theme-bright-color in app.css.
        window.themeAccentFill = (color) => mixHex(window.normalizeThemeColor(color), '#ffffff', 0.15);
        // Black or white, whichever has more contrast on the accent fill (WCAG ratios).
        window.themeAccentForeground = (color) => {
            const luminance = relativeLuminance(window.themeAccentFill(color));
            return 1.05 / (luminance + 0.05) > (luminance + 0.05) / 0.05 ? 'oklch(100% 0 0)' : 'oklch(0% 0 0)';
        };
        // True when light text has more contrast on this color than dark text (WCAG ratios).
        window.isDarkColor = (hex) => {
            const luminance = relativeLuminance(window.normalizeThemeColor(hex));
            return 1.05 / (luminance + 0.05) >= (luminance + 0.05) / (relativeLuminance('#18181b') + 0.05);
        };
        window.readableTextOn = (hex) => window.isDarkColor(hex) ? '#f4f4f5' : '#18181b';
        const contrast = (first, second) => {
            const [dark, light] = [relativeLuminance(first), relativeLuminance(second)].sort((a, b) => a - b);
            return (light + 0.05) / (dark + 0.05);
        };
        // Accent text and icons on a surface: the accent, moved toward white on a dark
        // surface or toward black on a light one until it reaches 4.5:1 (WCAG AA). It is
        // checked on the surface with 12% of its text color, the strongest tint that the
        // surface ladder in app.css puts under text (fills, selected rows).
        window.themeAccentTextOn = (accent, surface) => {
            const [okL, okA, okB] = hexToOklab(accent);
            const chromaScale = Math.min(1, 0.16 / (Math.hypot(okA, okB) || 1));
            const target = window.isDarkColor(surface) ? 1 : 0;
            const tintedSurface = mixHex(window.normalizeThemeColor(surface), window.readableTextOn(surface), 0.12);
            let color;
            for (let step = 0; step <= 50; step++) {
                const fade = chromaScale * (1 - step / 50);
                color = oklabToHex(okL + (target - okL) * step / 50, okA * fade, okB * fade);
                if (contrast(color, tintedSurface) >= 4.5) break;
            }
            return color;
        };
        window.customThemeKeys = ['sidebar', 'selected', 'accent', 'background'];
        // The default Custom theme of the instance (Settings > Advanced), normalized on the server. Users
        // who never chose a theme (no "theme" key in localStorage) see it.
        window.instanceCustomTheme = @js(rescue(fn () => \App\Rules\ValidCustomTheme::normalize(instanceSettings()->custom_theme), null, false));
        window.serializeCustomTheme = (theme) => window.customThemeKeys.map((key) => theme[key]).join(',');
        // A theme from a share code, or null when the text is not four hex colors.
        window.parseCustomTheme = (code) => {
            const colors = String(code ?? '').split(/[\s,]+/).filter(Boolean).map(strictHex);
            if (colors.length !== 4 || colors.includes(null)) return null;
            return Object.fromEntries(window.customThemeKeys.map((key, index) => [key, colors[index]]));
        };
        // The saved theme. Older versions saved one color and a light/dark mode; build the four colors from them.
        window.storedCustomTheme = () => {
            const saved = window.parseCustomTheme(localStorage.customTheme);
            if (saved) return saved;
            const accent = window.normalizeThemeColor(localStorage.themeColor);
            return localStorage.customMode === 'light'
                ? { sidebar: mixHex('#f4f4f5', accent, 0.06), selected: mixHex('#ffffff', accent, 0.16), accent, background: mixHex('#fafafa', accent, 0.03) }
                : { sidebar: mixHex('#0c0c0e', accent, 0.1), selected: mixHex('#1c1c1f', accent, 0.3), accent, background: mixHex('#0f0f11', accent, 0.12) };
        };
        window.customThemePresets = [
            // The built-in Dark theme, not a custom theme. Its colors start the fields when the user edits it. The sidebar is
            // the color that the Dark sidebar shows: #120e1a with its 9% purple wash.
            { name: 'Coolify', theme: null, swatch: { sidebar: '#1a0f2d', selected: '#1c1c1c', accent: '#6b16ed', background: '#0a0a0a' } },
            { name: 'Midnight', theme: { sidebar: '#0f172a', selected: '#2e4a7d', accent: '#f2458f', background: '#1a2338' } },
            { name: 'Forest', theme: { sidebar: '#12342b', selected: '#2c6e57', accent: '#f4b860', background: '#1b2a25' } },
            { name: 'Ember', theme: { sidebar: '#3b1410', selected: '#8f2d1f', accent: '#ffb86b', background: '#241816' } },
            { name: 'Slate', theme: { sidebar: '#2b3038', selected: '#4a5361', accent: '#6cc4f5', background: '#353b45' } },
            { name: 'Nord', theme: { sidebar: '#2e3440', selected: '#4c566a', accent: '#88c0d0', background: '#3b4252' } },
            { name: 'Dracula', theme: { sidebar: '#21222c', selected: '#44475a', accent: '#bd93f9', background: '#282a36' } },
            { name: 'Catppuccin Mocha', theme: { sidebar: '#181825', selected: '#45475a', accent: '#cba6f7', background: '#1e1e2e' } },
            { name: 'Gruvbox Dark', theme: { sidebar: '#282828', selected: '#504945', accent: '#fe8019', background: '#32302f' } },
            { name: 'One Dark', theme: { sidebar: '#21252b', selected: '#3e4451', accent: '#61afef', background: '#282c34' } },
            { name: 'Rosé Pine', theme: { sidebar: '#1f1d2e', selected: '#403d52', accent: '#c4a7e7', background: '#26233a' } },
            { name: 'Solarized Dark', theme: { sidebar: '#002b36', selected: '#144956', accent: '#268bd2', background: '#073642' } },
            { name: 'Tokyo Night', theme: { sidebar: '#1a1b26', selected: '#414868', accent: '#7aa2f7', background: '#1f2335' } },
            { name: 'GitHub Dark', theme: { sidebar: '#010409', selected: '#21262d', accent: '#2f81f7', background: '#0d1117' } },
            { name: 'Aubergine', theme: { sidebar: '#3f0e40', selected: '#1164a3', accent: '#1164a3', background: '#ffffff' } },
            { name: 'GitHub Light', theme: { sidebar: '#f6f8fa', selected: '#dde4ec', accent: '#0969da', background: '#ffffff' } },
            { name: 'Catppuccin Latte', theme: { sidebar: '#e6e9ef', selected: '#bcc0cc', accent: '#8839ef', background: '#eff1f5' } },
            { name: 'Gruvbox Light', theme: { sidebar: '#fbf1c7', selected: '#d5c4a1', accent: '#af3a03', background: '#f2e5bc' } },
            { name: 'Rosé Pine Dawn', theme: { sidebar: '#fffaf3', selected: '#dfdad9', accent: '#907aa9', background: '#f2e9e1' } },
            // Selected is base2 (#eee8d5) mixed 30% toward base1 (#93a1a1); Solarized has no color between them.
            { name: 'Solarized Light', theme: { sidebar: '#eee8d5', selected: '#d3d3c5', accent: '#268bd2', background: '#fdf6e3' } },
            { name: 'Paper', theme: { sidebar: '#ebe6da', selected: '#d9d1bf', accent: '#c2410c', background: '#f7f4ec' } },
            { name: 'Blossom', theme: { sidebar: '#fde8f1', selected: '#f9c4dc', accent: '#d61f69', background: '#fff7fa' } },
        ];
        // Sets the variables that app.css derives the custom theme from. The sidebar gets its own
        // light/dark scheme (data-sidebar-scheme) when it differs from the page.
        window.applyCustomTheme = (theme) => {
            const root = document.documentElement;
            const isDark = window.isDarkColor(theme.background);
            const sidebarIsDark = window.isDarkColor(theme.sidebar);
            Object.entries({
                '--theme-bg': theme.background,
                '--theme-text': window.readableTextOn(theme.background),
                '--theme-light': isDark ? '0' : '1',
                '--theme-sidebar': theme.sidebar,
                '--theme-sidebar-text': window.readableTextOn(theme.sidebar),
                '--theme-sidebar-light': sidebarIsDark ? '0' : '1',
                '--theme-selected': theme.selected,
                '--theme-selected-text': window.readableTextOn(theme.selected),
                '--theme-base-color': window.hexToOklch(theme.accent),
                '--theme-accent-foreground': window.themeAccentForeground(theme.accent),
                '--theme-accent-text': window.themeAccentTextOn(theme.accent, theme.background),
                '--theme-sidebar-accent-text': window.themeAccentTextOn(theme.accent, theme.sidebar),
            }).forEach(([name, value]) => root.style.setProperty(name, value));
            root.dataset.theme = 'custom';
            root.classList.toggle('dark', isDark);
            if (sidebarIsDark === isDark) {
                delete root.dataset.sidebarScheme;
            } else {
                root.dataset.sidebarScheme = sidebarIsDark ? 'dark' : 'light';
            }
            document.querySelector('meta[name=theme-color]')?.setAttribute('content', theme.background);
        };
        window.instanceTheme = () => window.parseCustomTheme(window.instanceCustomTheme);
        window.usesInstanceTheme = () => !localStorage.getItem('theme') && window.instanceTheme() !== null;
        // The theme in use: the user's own choice, else the instance theme as "custom", else "dark".
        window.selectedTheme = () => {
            if (localStorage.getItem('theme') === 'purple') localStorage.setItem('theme', 'custom');
            return localStorage.getItem('theme') || (window.instanceTheme() ? 'custom' : 'dark');
        };
        window.storedUiScale = () => ['80', '90', '100'].includes(localStorage.uiScale) ? localStorage.uiScale : '100';
        window.applyStoredTheme = () => {
            const root = document.documentElement;
            const theme = window.selectedTheme();
            root.dataset.navStyle = localStorage.navStyle === 'floating' ? 'floating' : 'default';
            // The old 'navItems' key is ignored on purpose, so that every browser starts on Flat one time.
            root.dataset.navItems = localStorage.uiStyle === '3d' ? '3d' : 'flat';
            root.dataset.uiScale = window.storedUiScale();
            if (localStorage.themeColor) localStorage.themeColor = window.normalizeThemeColor(localStorage.themeColor);
            if (theme === 'custom') {
                window.applyCustomTheme(window.usesInstanceTheme() ? window.instanceTheme() : window.storedCustomTheme());
                return;
            }

            const isDark = theme === 'dark' || (theme === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
            root.classList.toggle('dark', isDark);
            root.dataset.theme = isDark ? 'dark' : 'light';
            delete root.dataset.sidebarScheme;
            root.style.setProperty('--theme-base-color', window.hexToOklch(localStorage.themeColor));
            root.style.setProperty('--theme-accent-foreground', window.themeAccentForeground(localStorage.themeColor));
            document.querySelector('meta[name=theme-color]')?.setAttribute('content', isDark ? '#101010' : '#ffffff');
        };
        // Alpine state of the Custom theme dialog (components/theme-controls/custom-dialog.blade.php): presets, four
        // colors, the share code, and the iTerm2 import. It edits a draft; a null draft is the built-in Dark theme.
        // The page state adds saveCustomTheme(). Returned as property descriptors, so the draftColors getter survives.
        window.customThemeEditor = (state) => Object.defineProperties(state, Object.getOwnPropertyDescriptors({
            presets: window.customThemePresets,
            dialogOpen: false,
            draft: null,
            get draftColors() {
                return this.draft ?? window.customThemePresets[0].swatch;
            },
            shareCode: '',
            shareCodeInvalid: false,
            shareCodeCopied: false,
            openDialogWith(theme) {
                this.setDraft(theme && { ...theme });
                this.dialogOpen = true;
            },
            setDraft(theme) {
                this.draft = theme;
                this.shareCode = window.serializeCustomTheme(this.draftColors);
                this.shareCodeInvalid = false;
            },
            setDraftColor(key, value) {
                const theme = window.parseCustomTheme(window.serializeCustomTheme({ ...this.draftColors, [key]: value }));
                if (theme) {
                    this.setDraft(theme);
                }
            },
            // A share code, or the content of an iTerm2 .itermcolors file.
            readShareCode(code) {
                const theme = window.parseCustomTheme(code) ?? window.parseItermColors?.(code);
                if (theme) {
                    this.setDraft(theme);
                    return;
                }
                this.shareCodeInvalid = code.trim() !== '';
            },
            async importItermFile(input) {
                const file = input.files?.[0];
                input.value = '';
                if (file) {
                    this.readShareCode(file.size > 1024 * 1024 ? 'too large' : await file.text());
                }
            },
            async copyShareCode() {
                try {
                    await window.copyText(this.shareCode);
                    this.shareCodeCopied = true;
                    setTimeout(() => this.shareCodeCopied = false, 1500);
                } catch {
                    this.$refs.shareCode?.select();
                }
            },
            isDraftPreset(preset) {
                return preset.theme === null || this.draft === null
                    ? preset.theme === this.draft
                    : window.serializeCustomTheme(preset.theme) === window.serializeCustomTheme(this.draft);
            },
            textOn(color) {
                return window.readableTextOn(color);
            },
            accentFill(color) {
                return window.themeAccentFill(color);
            },
            accentTextOn(color) {
                return window.themeAccentForeground(color);
            },
        }));
        // Alpine state for the theme controls on the Appearance page (x-data="themeControls()").
        window.themeControls = () => window.customThemeEditor({
            theme: window.selectedTheme(),
            customTheme: window.usesInstanceTheme() ? window.instanceTheme() : window.storedCustomTheme(),
            instanceTheme: window.instanceTheme(),
            usesInstanceTheme: window.usesInstanceTheme(),
            pageWidth: localStorage.getItem('pageWidth') || 'centered',
            navStyle: localStorage.getItem('navStyle') === 'floating' ? 'floating' : 'default',
            navItems: localStorage.getItem('uiStyle') === '3d' ? '3d' : 'flat',
            chartTimes: localStorage.getItem('chartTimes') === 'utc' ? 'utc' : 'local',
            uiScale: window.storedUiScale(),
            setTheme(type) {
                this.theme = type;
                this.usesInstanceTheme = false;
                localStorage.setItem('theme', type);
                window.applyStoredTheme();
            },
            // Forgets the user's own theme choice, so the instance theme applies again.
            useInstanceTheme() {
                localStorage.removeItem('theme');
                this.theme = 'custom';
                this.customTheme = window.instanceTheme();
                this.usesInstanceTheme = true;
                window.applyStoredTheme();
            },
            openCustomDialog() {
                this.openDialogWith(this.theme === 'custom' ? this.customTheme : null);
            },
            saveCustomTheme() {
                this.dialogOpen = false;
                if (this.draft === null) {
                    localStorage.removeItem('customTheme');
                    this.setTheme('dark');
                    return;
                }
                this.customTheme = { ...this.draft };
                localStorage.setItem('customTheme', window.serializeCustomTheme(this.customTheme));
                localStorage.setItem('themeColor', this.customTheme.accent);
                this.setTheme('custom');
            },
            setWidth(width) {
                this.pageWidth = width;
                localStorage.setItem('pageWidth', width);
                window.dispatchEvent(new CustomEvent('page-width-changed', { detail: width }));
            },
            setNavStyle(style) {
                this.navStyle = style;
                localStorage.setItem('navStyle', style);
                document.documentElement.dataset.navStyle = style;
            },
            setNavItems(style) {
                this.navItems = style;
                localStorage.setItem('uiStyle', style);
                document.documentElement.dataset.navItems = style;
            },
            setUiScale(scale) {
                this.uiScale = scale;
                localStorage.setItem('uiScale', scale);
                document.documentElement.dataset.uiScale = scale;
            },
            setChartTimes(value) {
                this.chartTimes = value;
                localStorage.setItem('chartTimes', value);
            },
        });
        // Alpine state of the instance theme on Settings > Advanced (livewire/settings/custom-theme.blade.php).
        // Save stores the draft on the server; the "Coolify" preset removes the instance theme.
        window.instanceThemeControls = (wire) => window.customThemeEditor({
            customTheme: window.instanceTheme(),
            openCustomDialog() {
                this.openDialogWith(this.customTheme);
            },
            async saveCustomTheme() {
                const code = this.draft && window.serializeCustomTheme(this.draft);
                const saved = await wire.saveCustomTheme(code);
                if (saved === undefined || saved !== code) return;
                this.dialogOpen = false;
                window.instanceCustomTheme = saved;
                this.customTheme = window.instanceTheme();
                window.applyStoredTheme();
            },
        });

        // wire:navigate copies the server <html> attributes over the live ones, which removes
        // the theme class and colors. Apply them again in the same task as the swap, before
        // the browser can paint the new page (livewire:navigated can run after a paint).
        document.addEventListener('livewire:navigating', (event) => event.detail.onSwap(window.applyStoredTheme));
        window.applyStoredTheme();
    })();
</script>

<head>
    <meta charset="utf-8">
    <style>
        /* The page background in the saved theme before app.css loads, so a full page load does not
           paint the browser default (white with a light OS theme). :where() keeps app.css in charge after it loads. */
        :where(html) { background-color: oklch(98.5% 0 0); }
        :where(html.dark) { background-color: oklch(14.48% 0 0); }
        :where(html[data-theme="custom"]) { background-color: var(--theme-bg); }
    </style>
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="robots" content="noindex">
    <meta name="theme-color" content="#101010" id="theme-color-meta" />
    <meta name="color-scheme" content="dark light" />
    <meta name="Description" content="Coolify: An open-source & self-hostable Heroku / Netlify / Vercel alternative" />
    <meta name="viewport" content="width=device-width,initial-scale=1" />
    <meta name="twitter:card" content="summary_large_image" />
    <meta name="twitter:site" content="@coolifyio" />
    <meta name="twitter:title" content="Coolify" />
    <meta name="twitter:description" content="An open-source & self-hostable Heroku / Netlify / Vercel alternative." />
    <meta name="twitter:image" content="https://cdn.coollabs.io/og-images/coolify.png" />
    <meta property="og:type" content="website" />
    <meta property="og:url" content="https://coolify.io" />
    <meta property="og:title" content="Coolify" />
    <meta property="og:description" content="An open-source & self-hostable Heroku / Netlify / Vercel alternative." />
    <meta property="og:site_name" content="Coolify" />
    <meta property="og:image" content="https://cdn.coollabs.io/og-images/coolify.png" />
    @use('App\Models\InstanceSettings')
    @php

        $instanceSettings = instanceSettings();
        $name = null;

        if ($instanceSettings) {
            $displayName = $instanceSettings->getTitleDisplayName();

            if (strlen($displayName) > 0) {
                $name = $displayName . ' ';
            }
        }
    @endphp
    <title>{{ $name }}{{ $title ?? 'Coolify' }}</title>
    @env('local')
        <link rel="icon" href="{{ asset('coolify-logo-dev-transparent.png') }}" type="image/png" />
    @else
        <link rel="icon" href="{{ asset('favicon.ico') }}" sizes="32x32" />
        <link rel="icon" href="{{ asset('coolify-logo.svg') }}" type="image/svg+xml" />
    @endenv
    <link rel="apple-touch-icon" href="{{ asset('apple-touch-icon.png') }}" />
    <link rel="manifest" href="{{ asset('site.webmanifest') }}" />
    <meta name="apple-mobile-web-app-title" content="Coolify" />
    <meta name="csrf-token" content="{{ csrf_token() }}">
    {{-- Svelte (Inertia) pages set $inertia (inertia.blade.php). They load no Livewire and no Alpine, so they skip
         app.js and the Alpine parts of this layout. Their bundle has the same toasts, tooltip, and page globals. --}}
    @php($inertia = $inertia ?? false)
    <script data-navigate-once>
        // App\Support\UiStack::preferred(): the stack of a full page load without ?ui= (the interface picked in
        // Appearance, a HttpOnly cookie, or config('ui.stack')). When it is svelte, nothing adds ?ui=svelte.
        window.__coolifyUiPreferred = @json(\App\Support\UiStack::preferred(request()));
    </script>
@unless ($inertia)
    <script data-navigate-once>
        // A history entry that an Inertia visit of the Svelte UI made (its state holds the Inertia page) shows the
        // Svelte version. Back or Forward to it can load this Livewire page instead: the full load of the entry has
        // no ?ui= (the default stack), or Chrome keeps it in this document and Livewire ignores its state, which
        // leaves this page on the screen. Load it again with ?ui=svelte in place of the entry.
        // keepSvelteUiInHistory() in resources/js/inertia/lib/shell.svelte.ts handles the entry that the user leaves.
        (function () {
            const isSvelteEntry = (state) => Boolean(state && state.page && state.page.component);
            const loadInSvelte = () => {
                if (window.__coolifyUiPreferred === 'svelte') {
                    // A full load opens Svelte without ?ui=. Drop the Inertia state first, so a page without a
                    // Svelte version does not land here again.
                    window.history.replaceState(null, '');
                    window.location.reload();
                    return;
                }
                const url = new URL(window.location.href);
                if (url.searchParams.has('ui')) {
                    window.location.reload();
                    return;
                }
                url.searchParams.set('ui', 'svelte');
                window.location.replace(url.href);
            };
            if (isSvelteEntry(window.history.state)) {
                const url = new URL(window.location.href);
                if (!url.searchParams.has('ui')) {
                    loadInSvelte();
                }
            }
            window.addEventListener('popstate', (event) => isSvelteEntry(event.state) && loadInSvelte());
        })();
    </script>
@endunless
@unless ($inertia)
    <script data-navigate-once>
        // The handlers of x-resource-logo (components/resource-logo.blade.php). They are here and not in app.js,
        // because a module script runs after the page is parsed, and a logo can fail to load before that.
        /** A resource favicon loaded: show it in place of the logo. */
        window.resourceLogoLoaded = function resourceLogoLoaded(img) {
          img.closest('[data-resource-logo]')?.querySelector('[data-resource-logo-image]')?.setAttribute('hidden', '');
          img.removeAttribute('hidden');
        };

        /** A resource logo failed to load: drop a favicon, try the fallback URL of a logo, then show the resource type icon instead. */
        window.resourceLogoError = function resourceLogoError(img) {
          if (img.hasAttribute('data-resource-logo-favicon')) {
            img.remove();
            return;
          }
          if (img.dataset.fallback && img.src !== img.dataset.fallback) {
            img.src = img.dataset.fallback;
            return;
          }
          const wrapper = img.closest('[data-resource-logo]');
          wrapper?.querySelector('[data-resource-logo-image]')?.setAttribute('hidden', '');
          if (!wrapper?.querySelector('[data-resource-logo-favicon]:not([hidden])')) {
            wrapper?.querySelector('[data-resource-logo-icon]')?.removeAttribute('hidden');
          }
        };
    </script>
@endunless
    @vite([...($inertia ? [] : ['resources/js/app.js']), 'resources/css/app.css'])
    @yield('head')
    <script>
        // Update theme-color meta tag (non-critical, can run async)
        const isDark = document.documentElement.classList.contains('dark');
        document.getElementById('theme-color-meta')?.setAttribute('content', document.documentElement.dataset.theme === 'custom'
            ? window.storedCustomTheme().background
            : (isDark ? '#101010' : '#ffffff'));
    </script>
    <style>
        [x-cloak] {
            display: none !important;
        }
    </style>
    @if (config('app.name') == 'Coolify Cloud')
        <script defer data-domain="app.coolify.io" src="https://analytics.coollabs.io/js/plausible.js"></script>
    @endif
    @auth
@if ($inertia)
        {{-- Svelte pages bundle Echo, ApexCharts, and DOMPurify (resources/js/inertia/lib/echo.ts, lib/sanitize.ts,
             components/analytics/apex.ts). lib/echo.ts reads the Reverb settings of the inline setup below from this tag. --}}
        <meta name="coolify-realtime" data-key="{{ config('constants.pusher.app_key') }}" data-host="{{ config('constants.pusher.host') }}" data-port="{{ getRealtime() }}">
@else
        <script type="text/javascript" src="{{ URL::asset('js/echo.js') }}"></script>
        <script type="text/javascript" src="{{ URL::asset('js/pusher.js') }}"></script>
        <script type="text/javascript" src="{{ URL::asset('js/apexcharts.js') }}"></script>
        <script type="text/javascript" src="{{ URL::asset('js/purify.min.js') }}"></script>
@endif
        {{-- The saved stars of the resource sidebar menus (resources/js/starred-menu.js; Svelte: lib/starredMenu.svelte.ts). --}}
        <script type="application/json" id="starred-menu-items">@json((object) (auth()->user()->starred_menu_items ?? []))</script>
    @endauth
    </head>
@section('body')

<body class="dark:text-inherit text-black">
    @unless ($inertia)
        <x-toast />
    @endunless
    <x-ui-stack-hint />
    @unless ($inertia)
        <x-icon-tooltip />
    @endunless
    {{-- Copied by resources/js/canvas/ExperimentalBadge.svelte, so the canvas toolbars show the same badge. --}}
    <template data-experimental-badge><x-experimental-badge class="shrink-0" /></template>
    <script data-navigate-once>
        // Pages that this request shows with Svelte (Inertia) cannot load through wire:navigate.
        // Load them in full. On an Inertia page, the Inertia router takes every visit (lib/shell.svelte.ts).
        window.__coolifySvelteUris = @json(\App\Support\UiStack::svelteUris(request()));
@unless ($inertia)
        document.addEventListener('livewire:navigate', (event) => {
            const url = event.detail.url;
            if (url.origin !== window.location.origin) {
                return;
            }
            const isSveltePage = window.__coolifySvelteUris.some((uri) =>
                new RegExp('^' + uri.replace(/[.*+?^$()|[\]\\]/g, '\\$&').replace(/\/\{[^/}]+\\\?\}/g, '(?:/[^/]+)?').replace(/\{[^/}]+\}/g, '[^/]+') + '/?$').test(url.pathname));
            if (isSveltePage) {
                event.preventDefault();
                window.location.href = url.href;
            }
        });

        // Global HTML sanitization function using DOMPurify
        window.sanitizeHTML = function (html) {
            if (!html) return '';
            const URL_RE = /^(https?:|mailto:)/i;
            const config = {
                ALLOWED_TAGS: ['a', 'b', 'br', 'code', 'del', 'div', 'em', 'i', 'mark', 'p', 'pre', 's', 'span', 'strong',
                    'u'
                ],
                ALLOWED_ATTR: ['class', 'href', 'target', 'title', 'rel'],
                ALLOW_DATA_ATTR: false,
                FORBID_TAGS: ['script', 'object', 'embed', 'applet', 'iframe', 'form', 'input', 'button', 'select',
                    'textarea', 'details', 'summary', 'dialog', 'style'
                ],
                FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'onfocus', 'onblur', 'onchange',
                    'onsubmit', 'ontoggle', 'style'
                ],
                KEEP_CONTENT: true,
                RETURN_DOM: false,
                RETURN_DOM_FRAGMENT: false,
                SANITIZE_DOM: true,
                SANITIZE_NAMED_PROPS: true,
                // Keeps template-like text, such as a Compose variable. Alpine and Livewire do not run text, and the lists above and the hook below remove every directive.
                SAFE_FOR_TEMPLATES: false,
                ALLOWED_URI_REGEXP: URL_RE,
                // ALLOWED_URI_REGEXP also checks attributes that DOMPurify does not count as URI-safe: target="_blank" would go.
                ADD_URI_SAFE_ATTR: ['target', 'rel']
            };

            // One-time hook registration (idempotent pattern)
            if (!window.__dpLinkHook) {
                DOMPurify.addHook('afterSanitizeAttributes', node => {
                    // Remove Alpine.js directives to prevent XSS
                    if (node.hasAttributes && node.hasAttributes()) {
                        const attrs = Array.from(node.attributes);
                        attrs.forEach(attr => {
                            // Remove x-* attributes (Alpine directives)
                            if (attr.name.startsWith('x-')) {
                                node.removeAttribute(attr.name);
                            }
                            // Remove @* attributes (Alpine event shorthand)
                            if (attr.name.startsWith('@')) {
                                node.removeAttribute(attr.name);
                            }
                            // Remove :* attributes (Alpine binding shorthand)
                            if (attr.name.startsWith(':')) {
                                node.removeAttribute(attr.name);
                            }
                        });
                    }

                    // Existing link sanitization
                    if (node.nodeName === 'A' && node.hasAttribute('href')) {
                        const href = node.getAttribute('href') || '';
                        if (!URL_RE.test(href)) node.removeAttribute('href');
                    }

                    // Keeps only target="_blank", always without access to this page.
                    if (node.hasAttribute('target') && node.getAttribute('target') !== '_blank') {
                        node.removeAttribute('target');
                    }
                    if (node.getAttribute('target') === '_blank') {
                        node.setAttribute('rel', 'noopener noreferrer');
                    } else {
                        node.removeAttribute('rel');
                    }
                });
                window.__dpLinkHook = true;
            }
            return DOMPurify.sanitize(html, config);
        };
@endunless

@unless ($inertia)
        // Chart and editor colors of the Livewire chart scripts and the Monaco editor. The chart helpers
        // (chartTooltipTime, syncChartTooltips, renderChartLegend) are in resources/js/charts.js.
        let theme = window.selectedTheme()
        let cpuColor = '#1e90ff'
        let ramColor = '#00ced1'
        // Chart text follows the CSS text color, so it stays readable after a theme change without a re-render
        // (for example a page that Livewire restores from its cache on Back).
        const textColor = 'currentColor'
        let editorBackground = '#181818'
        let editorTheme = 'blackboard'

        function checkTheme() {
            theme = window.selectedTheme()
            if (theme == 'system') {
                theme = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
            }
            if (theme == 'dark' || (theme == 'custom' && document.documentElement.classList.contains('dark'))) {
                cpuColor = '#1e90ff'
                ramColor = '#00ced1'
                editorBackground = '#181818'
                editorTheme = 'blackboard'
            } else {
                cpuColor = '#1e90ff'
                ramColor = '#00ced1'
                editorBackground = '#ffffff'
                editorTheme = null
            }
        }
@endunless
        @auth
@unless ($inertia)
            window.Pusher = Pusher;
            const EchoConstructor = typeof Echo === 'function' ? Echo : Echo.default;
            window.Echo = new EchoConstructor({
                broadcaster: 'reverb',
                key: "{{ config('constants.pusher.app_key') }}" || 'coolify',
                wsHost: "{{ config('constants.pusher.host') }}" || window.location.hostname,
                wsPort: "{{ getRealtime() }}",
                wssPort: "{{ getRealtime() }}",
                forceTLS: window.location.protocol === 'https:',
                encrypted: true,
                enableStats: false,
                enableLogging: true,
                enabledTransports: ['ws', 'wss'],
                disableStats: true,
                // Add auto reconnection settings
                enabledTransports: ['ws', 'wss'],
                disabledTransports: ['sockjs', 'xhr_streaming', 'xhr_polling'],
                // Attempt to reconnect on connection lost
                autoReconnect: true,
                // Wait 1 second before first reconnect attempt
                reconnectionDelay: 1000,
                // Maximum delay between reconnection attempts
                maxReconnectionDelay: 1000,
                // Multiply delay by this number for each reconnection attempt
                reconnectionDelayGrowth: 1,
                // Maximum number of reconnection attempts
                maxAttempts: 15
            });
@endunless
        @endauth
        @unless ($inertia)
        let checkHealthInterval = null;
        let checkIfIamDeadInterval = null;

        document.addEventListener('livewire:init', () => {
            window.Livewire.on('reloadWindow', (timeout) => {
                if (timeout) {
                    setTimeout(() => {
                        window.location.reload();
                    }, timeout);
                    return;
                } else {
                    window.location.reload();
                }
            })
            window.Livewire.on('info', (message) => {
                if (typeof message === 'string') {
                    window.toast('Info', {
                        type: 'info',
                        description: message,
                    })
                    return;
                }
                if (message.length == 1) {
                    window.toast('Info', {
                        type: 'info',
                        description: message[0],
                    })
                } else if (message.length == 2) {
                    window.toast(message[0], {
                        type: 'info',
                        description: message[1],
                    })
                }
            })
            window.Livewire.on('error', (message) => {
                if (typeof message === 'string') {
                    window.toast('Error', {
                        type: 'danger',
                        description: message,
                    })
                    return;
                }
                if (message.length == 1) {
                    window.toast('Error', {
                        type: 'danger',
                        description: message[0],
                    })
                } else if (message.length == 2) {
                    window.toast(message[0], {
                        type: 'danger',
                        description: message[1],
                    })
                }
            })
            window.Livewire.on('warning', (message) => {
                if (typeof message === 'string') {
                    window.toast('Warning', {
                        type: 'warning',
                        description: message,
                    })
                    return;
                }
                if (message.length == 1) {
                    window.toast('Warning', {
                        type: 'warning',
                        description: message[0],
                    })
                } else if (message.length == 2) {
                    window.toast(message[0], {
                        type: 'warning',
                        description: message[1],
                    })
                }
            })
            window.Livewire.on('success', (message) => {
                if (typeof message === 'string') {
                    window.toast('Success', {
                        type: 'success',
                        description: message,
                    })
                    return;
                }
                if (message.length == 1) {
                    window.toast('Success', {
                        type: 'success',
                        description: message[0],
                    })
                } else if (message.length == 2) {
                    window.toast(message[0], {
                        type: 'success',
                        description: message[1],
                    })
                }
            })
        });
        @endunless
    </script>
</body>
@show

</html>
