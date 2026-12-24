import type { ParityRoute } from './routes.js';

const environmentPath = '/project/project/environment/visual-fixture-production';
const application = (uuid: string): string => `${environmentPath}/cluster-application/${uuid}`;

/** The fixed UUIDs of database/seeders/ClusterVisualFixtureSeeder.php, which explains them. Change both together. */
export const clusterFixture = {
    clusters: {
        visual: 'visual-fixture-cluster',
        empty: 'visual-fixture-cluster-empty',
        /** Failed network, no online ingress server, HTTPS key rotation, and external image storage. */
        failed: 'visual-fixture-cluster-failed',
    },
    nodes: {
        /** Ready, ingress, and builder. */
        ready: 'visual-fixture-node-ready',
        worker: 'visual-fixture-node-worker',
        offline: 'visual-fixture-node-offline',
        /** Not in a cluster, and its onboarding failed. */
        unassigned: 'visual-fixture-node-unassigned',
    },
    workloads: {
        /** Domains, ports, volumes, files, variables, limits, health check, tags, and tasks. */
        image: 'visualfixturecappimage',
        /** 2 replicas, sticky sessions, and maintenance mode. */
        replicas: 'visualfixturecappreplicas',
        git: 'visualfixturecappgit',
        /** Pull request 42 of the Git application. */
        preview: 'visualfixturecapppreview',
        /** The only application with active builds and deployments. */
        dockerfile: 'visualfixturecappdockerfile',
        exited: 'visualfixturecappexited',
        /** On two servers, one offline, with a local image. */
        move: 'visualfixturecappmove',
        /** On the offline server with a volume. The CPU architecture of its image is unknown. */
        offline: 'visualfixturecappoffline',
        lostImage: 'visualfixturecapplostimage',
        postgres: 'visualfixturecdbpostgres',
        redis: 'visualfixturecdbredis',
        stackWeb: 'visualfixturecstackweb',
        stackWorker: 'visualfixturecstackworker',
        stackDatabase: 'visualfixturecstackdb',
    },
    stack: 'visual-fixture-stack',
    /** From Git, with a failed deploy, a service that mounts the Docker socket, and volumes that no service mounts. */
    gitStack: 'visual-fixture-stack-git',
    /** No services, and it deploys. */
    emptyStack: 'visual-fixture-stack-empty',
    registryCredential: 'visual-fixture-registry-credential',
    /** The database backup schedules of Postgres. The daily one has executions. */
    backups: {
        daily: 'visual-fixture-cdb-backup-daily',
        weekly: 'visual-fixture-cdb-backup-weekly',
    },
    /** The volume backup schedules, each with a failed, a successful, and a running execution. */
    volumeBackups: {
        uploads: 'visual-fixture-cvolume-backup-uploads',
        postgres: 'visual-fixture-cvolume-backup-postgres',
        stackUploads: 'visual-fixture-cvolume-backup-stack-uploads',
    },
    tasks: {
        reports: 'visual-fixture-ctask-reports',
        prune: 'visual-fixture-ctask-prune',
        vacuum: 'visual-fixture-ctask-vacuum',
        digest: 'visual-fixture-ctask-digest',
    },
    deployments: {
        succeeded: 'visual-fixture-operation-image-succeeded',
        failed: 'visual-fixture-operation-image-failed',
        cancelled: 'visual-fixture-operation-image-cancelled',
        timedOut: 'visual-fixture-operation-image-timed-out',
        uncertain: 'visual-fixture-operation-image-uncertain',
        restart: 'visual-fixture-operation-image-restart',
        git: 'visual-fixture-operation-git-succeeded',
        running: 'visual-fixture-operation-dockerfile-running',
        queued: 'visual-fixture-operation-dockerfile-queued',
    },
    builds: {
        succeeded: 'visual-fixture-build-git-succeeded',
        failed: 'visual-fixture-build-git-failed',
        cancelled: 'visual-fixture-build-git-cancelled',
        running: 'visual-fixture-build-dockerfile-running',
        queued: 'visual-fixture-build-dockerfile-queued',
    },
    paths: {
        image: application('visualfixturecappimage'),
        replicas: application('visualfixturecappreplicas'),
        git: application('visualfixturecappgit'),
        preview: application('visualfixturecapppreview'),
        dockerfile: application('visualfixturecappdockerfile'),
        exited: application('visualfixturecappexited'),
        postgres: application('visualfixturecdbpostgres'),
        redis: application('visualfixturecdbredis'),
        stackWeb: application('visualfixturecstackweb'),
        stackDatabase: application('visualfixturecstackdb'),
        move: application('visualfixturecappmove'),
        offline: application('visualfixturecappoffline'),
        lostImage: application('visualfixturecapplostimage'),
        gitAgent: application('visualfixturecgitagent'),
        stack: `${environmentPath}/cluster-stack/visual-fixture-stack`,
        gitStack: `${environmentPath}/cluster-stack/visual-fixture-stack-git`,
        emptyStack: `${environmentPath}/cluster-stack/visual-fixture-stack-empty`,
    },
} as const;

const { clusters, nodes, deployments, builds, backups, volumeBackups, tasks, paths } = clusterFixture;

/** Livewire loads the variables with wire:init after the first paint, which `networkidle` does not always count. */
const loadedVariables = (section: string): Partial<ParityRoute> =>
    section.startsWith('environment-variables') ? { waitFor: 'main:not(:has(span:text-is("Loading environment variables")))' } : {};

/** One route per section: `''` is the first page of the record and gets the name `${prefix}`. */
const sections = (prefix: string, path: string, names: string[]): ParityRoute[] =>
    names.map((section) => (section === '' ? { name: prefix, path } : { name: `${prefix}-${section}`, path: `${path}/${section}`, ...loadedVariables(section) }));

/** One route per open dialog or menu of a page: the state and the selectors to click. */
const states = (page: string, path: string, clicks: Record<string, string[]>): ParityRoute[] =>
    Object.entries(clicks).map(([state, selectors]) => ({ name: `${page}--${state}`, path, clicks: selectors }));

/** The "+" button of a number field. */
const stepUp = (field: string): string => `div.relative:has(> input[name="${field}"]) button[aria-label="Increase"]`;

/** The durations of the active deployments and builds of the Dockerfile application, and of a running backup, count up on the server clock. */
const liveDurations = {
    mask: [
        '.deployment-table-row > a.tabular-nums:text-matches("\\\\d+h \\\\d+m")',
        'span.ml-auto.tabular-nums:text-matches("\\\\d+h \\\\d+m")',
        ':text-matches("Running for \\\\d+")',
    ],
    ariaMask: ['\\d+d \\d+h \\d+m \\d+s'],
} satisfies Partial<ParityRoute>;

/**
 * A terminal of a server that does not exist first shows "connecting…", then always the rejection with a toast. The
 * click waits for the toast, and the pointer on it stops its timer.
 */
const rejectedTerminal = { clicks: ['[aria-label="Notifications"] >> text=Terminal access was rejected'] } satisfies Partial<ParityRoute>;

/** The actions menu of the "visual-image" application on a server page. */
const workloadMenu = '#node-workload-actions-visualfixturecappimage button[aria-label="More actions"]';

/** The sections of every cluster application and database (ClusterApplicationShow). */
const workloadSections = ['', 'ports', 'environment-variables', 'storage', 'healthcheck', 'resource-limits', 'tags', 'deployments', 'webhooks', 'backups', 'scheduled-tasks', 'resource-operations', 'danger'];

/** A deployment history that does not wait for an answer (it is dimmed until then). */
const loadedHistory = '.data-table:not(.opacity-50):has(.deployment-table-row)';

/** The same without the row of a deployment of the "visual-image" application. */
const historyWithout = (deployment: string): string => `${loadedHistory}:not(:has(a[href$="operation-image-${deployment}"]))`;

/** states() for a state that shows only with an answer of the server. */
const settledStates = (page: string, path: string, parts: Record<string, Pick<ParityRoute, 'clicks' | 'fill' | 'settled'>>): ParityRoute[] =>
    Object.entries(parts).map(([state, part]) => ({ name: `${page}--${state}`, path, waitFor: loadedShell, ...part }));

/** Runtime logs load after the page. No fixture Node has a connected Sentinel, so an open viewer shows why it has no logs. */
const openLogs = '.runtime-log-empty:has-text("Logs unavailable")';

/** The fixture always has one running v4 deployment. The Svelte shell shows its counter with the first poll. */
const loadedShell = 'button[aria-label="Active deployments"]';

const withLoadedShell = (routes: ParityRoute[]): ParityRoute[] => routes.map((route) => ({ waitFor: loadedShell, ...route }));

/** Runtime Logs with one open viewer, and Files: their content loads after the page. Metrics loads nothing, so it waits for the shell. */
const lazySections = (prefix: string, path: string): ParityRoute[] => [
    { name: `${prefix}-logs`, path: `${path}/logs`, waitFor: openLogs },
    { name: `${prefix}-metrics`, path: `${path}/metrics`, waitFor: loadedShell },
    { name: `${prefix}-files`, path: `${path}/files`, waitFor: 'text=/^(Could not load files|Container is not running)$/' },
];

/** The Filter menu of a deployment history. */
const deploymentFilter = '.table-filter button:has-text("Filter")';

const buildMode = '[data-env-key="BUILD_MODE"] [data-env-settings-trigger]';

/** The v5 cluster pages. Seed the data first: VisualFixtureSeeder also runs ClusterVisualFixtureSeeder. */
export const clusterRoutes: ParityRoute[] = [
    ...sections('cluster-overview', `/cluster/${clusters.visual}`, ['']),
    ...sections('cluster', `/cluster/${clusters.visual}`, ['resources', 'servers', 'firewall', 'advanced', 'danger']),
    ...sections('cluster-empty', `/cluster/${clusters.empty}`, ['', 'resources', 'servers', 'firewall', 'advanced', 'danger']),
    ...sections('cluster-failed', `/cluster/${clusters.failed}`, ['', 'servers', 'firewall', 'advanced']),
    // The dialogs and menus of the cluster pages.
    ...states('cluster-resources', `/cluster/${clusters.visual}/resources?search=nothing-matches`, { 'no-match': [] }),
    ...states('cluster-servers', `/cluster/${clusters.visual}/servers`, {
        'add-dialog': ['#node-cluster-nodes-section button:has-text("Add server")'],
        'add-menu': ['#node-cluster-nodes-section button:has-text("Add server")', '#nodeUuid-trigger'],
        'row-menu': ['button[aria-label="Server actions"]'],
        'ingress-off': ['button[aria-label="Server actions"]', '[role="menuitem"]:has-text("Turn off ingress")'],
    }),
    ...states('cluster-failed-servers', `/cluster/${clusters.failed}/servers`, { 'row-menu': ['[id="node-cluster-nodes-section"] .min-h-14:last-child button[aria-label="Server actions"]'] }),
    ...states('cluster-firewall', `/cluster/${clusters.visual}/firewall`, {
        zoomed: ['button[aria-label="Zoom in"]', 'button[aria-label="Zoom in"]'],
        reset: ['button:text-is("Reset")'],
        connection: ['line.cursor-pointer'],
        'system-rules': ['button:has-text("System rules")'],
        'add-dialog': ['button:has-text("Add rule")'],
        'source-menu': ['button:has-text("Add rule")', '#firewallSourceUuid-trigger'],
        'destination-menu': ['button:has-text("Add rule")', '#firewallDestinationUuid-trigger'],
        // Livewire hides the port with the answer of the server. The last selector matches only after that.
        icmp: ['button:has-text("Add rule")', '#firewallProtocol-trigger', '[role="option"]:has-text("ICMP")', 'form:has(#firewallProtocol-trigger):not(:has(input[type="number"])) > .justify-end'],
        'remove-dialog': ['button[aria-label="Remove application rule"]'],
    }),
    ...states('cluster-advanced', `/cluster/${clusters.visual}/advanced`, {
        'storage-menu': ['#imageStorage-trigger'],
        'storage-external': ['#imageStorage-trigger', '[role="option"]:has-text("External registry")'],
        'rotate-dialog': ['button:has-text("Rotate key")'],
        'repair-dialog': ['button:has-text("Repair network over SSH")'],
    }),
    ...states('cluster-failed-advanced', `/cluster/${clusters.failed}/advanced`, { 'credential-menu': ['#imageRegistryCredentialUuid-trigger'] }),
    ...states('cluster-danger', `/cluster/${clusters.visual}/danger`, { 'delete-dialog': ['#node-cluster-danger-section .application-settings-section-body button:has-text("Delete cluster")'] }),

    ...sections('node-ready', `/cluster-server/${nodes.ready}`, ['', 'applications', 'containers', 'sentinel', 'metrics', 'danger', 'internal-dns', 'activity', 'logs']),
    { name: 'node-ready-terminal', path: `/cluster-server/${nodes.ready}/terminal`, ...rejectedTerminal },
    ...sections('node-worker', `/cluster-server/${nodes.worker}`, ['', 'applications', 'containers']),
    ...sections('node-offline', `/cluster-server/${nodes.offline}`, ['', 'applications', 'containers', 'sentinel', 'metrics', 'danger', 'internal-dns', 'activity', 'logs', 'terminal']),
    ...sections('node-unassigned', `/cluster-server/${nodes.unassigned}`, ['', 'applications', 'containers', 'sentinel', 'metrics', 'danger', 'internal-dns', 'activity', 'logs', 'terminal']),
    ...states('node-ready-danger', `/cluster-server/${nodes.ready}/danger`, { 'delete-dialog': ['button:text-is("Delete server")'], 'force-dialog': ['button:has-text("Force delete server")'] }),
    // The suggested server name is random.
    { name: 'node-onboarding', path: '/servers/new/cluster-server', mask: ['role=textbox[name=/^Server name/]'], ariaMask: ['[a-z]+(?:-[a-z]+)+-[a-z0-9]{20,}'] },
    { name: 'node-onboarding--advanced', path: '/servers/new/cluster-server', clicks: ['summary'], mask: ['role=textbox[name=/^Server name/]'], ariaMask: ['[a-z]+(?:-[a-z]+)+-[a-z0-9]{20,}'] },
    ...states('node-onboarding-review', '/servers/new/cluster-server?server=visual-fixture-node-failed-2', {
        existing: ['summary'],
        clusters: ['#clusterUuid-trigger'],
        // Livewire shows the name field with the answer of the server. The last selector matches only after that.
        new: ['label:has-text("New cluster")', 'form:has(label:has-text("Cluster name")) summary'],
    }),
    ...states('node-onboarding', '/servers/new/cluster-server?server=visual-fixture-node-failed-1', { running: [] }),
    ...states('node-onboarding-failed', `/servers/new/cluster-server?server=${nodes.unassigned}`, { details: ['summary'] }),
    ...states('node-onboarding-ready', `/servers/new/cluster-server?server=${nodes.ready}`, { done: [] }),
    // The dialogs and menus of the server pages.
    ...states('node-ready-applications', `/cluster-server/${nodes.ready}/applications`, {
        menu: [workloadMenu],
        'stop-dialog': [workloadMenu, '[role="menuitem"]:has-text("Stop")'],
        'restart-dialog': [workloadMenu, '[role="menuitem"]:has-text("Restart")'],
        'move-dialog': [workloadMenu, '[role="menuitem"]:has-text("Move to another server")'],
        'dns-dialog': [workloadMenu, '[role="menuitem"]:has-text("Edit internal DNS name")'],
    }),
    ...states('node-ready-sentinel', `/cluster-server/${nodes.ready}/sentinel`, {
        menu: ['#node-sentinel-actions'],
        'restart-dialog': ['#node-sentinel-actions', '[role="menuitem"]:has-text("Restart Sentinel")'],
        'rotate-dialog': ['button:text-is("Rotate token")'],
        'renew-dialog': ['button:text-is("Renew certificate")'],
    }),
    ...states('node-offline-sentinel', `/cluster-server/${nodes.offline}/sentinel`, { menu: ['#node-sentinel-actions'] }),
    ...states('node-ready-activity', `/cluster-server/${nodes.ready}/activity`, {
        filter: ['#node-activity-section button:has-text("Filter")'],
        filtered: ['#node-activity-section button:has-text("Filter")', '#node-activity-section [role="option"]:has-text("Failed")', '#node-activity-section [role="option"][aria-selected="true"]:has-text("Failed")'],
    }),
    // Deployment Logs, one deployment, and one build. A selector with aria-selected or a row matches only after the answer.
    ...settledStates('capp-image-deployments', `${paths.image}/deployments`, {
        'filter-menu': { clicks: [deploymentFilter] },
        // The Failed rows without the succeeded one, then the same with a server.
        filtered: { clicks: [deploymentFilter, '[role="option"]:has-text("Failed")'], settled: [`${deploymentFilter}:has-text("1")`, historyWithout('succeeded')] },
        'filter-server': { clicks: [deploymentFilter, '[role="option"]:has-text("visual-node-1")'], settled: [`${deploymentFilter}:has-text("1")`, '[role="option"][aria-selected="true"]:has-text("visual-node-1")', loadedHistory] },
        'sort-menu': { clicks: ['.table-sort button'] },
        oldest: { clicks: ['.table-sort button', '[role="option"]:has-text("Oldest first")'], settled: ['.data-table-header + .deployment-table-row:has(a[href$="operation-image-old"])', loadedHistory] },
        'rollback-dialog': { clicks: ['button[aria-label="Roll back to this revision"]'] },
        search: { fill: ['[placeholder="Search deployments"]', '1.4.1'], settled: [historyWithout('succeeded')] },
        'no-match': { fill: ['[placeholder="Search deployments"]', 'nothing-matches'], settled: ['text="No deployments match"'] },
    }),
    ...settledStates('capp-exited-deployments', `${paths.exited}/deployments`, { 'page-2': { clicks: ['button[aria-label="Next page"]'], settled: ['text=/11–13 of 13/', loadedHistory] } }),
    ...states('capp-git-deployment', `${paths.git}/deployments/${deployments.git}`, {
        'build-open': ['.logs-viewer-step-header:has-text("Build")'],
        'deploy-closed': ['.logs-viewer-step-header:has-text("Deploy")'],
        'view-menu': ['button[title="View Options"]'],
        'no-timestamps': ['button[title="View Options"]', '[role="menuitemcheckbox"]:has-text("Timestamps")'],
        'export-menu': ['button[title="Copy or Download Logs"]'],
        fullscreen: ['button[title="Fullscreen"]'],
    }),
    ...settledStates('capp-git-deployment', `${paths.git}/deployments/${deployments.git}`, {
        selected: { clicks: ['.deployment-table-row:nth-last-child(1) .deployment-row-link'], settled: ['.deployment-table-row.data-table-row-active:nth-last-child(1)'] },
    }),
    { name: 'capp-git-deployment--find', path: `${paths.git}/deployments/${deployments.git}`, fill: ['[placeholder="Find in logs"]', 'image'] },
    { name: 'capp-git-deployment--find-no-match', path: `${paths.git}/deployments/${deployments.git}`, fill: ['[placeholder="Find in logs"]', 'nothing-matches'] },
    // Runtime Logs, Metrics, and Terminal.
    ...states('capp-image-logs', `${paths.image}/logs`, {
        closed: [openLogs, '.logs-settings-section .settings-section-toggle'],
        'view-menu': [openLogs, 'button[title="View Options"]'],
        'export-menu': [openLogs, 'button[title="Copy or Download Logs"]'],
        fullscreen: [openLogs, 'button[title="Fullscreen"]'],
    }),
    ...states('capp-replicas-logs', `${paths.replicas}/logs`, { open: ['.logs-settings-section .settings-section-toggle', openLogs] }),
    ...states('cstack-logs', `${paths.stack}/logs`, { open: ['.logs-settings-section .settings-section-toggle', openLogs] }),
    ...states('capp-replicas-metrics', `${paths.replicas}/metrics`, { 'server-menu': ['#placement-trigger'] }),
    ...states('capp-image-terminal', `${paths.image}/terminal`, { 'theme-menu': [...rejectedTerminal.clicks, 'button[aria-label="Choose terminal theme"]'] }),
    ...states('node-ready-logs', `/cluster-server/${nodes.ready}/logs`, { 'level-menu': ['#level-trigger'] }),

    ...sections('capp-image', paths.image, [...workloadSections, 'domains', 'servers', 'maintenance']),
    ...lazySections('capp-image', paths.image),
    { name: 'capp-image-terminal', path: `${paths.image}/terminal`, ...rejectedTerminal },
    { name: 'capp-image-deployment-succeeded', path: `${paths.image}/deployments/${deployments.succeeded}` },
    { name: 'capp-image-deployment-failed', path: `${paths.image}/deployments/${deployments.failed}` },
    { name: 'capp-image-deployment-cancelled', path: `${paths.image}/deployments/${deployments.cancelled}` },
    { name: 'capp-image-deployment-timed-out', path: `${paths.image}/deployments/${deployments.timedOut}` },
    { name: 'capp-image-deployment-uncertain', path: `${paths.image}/deployments/${deployments.uncertain}` },
    { name: 'capp-image-backup-volume', path: `${paths.image}/backups/${volumeBackups.uploads}`, ...liveDurations },
    { name: 'capp-image-scheduled-task', path: `${paths.image}/scheduled-tasks?task_uuid=${tasks.reports}` },
    ...sections('capp-replicas', paths.replicas, ['', 'servers', 'storage', 'ports', 'deployments', 'logs', 'terminal', 'files', 'maintenance']),
    { name: 'capp-replicas-metrics', path: `${paths.replicas}/metrics`, waitFor: loadedShell },
    ...sections('capp-git', paths.git, [...workloadSections, 'domains', 'servers', 'advanced', 'maintenance', 'git-source', 'previews']),
    ...lazySections('capp-git', paths.git),
    { name: 'capp-git-terminal', path: `${paths.git}/terminal`, ...rejectedTerminal },
    { name: 'capp-git-deployment', path: `${paths.git}/deployments/${deployments.git}` },
    { name: 'capp-git-build-succeeded', path: `${paths.git}/builds/${builds.succeeded}` },
    { name: 'capp-git-build-failed', path: `${paths.git}/builds/${builds.failed}` },
    { name: 'capp-git-build-cancelled', path: `${paths.git}/builds/${builds.cancelled}` },
    ...sections('capp-preview', paths.preview, ['', 'domains', 'environment-variables', 'storage', 'git-source', 'deployments', 'danger', 'ports', 'servers', 'healthcheck', 'resource-limits']),
    // Its deployments are active, so `servers` polls.
    // Monaco loads after the page, and shows its scrollbar for a moment after each change of its size (also the one of the
    // full-page screenshot).
    { name: 'capp-dockerfile', path: paths.dockerfile, waitFor: '.monaco-editor .view-line', mask: ['.monaco-editor .cursor', '.monaco-editor .scrollbar.vertical'] },
    ...sections('capp-dockerfile', paths.dockerfile, ['domains', 'environment-variables', 'storage', 'danger', 'servers']),
    { name: 'capp-dockerfile-deployments', path: `${paths.dockerfile}/deployments`, ...liveDurations },
    { name: 'capp-dockerfile-deployment-running', path: `${paths.dockerfile}/deployments/${deployments.running}`, ...liveDurations },
    { name: 'capp-dockerfile-deployment-queued', path: `${paths.dockerfile}/deployments/${deployments.queued}`, ...liveDurations },
    { name: 'capp-dockerfile-build-running', path: `${paths.dockerfile}/builds/${builds.running}`, ...liveDurations },
    { name: 'capp-dockerfile-build-queued', path: `${paths.dockerfile}/builds/${builds.queued}`, ...liveDurations },
    ...sections('capp-exited', paths.exited, ['', 'domains', 'storage', 'deployments', 'logs', 'terminal', 'files', 'maintenance']),
    ...sections('capp-stack-web', paths.stackWeb, ['', 'domains', 'environment-variables', 'storage', 'healthcheck', 'deployments', 'scheduled-tasks', 'danger', 'ports', 'servers', 'resource-limits']),

    ...sections('cdb-postgres', paths.postgres, workloadSections),
    ...lazySections('cdb-postgres', paths.postgres),
    { name: 'cdb-postgres-terminal', path: `${paths.postgres}/terminal`, ...rejectedTerminal },
    { name: 'cdb-postgres-backup-daily', path: `${paths.postgres}/backups/${backups.daily}`, ...liveDurations },
    { name: 'cdb-postgres-backup-weekly', path: `${paths.postgres}/backups/${backups.weekly}` },
    { name: 'cdb-postgres-backup-volume', path: `${paths.postgres}/backups/${volumeBackups.postgres}`, ...liveDurations },
    { name: 'cdb-postgres-scheduled-task', path: `${paths.postgres}/scheduled-tasks?task_uuid=${tasks.vacuum}` },
    ...sections('cdb-redis', paths.redis, ['', 'environment-variables', 'storage', 'backups', 'healthcheck']),
    ...sections('cdb-stack', paths.stackDatabase, ['', 'environment-variables', 'storage', 'backups']),

    ...withLoadedShell(sections('cstack', paths.stack, ['', 'domains', 'environment-variables', 'storages', 'backups', 'logs', 'terminal', 'scheduled-tasks', 'webhooks', 'tags', 'deployments', 'resource-operations', 'danger'])),

    ...withLoadedShell([
        ...sections('cstack-git', paths.gitStack, ['', 'domains', 'storages', 'backups', 'deployments']),
        ...sections('cstack-empty', paths.emptyStack, ['', 'domains', 'storages', 'backups', 'deployments']),
        ...states('cstack', paths.stack, {
            'service-menu': ['button[aria-label="Resource actions"]'],
            'database-menu': ['[aria-label="Open db settings"] button[aria-label="Resource actions"]'],
        }),
        ...settledStates('cstack', paths.stack, { compose: { clicks: ['button:has-text("Edit Compose file")'], settled: ['.compose-editor-container .view-line'] } }),
        ...states('cstack-git', paths.gitStack, {
            compose: ['button:has-text("Show Compose file")'],
            'git-option': ['#isGitShallowCloneEnabled-trigger'],
        }),
        ...states('cstack-domains', `${paths.stack}/domains`, {
            'internal-menu': ['button[aria-label="Actions of web.visual-notes.coolify.internal"]'],
            'public-menu': ['button[aria-label^="Actions of https://"]'],
            'dns-label': ['button[aria-label="Actions of web.visual-notes.coolify.internal"]', 'button[aria-label="Edit the stack DNS label"]'],
        }),
        ...states('cstack-git-storages', `${paths.gitStack}/storages`, {
            'volume-menu': ['button[aria-label="Volume actions"]'],
            'delete-volume': ['button[aria-label="Volume actions"]', 'button[role="menuitem"]:has-text("Delete data")'],
        }),
    ]),

    // The dialogs, menus, and import steps of Backups, Scheduled Tasks, and Resource Operations.
    ...states('cdb-postgres-backups', `${paths.postgres}/backups`, {
        create: ['button:text-is("Add") >> nth=0'],
        'create-s3-menu': ['button:text-is("Add") >> nth=0', '#cluster-database-backup-s3-trigger'],
        import: ['button:has-text("Import backup")'],
        'import-all': ['button:has-text("Import backup")', '[id^="dumpAll"][id$="-trigger"]', '[role="option"]:has-text("all databases")', 'text=Full restore runs as a superuser'],
        'import-file': ['button:has-text("Import backup")', 'button:has-text("Upload a backup"), button:has-text("A file on the server")'],
        'import-s3': ['button:has-text("Import backup")', 'button:has-text("Download a backup")'],
        'import-s3-menu': ['button:has-text("Import backup")', 'button:has-text("Download a backup")', '[id^="s3StorageId"][id$="-trigger"]'],
    }),
    ...states('cdb-postgres-backup-daily', `${paths.postgres}/backups/${backups.daily}`, {
        's3-menu': ['#cluster-database-backup-schedule-s3-trigger'],
        'import-dialog': ['button[aria-label="Import backup"]'],
        'delete-execution': ['button[aria-label="Delete backup"] >> nth=0'],
        'delete-schedule': ['button:has-text("Delete backup schedule")'],
    }).map((route) => ({ ...route, ...liveDurations })),
    ...states('capp-image-backups', `${paths.image}/backups`, { create: ['button:text-is("Add")'], 'filter-menu': ['button:text-is("Filter")'] }),
    ...states('capp-image-backup-volume', `${paths.image}/backups/${volumeBackups.uploads}`, {
        'archive-menu': ['[id^="stopDuringBackup"][id$="-trigger"]'],
        'delete-execution': ['button[aria-label="Delete backup"] >> nth=0'],
        'delete-schedule': ['button:has-text("Delete backup schedule")'],
    }).map((route) => ({ ...route, ...liveDurations })),
    ...states('capp-image-scheduled-tasks', `${paths.image}/scheduled-tasks`, { add: ['button:has-text("Add task")'] }),
    ...states('capp-image-scheduled-task', `${paths.image}/scheduled-tasks?task_uuid=${tasks.reports}`, {
        executions: ['button:text-is("Executions")'],
        output: ['button:text-is("Executions")', '#task-executions-section button.w-full >> nth=0', '#task-executions-section pre'],
        danger: ['button:text-is("Danger Zone")'],
        'delete-dialog': ['button:text-is("Danger Zone")', 'button:has-text("Delete task")'],
    }),
    ...states('cstack-scheduled-tasks', `${paths.stack}/scheduled-tasks`, { add: ['button:has-text("Add task") >> nth=1'], edit: ['[id^="scheduled-tasks-section-"] [role="button"] >> nth=0'] }),
    ...states('capp-image-resource-operations', `${paths.image}/resource-operations`, {
        'project-menu': ['#clone-resource-project-trigger'],
        'environment-menu': ['#clone-resource-environment-trigger'],
        // Livewire disables the environments of a project that has only the current one.
        'move-project': ['#move-resource-project-trigger', '[role="option"]:has-text("(current)")'],
        'move-ready': ['#move-resource-project-trigger', '[role="option"]:not(:has-text("(current)"))', '#move-resource-environment-trigger', '[role="option"]'],
    }),

    // The callouts of the frame, and the states of the move dialog that need an offline source or a local image.
    ...withLoadedShell([
        { name: 'capp-frame-socket', path: `${paths.gitAgent}/danger` },
        { name: 'capp-frame-offline', path: `${paths.offline}/danger` },
        ...([
            ['capp-frame-move--sources', paths.move, []],
            ['capp-frame-move--local-image', paths.move, ['#cluster-application-move-source-trigger', '[role="option"]:has-text("visual-node-2")']],
            // The texts of the selected server come with the answer of the server.
            ['capp-frame-move--recovery', paths.move, ['#cluster-application-move-source-trigger', '[role="option"]:has-text("visual-node-3")'], ['p:text-is("Server visual-node-3 is offline.")', '.listbox-trigger:not(.opacity-70 *)']],
            ['capp-frame-offline--recovery-blocked', paths.offline, []],
            ['capp-frame-lost-image--image-error', paths.lostImage, []],
        ] as [string, string, string[], string[]?][]).map(([name, path, clicks, settled]): ParityRoute => ({
            name, path: `${path}/danger`, settled, clicks: ['button[aria-label="More actions"]', 'button[role="menuitem"]:has-text("Move to another server")', ...clicks],
        })),
    ]),

    // The dialogs and menus of the frame around the sections (ClusterResourceLayout) and of Danger, for each kind of record.
    ...([
        ['capp-frame-image', `${paths.image}/danger`],
        // Its placement does not allow a move, so its menu has no move item.
        ['capp-frame-replicas', `${paths.replicas}/tags`],
        ['capp-frame-git', `${paths.git}/tags`],
        ['capp-frame-preview', `${paths.preview}/danger`],
        ['capp-frame-dockerfile', `${paths.dockerfile}/danger`],
        ['capp-frame-exited', `${paths.exited}/danger`],
        ['capp-frame-stack-web', `${paths.stackWeb}/danger`],
        ['cdb-frame-postgres', `${paths.postgres}/webhooks`],
        ['cdb-frame-stack', `${paths.stackDatabase}/danger`],
        ['cstack-frame', `${paths.stack}/webhooks`],
    ] as const).flatMap(([prefix, path]): ParityRoute[] => {
        const caret = 'button[aria-label="More actions"]';
        const menuItem = (label: string): string => `button[role="menuitem"]:has-text("${label}")`;
        const exited = prefix === 'capp-frame-exited';
        return [
            { name: `${prefix}--actions-menu`, path, clicks: [caret] },
            { name: `${prefix}--links-menu`, path, clicks: ['button[title$="links"]'] },
            ...(exited
                ? [{ name: `${prefix}--remove-container`, path, clicks: [caret, menuItem('Remove container')] }]
                : [
                    { name: `${prefix}--restart`, path, clicks: [caret, menuItem('Restart')] },
                    { name: `${prefix}--stop`, path, clicks: [caret, menuItem('Stop')] },
                ]),
            ...(prefix === 'cstack-frame' || prefix === 'capp-frame-replicas' ? [] : [
                { name: `${prefix}--move`, path, clicks: [caret, menuItem('Move to another server')] },
                { name: `${prefix}--move-target`, path, clicks: [caret, menuItem('Move to another server'), 'button.listbox-trigger:has-text("Select a server")'] },
            ]),
        ];
    }),
    // The dialogs, menus, unsaved input, and validation errors of Scaling, Published Ports, Healthcheck, Resource Limits,
    // Advanced, and Maintenance Mode. No click saves a change: the error route sends input that the server
    // refuses, and its last click waits for the message.
    ...states('capp-git-servers', `${paths.git}/servers`, {
        'replicas-dirty': [stepUp('replicas')],
        'server-dirty': ['label[for^="replicaServer-"]:has-text("No replica")'],
        helper: ['button[aria-label="More information about Replicas"]'],
    }),
    ...states('capp-replicas-servers', `${paths.replicas}/servers`, {
        'sticky-menu': ['#isStickySessionEnabled-trigger'],
        // Disabled hides the cookie fields.
        'sticky-off': ['#isStickySessionEnabled-trigger', '[role="option"]:has-text("Disabled")'],
        'max-age-dirty': [stepUp('stickySessionMaxAge')],
    }),
    ...states('capp-image-ports', `${paths.image}/ports`, {
        'publish-dialog': ['button:has-text("Publish port")'],
        'protocol-menu': ['button:has-text("Publish port")', '#cluster-application-port-protocol-trigger'],
        'publish-dirty': ['button:has-text("Publish port")', stepUp('newPortContainerPort'), stepUp('newPortHostPort')],
        'remove-dialog': ['button[aria-label^="Remove port"]'],
        'outbound-menu': ['#isOutboundEnabled-trigger'],
        helper: ['button[aria-label="More information about Published ports"]'],
    }),
    // An application with 2 replicas cannot publish a port.
    ...states('capp-replicas-ports', `${paths.replicas}/ports`, { 'publish-error': ['button:has-text("Publish port")', stepUp('newPortContainerPort'), 'button:text-is("Publish")', 'text=Set the replicas to 1 first'] }),
    ...states('cdb-postgres-ports', `${paths.postgres}/ports`, { helper: ['button[aria-label="More information about Published ports"]'] }),
    ...states('capp-image-healthcheck', `${paths.image}/healthcheck`, {
        'type-menu': ['#healthCheckType-trigger'],
        command: ['#healthCheckType-trigger', '[role="option"]:has-text("Container command")'],
        'method-menu': ['#healthCheckMethod-trigger'],
        dirty: [stepUp('healthCheckInterval')],
    }),
    ...states('capp-git-healthcheck', `${paths.git}/healthcheck`, { 'enable-dialog': ['button:text-is("Enable")'] }),
    ...states('capp-git-resource-limits', `${paths.git}/resource-limits`, {
        dirty: [stepUp('cpuLimit'), stepUp('memoryReservationMb')],
    }),
    ...states('capp-git-advanced', `${paths.git}/advanced`, {
        'auto-deploy-menu': ['#isAutoDeployEnabled-trigger'],
        'building-menu': ['#isAutoCancelBuildingDeploymentsEnabled-trigger'],
        'clone-depth-menu': ['#isGitShallowCloneEnabled-trigger'],
        helper: ['button[aria-label="More information about Git"]'],
    }),
    ...states('capp-image-maintenance', `${paths.image}/maintenance`, { 'enable-dialog': ['button:has-text("Enable maintenance")'] }),
    ...states('capp-replicas-maintenance', `${paths.replicas}/maintenance`, { 'disable-dialog': ['button:has-text("Disable maintenance")'] }),

    // The dialogs, menus, unsaved input, and errors of the General pages. No click saves a change.
    ...states('capp-image', paths.image, {
        'credential-menu': ['#registryCredentialUuid-trigger'],
        dirty: ['#registryCredentialUuid-trigger', '[role="option"]:has-text("visual")'],
        gpu: ['label[for^="gpuEnabled-"]'],
    }),
    ...states('capp-git', paths.git, {
        'build-menu': ['#buildPack-trigger'],
        static: ['#buildPack-trigger', '[role="option"]:has-text("Static")'],
    }),
    ...states('cdb-postgres', paths.postgres, {
        'ssl-menu': ['#enableSsl-trigger'],
        'mode-menu': ['#sslMode-trigger'],
        'regenerate-dialog': ['button:has-text("Regenerate SSL Certificates")'],
        'regenerate-ca-dialog': ['button:has-text("Regenerate CA Certificate")'],
        'add-script-dialog': ['button:has-text("Add script")'],
        'delete-script-dialog': ['#database-init-scripts-section button:has-text("Delete")'],
        'password-shown': ['#credentials-section button[aria-label="Toggle password visibility"]', '#connection-section button[aria-label="Toggle password visibility"]'],
    }),
    { name: 'capp-image-danger--delete', path: `${paths.image}/danger`, clicks: ['.application-settings-form button:has-text("Delete application")'] },
    { name: 'capp-image-danger--delete-from-coolify', path: `${paths.image}/danger`, clicks: ['.application-settings-form button:has-text("Remove from Coolify only")'] },
    { name: 'cdb-postgres-danger--delete', path: `${paths.postgres}/danger`, clicks: ['.application-settings-form button:has-text("Delete database")'] },
    { name: 'cstack-danger--delete', path: `${paths.stack}/danger`, clicks: ['.application-settings-form button:has-text("Delete stack")'] },

    // The dialogs and menus of Git Source and Environment Variables.
    ...states('capp-git-git-source', `${paths.git}/git-source`, {
        'kind-menu': ['#sourceKind-trigger'],
        'github-app': ['#sourceKind-trigger', '[role="option"]:has-text("GitHub App")'],
        'deploy-key-menu': ['#sourceKind-trigger', '[role="option"]:has-text("Deploy key")', '#privateKeyId-trigger'],
    }),
    ...states('capp-image-environment-variables', `${paths.image}/environment-variables`, {
        'order-menu': ['#is_env_sorting_enabled-trigger'],
        filter: ['.table-toolbar button:has-text("Filter")'],
        add: ['button:text-is("Add")'],
        // Livewire sometimes shows a second, empty Caution in the dialog of APP_ENV, so the dialog of BUILD_MODE opens here.
        edit: [buildMode],
        locked: ['.env-table-item:has(svg path[d^="M5 13a2"]) [data-env-settings-trigger]'],
        delete: [buildMode, '[data-environment-variable-delete-action] button'],
        lock: [buildMode, '[data-environment-variable-update-actions] button:has-text("Lock")'],
        // No state for Delivery = "File in /run/secrets": after this choice, Livewire never enables "Update variable".
        selection: ['.env-table-item input[type="checkbox"]'],
        'mass-update': ['.env-table-item input[type="checkbox"]', '.table-availability button'],
        developer: ['button:text-is("Developer view")', 'button:text-is("Normal view") >> xpath=ancestor::header'],
    }).map((route) => ({ ...route, ...loadedVariables('environment-variables') })),
    ...states('capp-git-environment-variables', `${paths.git}/environment-variables`, {
        add: ['button:text-is("Add")'],
        filter: ['.table-toolbar button:has-text("Filter")'],
        developer: ['button:text-is("Developer view")', 'button:text-is("Normal view") >> xpath=ancestor::header'],
    }).map((route) => ({ ...route, ...loadedVariables('environment-variables') })),
    ...states('cstack-environment-variables', `${paths.stack}/environment-variables`, {
        add: ['button:text-is("Add")'],
        edit: ['[data-env-settings-trigger]'],
        developer: ['button:text-is("Developer view")', 'button:text-is("Normal view") >> xpath=ancestor::header'],
    }).map((route) => ({ ...route, ...loadedVariables('environment-variables') })),
    // The dialogs and menus of Persistent Storage.
    ...states('capp-image-storage', `${paths.image}/storage`, {
        'add-menu': ['button:has-text("Add mount")'],
        'add-volume': ['button:has-text("Add mount")', '[role="menuitem"]:has-text("Volume mount")'],
        'add-file': ['button:has-text("Add mount")', '[role="menuitem"]:has-text("File mount")'],
        files: ['button:has-text("Files (")'],
        'file-menu': ['button:has-text("Files (")', 'button[aria-label="File mount actions"]'],
        'file-edit': ['button:has-text("Files (")', 'button[aria-label="File mount actions"]', '[role="menuitem"]:text-is("Edit")'],
        'file-remove': ['button:has-text("Files (")', 'button[aria-label="File mount actions"]', '[role="menuitem"]:text-is("Remove")'],
        'volume-menu': ['button[aria-label="Storage actions"]'],
        'volume-remove': ['button[aria-label="Storage actions"]', '[role="menuitem"]:text-is("Remove")'],
        'copy-menu': ['button[aria-label="Retained copy actions"]'],
        'copy-delete': ['button[aria-label="Retained copy actions"]', '[role="menuitem"]:text-is("Delete now")'],
    }),
    ...states('capp-stack-web-storage', `${paths.stackWeb}/storage`, {
        'add-volume': ['button:has-text("Add mount")', '[role="menuitem"]:has-text("Volume mount")'],
        'add-file': ['button:has-text("Add mount")', '[role="menuitem"]:has-text("File mount")'],
        'volume-remove': ['button[aria-label="Storage actions"]', '[role="menuitem"]:text-is("Remove")'],
    }),
    // The dialogs and menus of Domains.
    ...states('capp-image-domains', `${paths.image}/domains`, {
        'dns-menu': ['button:text-is("DNS")'],
        'manual-records': ['button:text-is("DNS")', '[role="menuitem"]:has-text("Manual records")'],
        add: ['button:text-is("Add domain")'],
        'internal-menu': ['button[aria-label="Internal DNS name actions"]'],
        'internal-name': ['button[aria-label="Internal DNS name actions"]', '[role="menuitem"]:text-is("Edit")'],
        'domain-menu': ['button[aria-label="Domain actions"]'],
        // The server opens this dialog in Livewire: the last click waits for it.
        edit: ['button[aria-label="Domain actions"]', '[role="menuitem"]:text-is("Edit")', 'h3:text-is("Domain settings")'],
        'edit-indexing-menu': ['button[aria-label="Domain actions"]', '[role="menuitem"]:text-is("Edit")', '#cluster-application-domain-indexing-trigger'],
        remove: ['button[aria-label="Domain actions"]', '[role="menuitem"]:text-is("Delete")'],
        'no-basic-auth': ['#basicAuthEnabled-trigger', '[role="option"]:has-text("None")'],
        addresses: ['#cluster-application-dns-records button[aria-label="Show addresses"]'],
    }),
    ...states('capp-stack-web-domains', `${paths.stackWeb}/domains`, {
        // Not on the image application: its menu is below the viewport, so the full-page screenshot moves the panel.
        'redirect-menu': ['#permanentRedirect-trigger'],
        'internal-name': ['button[aria-label="Internal DNS name actions"]', '[role="menuitem"]:text-is("Edit")'],
    }),
    // The dialogs and menus of Previews. "Load pull requests" has no state: it sends a request to the Git provider.
    ...states('capp-git-previews', `${paths.git}/previews`, {
        'links-menu': ['#preview-deployments-section button:has-text("Links")'],
        'logs-menu': ['#preview-deployments-section button:has-text("Logs")'],
        'actions-menu': ['#preview-deployments-section button:has-text("Actions")'],
        stop: ['#preview-deployments-section button:has-text("Actions")', '[role="menuitem"]:text-is("Stop")'],
        delete: ['#preview-deployments-section button:has-text("Actions")', '[role="menuitem"]:text-is("Delete")'],
    }),
    { name: 'registry-credentials', path: '/security/registry-credentials' },
    { name: 'cluster-trust', path: '/settings/cluster-trust' },
];
