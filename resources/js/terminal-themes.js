// The xterm color themes of the console terminal. The keys match the console themes of the toolbar
// (livewire/project/shared/execute-container-command.blade.php, inertia/components/terminal/themes.ts).

const baseApplicationTerminalTheme = {
    black: '#675f70',
    red: '#ef7272',
    green: '#7bd88f',
    yellow: '#e7bd68',
    blue: '#85aacb',
    magenta: '#c792ea',
    cyan: '#72d5d0',
    white: '#d8d2df',
    brightBlack: '#8a8292',
    brightRed: '#ff9b9b',
    brightGreen: '#a5e7b2',
    brightYellow: '#f2d596',
    brightBlue: '#b0c8df',
    brightMagenta: '#ddb3f4',
    brightCyan: '#a7e8e4',
    brightWhite: '#ffffff',
    foreground: '#eee9f2',
    background: '#00000000',
    overviewRulerBorder: '#00000000',
};

function createApplicationTerminalTheme(accent, colors = {}) {
    return {
        ...baseApplicationTerminalTheme,
        cursor: accent,
        cursorAccent: '#101012',
        selectionBackground: `${accent}66`,
        ...colors,
    };
}

function customThemeAccent() {
    const color = localStorage.getItem('themeColor') || '#6b16ed';

    if (!/^#[0-9a-f]{6}$/i.test(color)) {
        return '#7c3aed';
    }

    const channels = color.match(/[a-f\d]{2}/gi).map((channel) => (
        Math.round(parseInt(channel, 16) * 0.85 + 255 * 0.15)
    ));

    return `#${channels.map((channel) => channel.toString(16).padStart(2, '0')).join('')}`;
}

/**
 * The "system" theme follows the page. A custom theme can be light or dark: it sets only the cursor accent,
 * and the page brightness picks the text colors.
 */
export function createSystemTerminalTheme() {
    const isCustomTheme = document.documentElement.dataset.theme === 'custom';

    if (document.documentElement.classList.contains('dark')) {
        return createApplicationTerminalTheme(isCustomTheme ? customThemeAccent() : '#8C8E9C');
    }

    return createApplicationTerminalTheme(isCustomTheme ? customThemeAccent() : '#52525b', {
        black: '#18181b',
        red: '#dc2626',
        green: '#15803d',
        yellow: '#a16207',
        blue: '#2563eb',
        magenta: '#9333ea',
        cyan: '#0e7490',
        white: '#52525b',
        brightBlack: '#71717a',
        brightRed: '#b91c1c',
        brightGreen: '#166534',
        brightYellow: '#854d0e',
        brightBlue: '#1d4ed8',
        brightMagenta: '#7e22ce',
        brightCyan: '#155e75',
        brightWhite: '#18181b',
        foreground: '#18181b',
    });
}

const fixedTerminalThemes = {
    'shadows-midnight': createApplicationTerminalTheme('#6d7a7c', {
        blue: '#7392ad',
        cyan: '#7fa3a6',
        brightBlue: '#9bb4c9',
        brightCyan: '#a8c4c6',
    }),
    'shadows-golden-hour': createApplicationTerminalTheme('#bf8c3c', {
        yellow: '#d9a759',
        red: '#df7756',
        brightYellow: '#edc987',
        brightRed: '#efa086',
    }),
    'shadows-cosmic-purple': createApplicationTerminalTheme('#A76DBE', {
        blue: '#8f86d9',
        magenta: '#c58ad8',
        brightBlue: '#b1a9ed',
        brightMagenta: '#ddb0e9',
    }),
    'shadows-neon-glow': createApplicationTerminalTheme('#DB425A', {
        red: '#ed5d72',
        magenta: '#f35fc2',
        brightRed: '#ff8c9d',
        brightMagenta: '#ff93d7',
    }),
    'shadows-icy-mist': createApplicationTerminalTheme('#93b7c4', {
        blue: '#8fb7d0',
        cyan: '#9acbd0',
        brightBlue: '#b9d5e5',
        brightCyan: '#c0e3e5',
    }),
    'shadows-tropical-storm': createApplicationTerminalTheme('#1fa771', {
        green: '#45c98b',
        cyan: '#4ec7ad',
        brightGreen: '#7de0ad',
        brightCyan: '#80dfcc',
    }),
    'shadows-golden-nebula': createApplicationTerminalTheme('#d4a20e', {
        yellow: '#e5bb35',
        red: '#ee755f',
        blue: '#718fc1',
        brightYellow: '#f4d375',
    }),
    'shadows-cosmic-lagoon': createApplicationTerminalTheme('#00b5b8', {
        blue: '#668de0',
        magenta: '#ba6ad0',
        cyan: '#38c6c8',
        brightCyan: '#76e0e2',
    }),
    'shadows-neon-nebula': createApplicationTerminalTheme('#ff55aa', {
        blue: '#6f91dd',
        magenta: '#ff72c1',
        cyan: '#51d5d5',
        brightMagenta: '#ffa1d4',
    }),
    'shadows-transparent': createApplicationTerminalTheme('#8C8E9C'),
};

const TERMINAL_THEME_NAMES = Object.freeze(['system', ...Object.keys(fixedTerminalThemes)]);

let systemTerminalTheme = null;

export function terminalThemeNames() {
    return TERMINAL_THEME_NAMES;
}

export function isTerminalTheme(name) {
    return TERMINAL_THEME_NAMES.includes(name);
}

/** Recomputes the "system" theme from the current page theme. */
export function refreshSystemTerminalTheme() {
    systemTerminalTheme = createSystemTerminalTheme();

    return systemTerminalTheme;
}

/** The xterm theme of `name`, or undefined for an unknown name. The "system" theme is computed on first use. */
export function terminalTheme(name) {
    if (name === 'system') {
        return systemTerminalTheme ?? refreshSystemTerminalTheme();
    }

    return Object.hasOwn(fixedTerminalThemes, name) ? fixedTerminalThemes[name] : undefined;
}

/** The saved console theme, or "system". */
export function savedTerminalTheme() {
    const saved = localStorage.getItem('coolify-console-theme');

    return isTerminalTheme(saved) ? saved : 'system';
}
