import { authFile } from '../lib/env.js';

export type Actor = 'root' | 'admin' | 'member';

/**
 * The user of a parity run (VISUAL_ACTOR, default root). `admin` and `member` are the root-team users of
 * VisualFixtureSeeder::seedRoleUsers(). Each actor has its own session file, baselines, and output.
 */
export const visualActor: Actor = (() => {
    const actor = process.env.VISUAL_ACTOR ?? 'root';
    if (actor !== 'root' && actor !== 'admin' && actor !== 'member') {
        throw new Error(`VISUAL_ACTOR=${actor}: use root, admin, or member.`);
    }
    return actor;
})();

export const visualAuthFile = authFile(visualActor === 'root' ? 'visual.json' : `visual-${visualActor}.json`);

/** The saved session of a fixture user of a `session` route (routes.ts), written by auth.setup.ts. */
export const fixtureSessionFile = (session: 'twofactor' | 'unverified'): string => authFile(`visual-session-${session}.json`);

/** Login of the actor: root from ROOT_USER_EMAIL/ROOT_USER_PASSWORD, the others from the seeder. */
export const actorCredentials = (rootEmail: () => string, rootPassword: () => string): { email: string; password: string } =>
    visualActor === 'root' ? { email: rootEmail(), password: rootPassword() } : { email: `${visualActor}@example.com`, password: 'password' };

/** Subdirectory of output/ and output/.baseline/ for the actor; root keeps the top level. */
export const actorDir = visualActor === 'root' ? '' : visualActor;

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
        uiStyle: 'flat',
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
