import { authFile } from '../lib/env.js';

export const visualAuthFile = authFile('visual.json');

/** Browser time of every parity page, so client-side dates do not change between the two shots. */
export const FIXED_NOW = Date.parse('2026-01-15T12:00:00Z');

export type Theme = 'light' | 'dark';

/**
 * The same localStorage keys that the theme script in resources/views/layouts/base.blade.php reads, set
 * before any page script runs. The popup keys hide the sponsorship, notification, and real-time reminders,
 * which show at random times.
 */
export function pinBrowserState({ theme, now }: { theme: Theme; now: number }): void {
    const values: Record<string, string> = {
        theme,
        pageWidth: 'centered',
        navStyle: 'default',
        navItems: '3d',
        uiScale: '100',
        chartTimes: 'utc',
        sidebarCollapsed: 'false',
        popupSponsorship: String(now),
        popupNotification: String(now),
        popupRealtime: 'disabled',
    };
    for (const key of ['customTheme', 'themeColor', 'customMode']) {
        localStorage.removeItem(key);
    }
    for (const [key, value] of Object.entries(values)) {
        localStorage.setItem(key, value);
    }
}
