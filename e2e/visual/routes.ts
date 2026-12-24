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
    /** Regular expressions of dynamic text in the accessibility tree (random suggestions). Replaced on both stacks. */
    ariaMask?: string[];
    /** Pixels that may differ. Default 0. */
    maxDiffPixels?: number;
    /** Per-pixel color distance (0..1) that still counts as equal. Default 0. */
    threshold?: number;
    /**
     * The browser session of the route, instead of the session of the actor (VISUAL_ACTOR): `guest` has no session,
     * and the others are the fixture users of VisualFixtureSeeder::seedAuthUsers(), logged in by auth.setup.ts.
     * Full runs of a non-root actor skip these routes: they do not depend on the actor.
     */
    session?: FixtureSession;
};

/** `twofactor`: stopped at the two-factor challenge. `unverified`: logged in, without a verified email. */
export type FixtureSession = 'guest' | 'twofactor' | 'unverified';

/** The fixed UUIDs of database/seeders/VisualFixtureSeeder.php. */
export const fixture = {
    storages: {
        aws: 'visual-fixture-s3-aws',
        r2: 'visual-fixture-s3-r2',
        unusable: 'visual-fixture-s3-unusable',
    },
    destinations: {
        coolify: 'visual-fixture-destination-coolify',
        swarm: 'visual-fixture-destination-swarm',
    },
    security: {
        cloudToken: 'visual-fixture-cloud-hetzner',
        cloudInitScript: 'visual-fixture-cloud-init-docker',
    },
    /** Resource configuration pages: localhost, project "project", environment "production" (w4-framework). */
    resources: {
        environment: 'visual-fixture-production',
        application: 'visual-fixture-app',
        postgres: 'visual-fixture-postgres',
        service: 'visual-fixture-service',
        /** The path prefixes of the configuration pages: `${fixture.resources.applicationPath}/tags`. */
        applicationPath: '/project/project/environment/visual-fixture-production/application/visual-fixture-app',
        /** The application with the running deployment (VisualFixtureSeeder::seedDeployments()). */
        deployingApplicationPath: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-deploying',
        postgresPath: '/project/project/environment/visual-fixture-production/database/visual-fixture-postgres',
        servicePath: '/project/project/environment/visual-fixture-production/service/visual-fixture-service',
        /** The other database types of the General section (w4b-db-general): `${fixture.resources.databasePath}/visual-fixture-mysql`. */
        databasePath: '/project/project/environment/visual-fixture-production/database',
    },
    /** Maintenance pages of a server (w4-server-maint): a functional fake remote server. */
    serverMaint: 'visual-fixture-server-maint',
    sources: {
        githubUnregistered: 'visual-fixture-github-unregistered',
        githubUninstalled: 'visual-fixture-github-uninstalled',
        gitlabNew: 'visual-fixture-gitlab-new',
        gitlabConnected: 'visual-fixture-gitlab-connected',
        giteaNew: 'visual-fixture-gitea-new',
        giteaConnected: 'visual-fixture-gitea-connected',
    },
} as const;

/** The deployment pages (w4b-deployments): relative start times and the duration of a running deployment. */
const deploymentMasks = {
    mask: [
        '.deployment-table-row > a[title]:not([class])',
        '.deployment-table-row > a.justify-end > span:first-child',
        '.deployment-table-row:has([aria-label="Deployment in progress"], .table-filter-badge .loading-indicator) > a.tabular-nums',
    ],
    ariaMask: ['\\d+ (?:second|minute|hour|day|week|month|year)s? ago', '\\d+d \\d+h \\d+m \\d+s', 'link "\\d+(?:s|m|h|d|w|mos|yrs?) '],
} satisfies Partial<ParityRoute>;

export const routes: ParityRoute[] = [
    { name: 'storages', path: '/storages' },
    // Destination and storage pages (w4-dest-storage).
    { name: 'destination-show', path: `/destination/${fixture.destinations.coolify}` },
    { name: 'destination-danger', path: `/destination/${fixture.destinations.coolify}/danger` },
    { name: 'destination-resources', path: `/destination/${fixture.destinations.coolify}/resources` },
    { name: 'destination-swarm-show', path: `/destination/${fixture.destinations.swarm}` },
    { name: 'destination-swarm-danger', path: `/destination/${fixture.destinations.swarm}/danger` },
    { name: 'storage-show', path: `/storages/${fixture.storages.aws}` },
    { name: 'storage-unusable-show', path: `/storages/${fixture.storages.unusable}` },
    { name: 'storage-danger', path: `/storages/${fixture.storages.aws}/danger` },
    { name: 'storage-resources', path: `/storages/${fixture.storages.aws}/resources` },
    { name: 'storage-resources-empty', path: `/storages/${fixture.storages.r2}/resources` },
    // Keys & Tokens (w4-security).
    { name: 'security-private-keys', path: '/security/private-key' },
    { name: 'security-api-tokens', path: '/security/api-tokens' },
    { name: 'security-cloud-tokens', path: '/security/cloud-tokens' },
    { name: 'security-cloud-token', path: `/security/cloud-tokens/${fixture.security.cloudToken}` },
    { name: 'security-integration-tokens', path: '/security/integration-tokens' },
    { name: 'security-cloud-init-scripts', path: '/security/cloud-init-scripts' },
    { name: 'security-cloud-init-script', path: `/security/cloud-init-scripts/${fixture.security.cloudInitScript}` },
    { name: 'settings-updates', path: '/settings/updates' },
    { name: 'settings-workers', path: '/settings/workers' },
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
    { name: 'team-members', path: '/team/members' },
    // Relative times of the events.
    { name: 'team-audit-log', path: '/team/audit-log', mask: ['time[datetime]'], ariaMask: ['time: [^\\n]+'] },
    { name: 'team-admin', path: '/team/admin' },
    { name: 'team-danger', path: '/team/danger' },
    { name: 'admin', path: '/admin' },
    // ?view= keeps the remembered list view off the canvas, which would redirect.
    { name: 'projects', path: '/projects?view=grid' },
    { name: 'projects-table', path: '/projects?view=table' },
    // Grid cards draw live Sentinel charts; ?view=table opens the table, which has none.
    { name: 'servers', path: '/servers?view=table', mask: ['[id^="dashboard-server-metrics-"]'] },
    { name: 'servers-grid', path: '/servers?view=grid', mask: ['[id^="dashboard-server-metrics-"]'] },
    // The project of the dev seed ("My first project", uuid "project").
    { name: 'project-show', path: '/project/project?view=grid' },
    // The production environment of the dev project (VisualFixtureSeeder gives it the fixed UUID).
    { name: 'environment-resources', path: '/project/project/environment/visual-fixture-production?view=table' },
    { name: 'environment-resources-grid', path: '/project/project/environment/visual-fixture-production?view=grid' },
    { name: 'project-edit', path: '/project/project/edit' },
    { name: 'environment-edit', path: '/project/project/environment/visual-fixture-production/edit' },
    // "Config as code" of an environment without a coolify.json link (the connect form).
    { name: 'environment-configuration', path: '/project/project/environment/visual-fixture-production/configuration' },
    // The suggested new name has a random suffix on each load.
    { name: 'environment-clone', path: '/project/project/environment/visual-fixture-production/clone', mask: ['input[id^="newName"]'], ariaMask: ['-clone-[a-z0-9]+'] },
    { name: 'server-danger', path: '/server/localhost/danger' },
    { name: 'server-ca-certificate', path: '/server/localhost/ca-certificate' },
    { name: 'server-cloud-provider-token', path: '/server/localhost/cloud-provider-token' },
    { name: 'server-private-key', path: '/server/localhost/private-key' },
    { name: 'server-destinations', path: '/server/localhost/destinations' },
    { name: 'server-resources', path: '/server/localhost/resources?view=list' },
    { name: 'server-advanced', path: '/server/localhost/advanced' },
    { name: 'server-show', path: '/server/localhost' },
    // New server (w4-server-create). The server name is random on both stacks.
    { name: 'server-create', path: '/servers/new' },
    { name: 'server-create-manual', path: '/servers/new/manual', mask: ['input[name="name"]'], ariaMask: ['text: [a-z]+(?:-[a-z]+)+-[a-z0-9]{24}'] },
    { name: 'server-create-hetzner', path: '/servers/new/hetzner' },
    { name: 'server-create-vultr', path: '/servers/new/vultr' },
    { name: 'server-create-digital-ocean', path: '/servers/new/digital-ocean' },
    { name: 'server-create-hostinger', path: '/servers/new/hostinger' },
    // The fixture tokens are fake: the provider API answers "invalid token" ("Unable to load ...").
    { name: 'server-create-hetzner-token', path: `/servers/new/hetzner/${fixture.security.cloudToken}` },
    { name: 'server-create-digital-ocean-token', path: '/servers/new/digital-ocean/visual-fixture-cloud-digitalocean' },
    { name: 'server-proxy', path: '/server/localhost/proxy' },
    { name: 'server-log-drains', path: '/server/localhost/log-drains' },
    // Cloudflare Tunnel is not offered for localhost; the fake remote server of w4-server-maint has it.
    { name: 'server-cloudflare-tunnel', path: `/server/${fixture.serverMaint}/cloudflare-tunnel` },
    { name: 'server-proxy-certificates', path: '/server/localhost/proxy/certificates' },
    // The "Dynamic configurations loaded." toast fades out at a different time on each stack.
    { name: 'server-proxy-dynamic', path: '/server/localhost/proxy/dynamic', mask: ['[aria-label="Notifications"]'] },
    // The proxy log lines are live output of the container, read over SSH after the page loads.
    { name: 'server-proxy-logs', path: '/server/localhost/proxy/logs', mask: ['#logsContainer'], ariaMask: ['status:\\n\\s+- status "Loading logs"\\n\\s+- text: Loading logs|text: "\\d{4}-[A-Z][a-z]{2}-\\d\\d [^\\n]*'] },
    { name: 'registries', path: '/registries' },
    { name: 'server-registries', path: '/server/localhost/registries' },
    { name: 'server-swarm', path: '/server/localhost/swarm' },
    { name: 'server-sentinel', path: '/server/localhost/sentinel' },
    // The log stream changes on every read; only the log rows are masked.
    { name: 'server-sentinel-logs', path: '/server/localhost/sentinel/logs', mask: ['#logsContainer'] },
    { name: 'server-transfer', path: '/server/localhost/transfer' },
    { name: 'server-analytics', path: '/server/localhost/analytics' },
    // Live Sentinel charts and their legends (last values) are masked; the dev seed has metrics off.
    { name: 'server-metrics', path: '/server/localhost/metrics', mask: ['#server-cpu', '#server-memory', '#server-network', '#server-load', '#server-disk', '[id^="server-"][id$="-legend"]'] },
    // ?view= keeps the dashboard off the remembered canvas. Server cards draw live Sentinel charts.
    { name: 'dashboard', path: '/?view=table', mask: ['[id^="dashboard-server-metrics-"]', 'div.flex.items-center:has(> span.w-7.shrink-0)', 'time[datetime]'], ariaMask: ['\\d+ (second|minute|hour|day|week|month|year)s? ago'] },
    { name: 'dashboard-grid', path: '/?view=grid', mask: ['[id^="dashboard-server-metrics-"]', 'div.flex.items-center:has(> span.w-7.shrink-0)', 'time[datetime]'], ariaMask: ['\\d+ (second|minute|hour|day|week|month|year)s? ago'] },
    // Fleet analytics and metrics (w4-imagescan). The dev seed has traffic analytics and metrics off: empty states.
    { name: 'analytics', path: '/analytics' },
    { name: 'metrics', path: '/metrics' },
    // The team-wide deployments list. The relative start times are masked.
    { name: 'deployments', path: '/deployments', mask: ['.dashboard-deployment-table-grid > p[title]'] },
    // Image scanning settings and the fleet vulnerabilities (w4-imagescan).
    { name: 'team-image-scanning', path: '/team/image-scanning' },
    { name: 'settings-image-scanning', path: '/settings/image-scanning' },
    { name: 'server-vulnerabilities', path: '/server/localhost/security/vulnerabilities' },
    { name: 'vulnerabilities', path: '/dashboard/vulnerabilities' },
    // The fleet table with the resources that were not scanned (the dev seed scans nothing).
    { name: 'vulnerabilities-all', path: '/dashboard/vulnerabilities?showNotChecked=1' },
    // The Usage tab of the dashboard after its live read, and with a search and a status filter. On mobile the toolbar
    // sits at a fractional y, and the anti-aliasing of a few corner pixels of the search field and the Filter button
    // differs (same layout and computed styles in both stacks).
    { name: 'dashboard-usage', path: '/dashboard/usage', maxDiffPixels: 8 },
    { name: 'dashboard-usage-filtered', path: '/dashboard/usage?search=local&statuses[0]=healthy', maxDiffPixels: 8 },
    // The Security and Backups tabs of the dashboard. The tab counts and "Last success" (a relative time) are live.
    { name: 'dashboard-security', path: '/dashboard/security' },
    { name: 'dashboard-security-filtered', path: '/dashboard/security?categories[0]=team' },
    { name: 'dashboard-backups', path: '/dashboard/backups', mask: ['.data-table-row > span.backups-fleet-tertiary:nth-child(4)'] },
    { name: 'dashboard-backups-filtered', path: '/dashboard/backups?statuses[0]=not_covered&search=postgres', mask: ['.data-table-row > span.backups-fleet-tertiary:nth-child(4)'] },
    { name: 'two-factor-required', path: '/two-factor-required' },
    // The onboarding steps of the Livewire #[Url] query. Generated names are random on each load.
    { name: 'onboarding', path: '/onboarding' },
    { name: 'onboarding-server-type', path: '/onboarding?step=select-server-type' },
    { name: 'onboarding-private-key', path: '/onboarding?step=private-key&selectedServerType=remote' },
    { name: 'onboarding-own-key', path: '/onboarding?step=create-private-key&selectedServerType=remote&privateKeyType=own', mask: ['input[id^="privateKeyName"]'], ariaMask: ['text: [a-z]+(?:-[a-z]+)+-[a-z0-9]{20,}'] },
    { name: 'onboarding-create-server', path: '/onboarding?step=create-server&selectedServerType=remote', mask: ['input[id^="remoteServerName"]'], ariaMask: ['text: [a-z]+(?:-[a-z]+)+-[a-z0-9]{20,}'] },
    { name: 'onboarding-validate', path: '/onboarding?step=validate-server&selectedServerType=localhost&selectedExistingServer=0' },
    { name: 'onboarding-project', path: '/onboarding?step=create-project' },
    { name: 'onboarding-complete', path: '/onboarding?step=create-resource&selectedServerType=localhost&selectedExistingServer=0&selectedProject=1' },
    { name: 'notifications-email', path: '/notifications/email' },
    { name: 'notifications-discord', path: '/notifications/discord' },
    { name: 'notifications-telegram', path: '/notifications/telegram' },
    { name: 'notifications-slack', path: '/notifications/slack' },
    { name: 'notifications-pushover', path: '/notifications/pushover' },
    { name: 'notifications-ntfy', path: '/notifications/ntfy' },
    { name: 'notifications-gotify', path: '/notifications/gotify' },
    { name: 'notifications-webhook', path: '/notifications/webhook' },
    // Canvases (resources/js/canvas): the same Svelte canvas on both stacks, loaded from /canvas/api.
    { name: 'canvas-deploy', path: '/canvas?project=project&environment=visual-fixture-production' },
    { name: 'canvas-tags', path: '/canvas/tags' },
    { name: 'canvas-dashboard', path: '/dashboard/canvas' },
    { name: 'canvas-projects', path: '/projects/canvas' },
    { name: 'canvas-project', path: '/project/project/canvas' },
    { name: 'canvas-environment', path: '/project/project/environment/visual-fixture-production/canvas' },
    { name: 'canvas-servers', path: '/servers/canvas' },
    { name: 'canvas-server', path: '/server/localhost/canvas' },
    { name: 'canvas-shared-team', path: '/shared-variables/team/canvas' },
    { name: 'canvas-shared-project', path: '/shared-variables/project/project/canvas' },
    { name: 'canvas-shared-environment', path: '/shared-variables/environments/project/project/environment/visual-fixture-production/canvas' },
    { name: 'canvas-shared-server', path: '/shared-variables/server/localhost/canvas' },
    // ?view= keeps the tag list off the remembered canvas.
    { name: 'tags', path: '/tags?view=grid' },
    { name: 'tags-table', path: '/tags?view=table' },
    { name: 'tag-show', path: '/tags/visual-fixture-tag' },
    // Resource configuration layout + Tags section (w4-framework). Section agents add `${type}-<section>` routes here.
    { name: 'application-tags', path: `${fixture.resources.applicationPath}/tags` },
    { name: 'application-domains', path: `${fixture.resources.applicationPath}/domains` },
    { name: 'service-domains', path: `${fixture.resources.servicePath}/domains` },
    // Advanced, Swarm, and Source sections (w4b-app-advanced). GPU "checked … ago" is relative.
    { name: 'application-advanced', path: `${fixture.resources.applicationPath}/advanced`, mask: ['#advanced-gpu-section p > span.font-normal'] },
    { name: 'application-advanced-compose', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-compose/advanced' },
    { name: 'application-swarm', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-swarm/swarm' },
    { name: 'application-source', path: `${fixture.resources.applicationPath}/source` },
    { name: 'application-source-deploy-key', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-deploykey/source' },
    { name: 'application-source-https', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-swarm/source' },
    { name: 'database-tags', path: `${fixture.resources.postgresPath}/tags` },
    { name: 'service-tags', path: `${fixture.resources.servicePath}/tags` },
    // Service General section and its compose resources (w4b-service).
    { name: 'service-configuration', path: fixture.resources.servicePath },
    // Server maintenance pages (w4-server-maint). Images read the localhost Docker daemon; the others use the fixture.
    { name: 'server-docker-cleanup', path: '/server/localhost/docker-cleanup' },
    { name: 'server-docker-cleanup-fixture', path: `/server/${fixture.serverMaint}/docker-cleanup` },
    { name: 'server-docker-images', path: '/server/localhost/images' },
    { name: 'server-github-runners', path: `/server/${fixture.serverMaint}/github-runners` },
    { name: 'server-security', path: '/server/localhost/security' },
    { name: 'server-security-fixture', path: `/server/${fixture.serverMaint}/security` },
    { name: 'server-security-patches', path: '/server/localhost/security/patches' },
    { name: 'server-security-patches-fixture', path: `/server/${fixture.serverMaint}/security/patches` },
    // New resource page and its flows (w4-resource-create).
    { name: 'resource-create', path: '/project/project/environment/visual-fixture-production/new' },
    { name: 'resource-create-public', path: `/project/project/environment/visual-fixture-production/new?type=public&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-github', path: `/project/project/environment/visual-fixture-production/new?type=private-gh-app&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-gitlab', path: `/project/project/environment/visual-fixture-production/new?type=private-gitlab-app&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-gitea', path: `/project/project/environment/visual-fixture-production/new?type=private-gitea-app&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-deploy-key', path: `/project/project/environment/visual-fixture-production/new?type=private-deploy-key&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-dockerfile', path: `/project/project/environment/visual-fixture-production/new?type=dockerfile&destination=${fixture.destinations.coolify}`, mask: ['.monaco-editor .cursor'] },
    { name: 'resource-create-compose', path: `/project/project/environment/visual-fixture-production/new?type=docker-compose-empty&destination=${fixture.destinations.coolify}`, mask: ['.monaco-editor .cursor'] },
    { name: 'resource-create-image', path: `/project/project/environment/visual-fixture-production/new?type=docker-image&destination=${fixture.destinations.coolify}` },
    { name: 'resource-create-redis-image', path: `/project/project/environment/visual-fixture-production/new?type=redis&destination=${fixture.destinations.coolify}&server_id=0` },
    { name: 'resource-create-postgres-image', path: `/project/project/environment/visual-fixture-production/new?type=postgresql&destination=${fixture.destinations.coolify}&server_id=0` },
    { name: 'resource-create-pending', path: `/project/project/environment/visual-fixture-production/new?type=mysql&destination=${fixture.destinations.coolify}` },
    // Sources: "github-app" is the GitHub App of the dev seed (registered and installed).
    { name: 'sources', path: '/sources' },
    { name: 'source-github', path: '/source/github/github-app', ariaMask: ['state=[A-Za-z0-9]+'] },
    { name: 'source-github-permissions', path: '/source/github/github-app/permissions', ariaMask: ['state=[A-Za-z0-9]+'] },
    { name: 'source-github-resources', path: '/source/github/github-app/resources', ariaMask: ['state=[A-Za-z0-9]+'] },
    { name: 'source-github-danger', path: '/source/github/github-app/danger', ariaMask: ['state=[A-Za-z0-9]+'] },
    { name: 'source-github-uninstalled', path: `/source/github/${fixture.sources.githubUninstalled}`, ariaMask: ['state=[A-Za-z0-9]+'] },
    { name: 'source-github-unregistered', path: `/source/github/${fixture.sources.githubUnregistered}` },
    { name: 'source-gitlab-new', path: `/source/gitlab/${fixture.sources.gitlabNew}` },
    { name: 'source-gitlab-connected', path: `/source/gitlab/${fixture.sources.gitlabConnected}` },
    { name: 'source-gitea-new', path: `/source/gitea/${fixture.sources.giteaNew}` },
    { name: 'source-gitea-connected', path: `/source/gitea/${fixture.sources.giteaConnected}` },
    // Resource insight sections (w4b-insights).
    { name: 'application-metrics', path: `${fixture.resources.applicationPath}/metrics` },
    { name: 'database-metrics', path: `${fixture.resources.postgresPath}/metrics` },
    { name: 'application-analytics', path: `${fixture.resources.applicationPath}/analytics` },
    { name: 'service-analytics', path: `${fixture.resources.servicePath}/analytics` },
    { name: 'application-vulnerabilities', path: `${fixture.resources.applicationPath}/vulnerabilities` },
    { name: 'database-vulnerabilities', path: `${fixture.resources.postgresPath}/vulnerabilities` },
    { name: 'service-vulnerabilities', path: `${fixture.resources.servicePath}/vulnerabilities` },
    { name: 'application-danger', path: `${fixture.resources.applicationPath}/danger` },
    { name: 'database-danger', path: `${fixture.resources.postgresPath}/danger` },
    { name: 'service-danger', path: `${fixture.resources.servicePath}/danger` },
    { name: 'redis-danger', path: '/project/project/environment/visual-fixture-production/database/visual-fixture-redis/danger' },
    // VisualFixtureSeeder::seedImageScan(): a completed scan with findings and an SBOM.
    { name: 'database-vulnerabilities-scanned', path: '/project/project/environment/visual-fixture-production/database/visual-fixture-postgres-scan/vulnerabilities', mask: ['time[datetime]'], ariaMask: ['\\d+ (second|minute|hour|day|week|month|year)s? ago'] },
    { name: 'database-danger-unreachable', path: '/project/project/environment/visual-fixture-production/database/visual-fixture-postgres-scan/danger' },
    // Files of a resource (w4b-storage): the fixture resources are exited ("Container is not running").
    { name: 'application-files', path: `${fixture.resources.applicationPath}/files` },
    { name: 'database-files', path: `${fixture.resources.postgresPath}/files` },
    { name: 'service-files', path: `${fixture.resources.servicePath}/files` },
    // Persistent storage (w4b-storage): the volume of the fixture application, its file and directory mounts, the
    // postgres volume, and the volume of the service whoami.
    { name: 'application-persistent-storage', path: `${fixture.resources.applicationPath}/persistent-storage` },
    { name: 'database-persistent-storage', path: `${fixture.resources.postgresPath}/persistent-storage` },
    { name: 'service-storages', path: `${fixture.resources.servicePath}/storages` },
    // Scheduled tasks, previews, and rollback (w4b-tasks). Tasks and previews: VisualFixtureSeeder::seedTasksAndPreviews().
    { name: 'application-scheduled-tasks', path: `${fixture.resources.applicationPath}/scheduled-tasks` },
    { name: 'application-scheduled-task-open', path: `${fixture.resources.applicationPath}/scheduled-tasks?task_uuid=visual-fixture-task-report` },
    { name: 'service-scheduled-tasks', path: `${fixture.resources.servicePath}/scheduled-tasks` },
    { name: 'application-preview-deployments', path: `${fixture.resources.applicationPath}/preview-deployments` },
    { name: 'application-rollback', path: `${fixture.resources.applicationPath}/rollback` },
    // Database General section of each type (w4b-db-general): VisualFixtureSeeder::seedDatabases().
    { name: 'database-general-postgresql', path: fixture.resources.postgresPath },
    ...['mysql', 'mariadb', 'mongodb', 'redis', 'keydb', 'dragonfly', 'clickhouse', 'influxdb', 'sqlite'].map((type) => ({
        name: `database-general-${type}`,
        path: `${fixture.resources.databasePath}/visual-fixture-${type}`,
    })),
    // Shared variables pages (w4b-shared-vars): VisualFixtureSeeder::seedSharedVariables(). ?view= keeps the editor pages
    // off the remembered canvas.
    { name: 'shared-variables', path: '/shared-variables', mask: ['.grid > section:nth-of-type(2) a > span:last-child'], ariaMask: ['\\d+(s|m|h|d|w|mo|y) ago'] },
    { name: 'shared-variables-team', path: '/shared-variables/team?view=list' },
    { name: 'shared-variables-projects', path: '/shared-variables/projects' },
    { name: 'shared-variables-project', path: '/shared-variables/project/project?view=list' },
    { name: 'shared-variables-environments', path: '/shared-variables/environments' },
    { name: 'shared-variables-environment', path: `/shared-variables/environments/project/project/environment/${fixture.resources.environment}?view=list` },
    { name: 'shared-variables-servers', path: '/shared-variables/servers' },
    { name: 'shared-variables-server', path: '/shared-variables/server/localhost?view=list' },
    // Shared resource sections (w4b-shared-sections).
    { name: 'application-scaling', path: `${fixture.resources.applicationPath}/scaling` },
    { name: 'database-servers', path: `${fixture.resources.postgresPath}/servers` },
    { name: 'application-webhooks', path: `${fixture.resources.applicationPath}/webhooks` },
    { name: 'database-webhooks', path: `${fixture.resources.postgresPath}/webhooks` },
    { name: 'service-webhooks', path: `${fixture.resources.servicePath}/webhooks` },
    { name: 'application-maintenance', path: `${fixture.resources.applicationPath}/maintenance` },
    { name: 'service-maintenance', path: `${fixture.resources.servicePath}/maintenance` },
    { name: 'application-healthcheck', path: `${fixture.resources.applicationPath}/healthcheck` },
    { name: 'database-healthcheck', path: `${fixture.resources.postgresPath}/healthcheck` },
    { name: 'application-resource-limits', path: `${fixture.resources.applicationPath}/resource-limits` },
    { name: 'database-resource-limits', path: `${fixture.resources.postgresPath}/resource-limits` },
    { name: 'application-resource-operations', path: `${fixture.resources.applicationPath}/resource-operations` },
    { name: 'database-resource-operations', path: `${fixture.resources.postgresPath}/resource-operations` },
    { name: 'service-resource-operations', path: `${fixture.resources.servicePath}/resource-operations` },
    // The General page of an application (w4b-app-general): Dockerfile, Compose, and Docker image build packs.
    // The internal hostname loads after the page (a docker ps on the server).
    { name: 'application-general', path: fixture.resources.applicationPath, mask: ['#internal-access-section input[readonly]'] },
    { name: 'application-general-compose', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-compose' },
    { name: 'application-general-image', path: '/project/project/environment/visual-fixture-production/application/visual-fixture-app-image', mask: ['#internal-access-section input[readonly]'] },
    // The backups page of the fixture postgres (w4b-db-backups): two schedules and two executions; ?schedule= opens
    // the dialog of the local schedule.
    { name: 'database-backups', path: `${fixture.resources.postgresPath}/backups` },
    { name: 'database-backups-schedule', path: `${fixture.resources.postgresPath}/backups?schedule=visual-fixture-postgres-backup` },
    // Storage backups (w4b-volume-backups): one volume schedule on the fixture application and one on the fixture
    // service (VisualFixtureSeeder::seedVolumeBackups()); ?backup_uuid= opens the schedule dialog of the service page.
    { name: 'application-backups', path: `${fixture.resources.applicationPath}/backups` },
    { name: 'application-backup', path: `${fixture.resources.applicationPath}/backups/visual-fixture-app-volume-backup` },
    { name: 'application-backup-executions', path: `${fixture.resources.applicationPath}/backups/visual-fixture-app-volume-backup/executions` },
    { name: 'application-backup-danger', path: `${fixture.resources.applicationPath}/backups/visual-fixture-app-volume-backup/danger` },
    { name: 'service-backups', path: `${fixture.resources.servicePath}/storage-backups` },
    { name: 'service-backups-schedule', path: `${fixture.resources.servicePath}/storage-backups?backup_uuid=visual-fixture-service-volume-backup` },
    // The database rows of the service backups page (w5-service-db-schedules, VisualFixtureSeeder::seedServiceDatabaseBackups()):
    // a service with a PostgreSQL database and one database schedule; ?backup_uuid= opens its dialog (BackupEdit).
    { name: 'service-db-backups', path: '/project/project/environment/visual-fixture-production/service/visual-fixture-service-db/storage-backups' },
    { name: 'service-db-backups-schedule', path: '/project/project/environment/visual-fixture-production/service/visual-fixture-service-db/storage-backups?backup_uuid=visual-fixture-service-db-backup' },
    // Environment variables (w4b-envvars, VisualFixtureSeeder::seedEnvironmentVariables()): production and preview
    // variables of the fixture application, and the Redis credentials of the fixture Redis.
    { name: 'application-environment-variables', path: `${fixture.resources.applicationPath}/environment-variables` },
    { name: 'database-environment-variables', path: `${fixture.resources.postgresPath}/environment-variables` },
    { name: 'database-redis-environment-variables', path: '/project/project/environment/visual-fixture-production/database/visual-fixture-redis/environment-variables' },
    { name: 'service-environment-variables', path: `${fixture.resources.servicePath}/environment-variables` },
    // Deployments of the fixture application (w4b-deployments, VisualFixtureSeeder::seedDeployments()): finished,
    // pull request, and failed; the running one belongs to visual-fixture-app-deploying, so the other pages of the
    // fixture application do not poll a live deployment. Relative start times and the duration follow the clock.
    { name: 'application-deployments', path: `${fixture.resources.applicationPath}/deployment`, ...deploymentMasks },
    { name: 'application-deployment-finished', path: `${fixture.resources.applicationPath}/deployment/visual-fixture-deployment-finished`, ...deploymentMasks },
    { name: 'application-deployment-failed', path: `${fixture.resources.applicationPath}/deployment/visual-fixture-deployment-failed`, ...deploymentMasks },
    { name: 'application-deployments-running', path: `${fixture.resources.deployingApplicationPath}/deployment`, ...deploymentMasks },
    { name: 'application-deployment-running', path: `${fixture.resources.deployingApplicationPath}/deployment/visual-fixture-deployment-running`, ...deploymentMasks },
    // Runtime logs and terminals (w4b-logs-terminal). The fixture resources are exited: no containers, so no terminal.
    // The terminal of localhost is live (xterm output). /terminal has no route here: the docker ps of the fake fixture
    // servers times out after ~45 s, longer than page.goto waits on both stacks.
    { name: 'application-logs', path: `${fixture.resources.applicationPath}/logs` },
    { name: 'database-logs', path: `${fixture.resources.postgresPath}/logs` },
    { name: 'service-logs', path: `${fixture.resources.servicePath}/logs` },
    { name: 'application-terminal', path: `${fixture.resources.applicationPath}/terminal` },
    { name: 'database-terminal', path: `${fixture.resources.postgresPath}/terminal` },
    { name: 'service-terminal', path: `${fixture.resources.servicePath}/terminal` },
    { name: 'service-template', path: `${fixture.resources.servicePath}/template` },
    { name: 'server-terminal', path: '/server/localhost/terminal', mask: ['#terminal-container'] },
    // Auth pages (Fortify views, FortifyServiceProvider::authView()). Reset password renders any token; Fortify
    // checks it only on submit. confirm-password uses the session of the actor.
    { name: 'auth-login', path: '/login', session: 'guest' },
    { name: 'auth-register', path: '/register', session: 'guest' },
    { name: 'auth-forgot-password', path: '/forgot-password', session: 'guest' },
    { name: 'auth-reset-password', path: '/reset-password/visual-fixture-reset-token?email=reset%40example.com', session: 'guest' },
    { name: 'auth-two-factor-challenge', path: '/two-factor-challenge', session: 'twofactor' },
    { name: 'auth-verify-email', path: '/verify', session: 'unverified' },
    { name: 'auth-confirm-password', path: '/user/confirm-password' },
];

/** The routes of this run: UI_PARITY_ROUTE, or every route (without the `session` routes for a non-root actor). */
export function selectedRoutes(actor: string): ParityRoute[] {
    const only = process.env.UI_PARITY_ROUTE;
    if (!only) {
        return actor === 'root' ? routes : routes.filter((route) => !route.session);
    }
    const match = routes.filter((route) => route.name === only);
    if (match.length === 0) {
        throw new Error(`UI_PARITY_ROUTE=${only} is not in e2e/visual/routes.ts (${routes.map((route) => route.name).join(', ')})`);
    }
    return match;
}
