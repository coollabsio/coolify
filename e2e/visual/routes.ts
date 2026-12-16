/**
 * The pages that have a Livewire and a Svelte version (Route::ui). parity.spec.ts compares the two.
 * Seed the data first: ./scripts/dev exec php artisan db:seed --class=VisualFixtureSeeder
 */
export type ParityRoute = {
    /** Unique; `scripts/ui-parity <name>` runs only this route. */
    name: string;
    /** Path without `?ui=`. */
    path: string;
    /** CSS selectors of dynamic regions (relative times, versions). They are painted over on both stacks. */
    mask?: string[];
    /** Pixels that may differ. Default 0. */
    maxDiffPixels?: number;
    /** Per-pixel color distance (0..1) that still counts as equal. Default 0. */
    threshold?: number;
};

/** The fixed UUIDs of database/seeders/VisualFixtureSeeder.php. */
export const fixture = {
    storages: {
        aws: 'visual-fixture-s3-aws',
        r2: 'visual-fixture-s3-r2',
        unusable: 'visual-fixture-s3-unusable',
    },
} as const;

export const routes: ParityRoute[] = [
    { name: 'storages', path: '/storages' },
    { name: 'settings-updates', path: '/settings/updates' },
    { name: 'settings-backup', path: '/settings/backup' },
    { name: 'settings-index', path: '/settings' },
    { name: 'settings-advanced', path: '/settings/advanced' },
    { name: 'settings-email', path: '/settings/email' },
    { name: 'settings-oauth', path: '/settings/oauth' },
    { name: 'settings-oauth-provider', path: '/settings/oauth/github' },
    { name: 'destinations', path: '/destinations' },
    { name: 'appearance', path: '/profile/appearance' },
    { name: 'profile', path: '/profile' },
    { name: 'team', path: '/team' },
    // ?view= keeps the remembered list view off the canvas, which would redirect.
    { name: 'projects', path: '/projects?view=grid' },
    { name: 'projects-table', path: '/projects?view=table' },
    // Grid cards draw live Sentinel charts; ?view=table opens the table, which has none.
    { name: 'servers', path: '/servers?view=table', mask: ['[id^="dashboard-server-metrics-"]'] },
    // The project of the dev seed ("My first project", uuid "project").
    { name: 'project-show', path: '/project/project?view=grid' },
    { name: 'server-danger', path: '/server/localhost/danger' },
    { name: 'server-ca-certificate', path: '/server/localhost/ca-certificate' },
    { name: 'server-cloud-provider-token', path: '/server/localhost/cloud-provider-token' },
    { name: 'server-private-key', path: '/server/localhost/private-key' },
    { name: 'server-destinations', path: '/server/localhost/destinations' },
    { name: 'server-resources', path: '/server/localhost/resources?view=list' },
    { name: 'server-advanced', path: '/server/localhost/advanced' },
    { name: 'server-show', path: '/server/localhost' },
];
