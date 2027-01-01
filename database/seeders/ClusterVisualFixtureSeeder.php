<?php

namespace Database\Seeders;

use App\Jobs\RefreshNodeContainersJob;
use App\Jobs\RefreshNodeInformationJob;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeBuildLogLine;
use App\Models\NodeCluster;
use App\Models\NodeContainer;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeStack;
use App\Models\NodeStackDeployment;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeVolumeMount;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadEvent;
use App\Models\NodeWorkloadRevision;
use App\Models\RegistryCredential;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\SslCertificate;
use App\Models\Tag;
use Illuminate\Bus\UniqueLock;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Seeder;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Yaml\Yaml;

/**
 * Fixed v5 cluster data for the parity screenshots in e2e/visual/ (scripts/ui-parity). VisualFixtureSeeder runs it.
 * To reset only these records:
 *   docker exec -u www-data <coolify container> php artisan db:seed --class=ClusterVisualFixtureSeeder
 *
 * It deletes the fixture records and creates them again with the same UUIDs and IDs, in one transaction, so a save
 * on a fixture page is reset too. It writes without model events, dispatches no jobs, and uses no SSH.
 * The UUIDs are mirrored in e2e/visual/cluster-routes.ts (`clusterFixture`). Change both together.
 *
 * UUIDs (team 0, project `project`, environment `visual-fixture-production`):
 *   clusters       visual-fixture-cluster, visual-fixture-cluster-empty, visual-fixture-cluster-failed (failed network,
 *                  no online ingress server, HTTPS key rotation, external image storage)
 *   Nodes          visual-fixture-node-ready (ingress, builder), visual-fixture-node-worker (ready),
 *                  visual-fixture-node-offline, visual-fixture-node-unassigned (no cluster, not ready),
 *                  visual-fixture-node-failed-1 and -2 (offline ingress servers of the failed cluster)
 *                  Add cluster server page: ready is ready, failed-1 installs, failed-2 waits for its cluster, unassigned failed
 *   applications   visualfixturecappimage, visualfixturecappreplicas (2 replicas), visualfixturecappgit,
 *                  visualfixturecapppreview (pull request 42 of the Git application), visualfixturecappdockerfile
 *                  (active builds and deployments), visualfixturecappexited, visualfixturecappmove (on two servers, one
 *                  offline, with a local image), visualfixturecapplostimage (a local image that is only on the offline
 *                  server), visualfixturecappoffline (on the offline server with a volume, and the
 *                  CPU architecture of its image is unknown)
 *   databases      visualfixturecdbpostgres (SSL, backups), visualfixturecdbredis
 *   stack          visual-fixture-stack with the services visualfixturecstackweb, visualfixturecstackworker,
 *                  visualfixturecstackdb
 *                  visual-fixture-stack-git (from Git, its last deploy failed, volumes that no service mounts) with the
 *                  services visualfixturecgitagent (mounts the Docker socket), visualfixturecgitapi (builds, not deployed)
 *                  visual-fixture-stack-empty (no services, deploying)
 *   credential     visual-fixture-registry-credential, visual-fixture-registry-credential-unused
 * The deployments, builds, backups, and tasks are in `clusterFixture`.
 *
 * A workload UUID has no `-`: NodeWorkload::parseSetId() and NodeContainer::instance() split names at it. An
 * application has either volumes and published ports or more replicas (NodeWorkload::replicasBlockedReason()), so the
 * replicas have their own application.
 *
 * Why the jobs of app/Console/Kernel.php do not change these rows:
 * - The two ready Nodes have a Flux heartbeat in 2099 in the cache, so they stay "Ready". The unique locks of their two
 *   refresh jobs are held without expiry, so RefreshConnectedNodesJob cannot queue them. Their capability list has no
 *   periodic command (EXCLUDED_CAPABILITIES), so drift inspections and image cleanups skip them. Their Sentinel
 *   version is higher than any release, so AutoUpgradeSentinelJob skips them.
 * - The offline Node and the degraded cluster already have their notification timestamp, so nothing is sent.
 *   The unassigned Node and the Nodes of the failed cluster are not usable, which excludes them from every Node job.
 * - Operations, builds, and events are in 2099: CleanupOperations deletes finished operations older than 30 days, and
 *   the recovery jobs fail active rows that were not updated for some minutes.
 * - The queued build waits for another build (`is_waiting`), previews have no Git source to poll, the retained volume
 *   copy expires in 2099, and enabled schedules run only on 29 February.
 * - The Nodes have IDs after every real Node, so DevelopmentIngressTarget keeps the first real ingress Node.
 *
 * An action on these records changes them for every parity run on this instance until the next seed. Its job fails,
 * because the Nodes do not exist (192.0.2.0/24 is reserved for documentation).
 *
 * Seed again after the cache was cleared (the Nodes become unreachable), after a restart of the Coolify container
 * (Init fails running executions), and after 03:17 UTC: `cleanup:stucked-resources` deletes every scheduled task and
 * database backup schedule of a cluster workload.
 */
class ClusterVisualFixtureSeeder extends Seeder
{
    private const TEAM_ID = 0;

    private const USER_ID = 0;

    private const CREATED_AT = '2026-01-02 09:30:00';

    private const UPDATED_AT = '2026-01-03 14:45:00';

    /** The start of the runtime history: far in the future, see the class docblock. */
    private const HISTORY = '2099-01-02 10:00:00';

    private const NEVER = '2099-12-31 00:00:00';

    /** Runs only on 29 February. */
    private const LEAP_DAY = '0 0 29 2 *';

    private const FAKE_SECRET = 'visual-fixture-fake-secret-not-a-real-credential';

    /** A host that never resolves, so no page and no job reaches a registry, a Git host, or a DNS zone. */
    private const HOST = 'visual-fixture.invalid';

    private const REGISTRY = 'registry.'.self::HOST;

    private const COMMIT = '4c57d5980fc9268546530080cce45aaf4a7471d2';

    private const PREVIOUS_COMMIT = '9f1e2d3c4b5a69788796a5b4c3d2e1f001234567';

    private const DIGEST = 'sha256:1655e2505a7937071057c61440d984eeb01d7d3b3fc4fffe0940cece4a3707db';

    private const SENTINEL_VERSION = '99.0.0';

    /** What Sentinel reports. Without the commands that Coolify sends periodically (EXCLUDED_CAPABILITIES). */
    private const CAPABILITIES = [
        'system.ping.v1', 'workload.deploy.v1', 'workload.resources.v1', 'workload.lifecycle.v1', 'workload.healthcheck.v1',
        'workload.secrets.v1', 'workload.secrets.owner.v1', 'workload.rolling_deploy.v1', 'workload.instances.v1', 'logs.read.v1',
        'container.logs.v1', 'trust.bundle.update.v1', 'workload.reconcile.v1', 'network.cluster.leave.v1',
        'network.wireguard.key.ensure.v1', 'network.wireguard.reconcile.v1', 'network.firewall.reconcile.v1',
        'discovery.corrosion.reconcile.v1', 'ingress.reconcile.v1', 'ingress.tls.v1', 'ingress.tls_rotation.v1', 'ingress.routes.v2',
        'ingress.route_options.v1', 'ingress.sticky_sessions.v1', 'ingress.maintenance.v1', 'ingress.certificate.import.v1',
        'ingress.trusted_forwards.v1', 'network.firewall.published_ports.v1', 'network.firewall.ingress_process.v1',
        'network.firewall.outbound.v1', 'network.published_ports.local.v1', 'image.build.v1', 'image.build.private_git.v1',
        'image.load.v1', 'image.serve.v1', 'image.fetch.v1', 'image.build.external_push.v1', 'image.build.external_image.v1',
        'image.build.variables.v1', 'image.build.inline_dockerfile.v1', 'image.build.target.v1', 'image.build.static.v1',
        'image.build.untrusted_source.v1', 'image.build.concurrent.v1', 'image.build.git_options.v1',
        'image.build.git_https_username.v1', 'workload.registry_auth.v1', 'builder.reconcile.v1', 'volume.mounts.v1',
        'volume.delete.v1', 'volume.serve.v1', 'volume.receive.v1', 'volume.transfer.v1', 'volume.verify.v1',
        'workload.stop_timeout.v1', 'volume.backup.v1', 'volume.import.v1', 'database.dump.v1', 'database.restore.v1',
        'database.import.v1', 'workload.dns_search.v1', 'workload.files.v1', 'network.firewall.stack_rules.v1',
        'discovery.names.underscore.v1', 'workload.healthcheck.exec.v1', 'workload.container_socket.v1', 'workload.user.v1',
        'workload.runtime_options.v1', 'workload.runtime_options.v2', 'workload.gpu.v1', 'workload.exec.v1', 'workload.terminal.v1',
    ];

    /** Never add these to CAPABILITIES: scheduled jobs send them to each connected Node that reports them. */
    private const EXCLUDED_CAPABILITIES = [
        'container.list.v1', 'system.info.v1', 'image.prune.v1', 'network.wireguard.inspect.v1', 'network.firewall.inspect.v1',
        'discovery.corrosion.inspect.v1',
    ];

    /** Real Nodes get IDs from the sequence, so they stay before these in every list by ID. */
    private const NODE_IDS = [
        'visual-fixture-node-ready' => 2_000_000_001,
        'visual-fixture-node-worker' => 2_000_000_002,
        'visual-fixture-node-offline' => 2_000_000_003,
        'visual-fixture-node-unassigned' => 2_000_000_004,
        'visual-fixture-node-failed-1' => 2_000_000_005,
        'visual-fixture-node-failed-2' => 2_000_000_006,
    ];

    private const COMPOSE = <<<'YAML'
    services:
      web:
        image: 'registry.visual-fixture.invalid/visual/notes-web:3.1.0'
        environment:
          - SERVICE_URL_WEB_3000
          - 'DATABASE_URL=postgres://$SERVICE_USER_DB:$SERVICE_PASSWORD_DB@db:5432/notes'
        volumes:
          - 'uploads:/app/uploads'
        depends_on:
          db:
            condition: service_healthy
      worker:
        image: 'registry.visual-fixture.invalid/visual/notes-worker:3.1.0'
        volumes:
          - 'uploads:/app/uploads:ro'
        depends_on:
          - db
      db:
        image: 'registry.visual-fixture.invalid/postgres:17-alpine'
        environment:
          - POSTGRES_USER=$SERVICE_USER_DB
          - POSTGRES_PASSWORD=$SERVICE_PASSWORD_DB
          - POSTGRES_DB=notes
        volumes:
          - 'notes-data:/var/lib/postgresql/data'
    volumes:
      uploads: null
      notes-data: null

    YAML;

    /** @var array<class-string<Model>, array<string, int>> The IDs before the reset, by UUID. */
    private array $previousIds = [];

    private Environment $environment;

    private NodeCluster $cluster;

    /** @var array<string, Node> By the last part of the UUID. */
    private array $nodes = [];

    /** @var array<string, NodeWorkload> By the UUID without `visualfixture`. */
    private array $workloads = [];

    public function run(): void
    {
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->first();
        if ($environment === null) {
            $this->command?->warn('Seed VisualFixtureSeeder first: the environment visual-fixture-production is missing.');

            return;
        }
        $this->environment = $environment;

        DB::transaction(function (): void {
            $this->deleteFixture();
            $this->seedRegistryCredentials();
            $this->seedClusters();
            $this->seedNodes();
            $this->seedImageApplication();
            $this->seedReplicaApplication();
            $this->seedGitApplication();
            $this->seedDockerfileApplication();
            $this->seedExitedApplication();
            $this->seedMoveApplications();
            $this->seedDatabases();
            $this->seedStack();
            $this->seedGitStack();
            $this->seedEmptyStack();
            $this->seedFirewallRules();
            $this->seedNodeOperations();
            $this->seedNodeInventory();
            // The reset clears this link of VisualFixtureSeeder::seedIngressAndMoveVariants().
            ClusterMove::query()->where('uuid', 'visual-fixture-move-completed')->toBase()->update(['node_workload_id' => $this->workloads['cappimage']->id]);
        });
        $this->seedCache();
        // The same decision as SyncNodeReachability::moveTlsIssuer(), so it never queues a network revision. It reads the cache.
        $this->cluster->refresh();
        $this->saveQuietly($this->cluster, [
            'ingress_tls_issuer_node_id' => $this->cluster->supportsIngressTls() ? $this->cluster->tlsIssuerNode()?->id : null,
        ]);
    }

    /**
     * Deletes the fixture and everything that was created on its Nodes, without model events, and keeps the IDs.
     */
    private function deleteFixture(): void
    {
        $clusterIds = NodeCluster::query()->where('uuid', 'like', 'visual-fixture-%')->pluck('id');
        $nodeIds = array_values(self::NODE_IDS);
        $stackIds = NodeStack::query()->withoutGlobalScopes()->whereIn('node_cluster_id', $clusterIds)->pluck('id');
        $workloads = NodeWorkload::query()->withoutGlobalScopes()->where(fn ($query) => $query
            ->where('uuid', 'like', 'visualfixture%')
            ->orWhereIn('node_stack_id', $stackIds)
            ->orWhereHas('nodes', fn ($nodes) => $nodes->whereIn('nodes.id', $nodeIds)));
        $workloadIds = $workloads->pluck('id');
        $volumeIds = NodeVolume::query()->whereIn('node_workload_id', $workloadIds)->orWhereIn('node_stack_id', $stackIds)->pluck('id');
        $databaseBackups = ScheduledDatabaseBackup::query()->where('database_type', NodeWorkload::class)->whereIn('database_id', $workloadIds);
        $volumeBackups = ScheduledVolumeBackup::query()->where('backupable_type', NodeVolume::class)->whereIn('backupable_id', $volumeIds);
        $variables = EnvironmentVariable::query()->where('resourceable_type', NodeWorkload::class)->whereIn('resourceable_id', $workloadIds);

        foreach ([
            [NodeCluster::class, 'uuid'], [RegistryCredential::class, 'uuid'], [NodeWorkload::class, 'uuid'], [NodeWorkloadRevision::class, 'uuid'],
            [NodeOperation::class, 'uuid'], [NodeBuild::class, 'uuid'], [NodeContainer::class, 'uuid'], [NodeVolume::class, 'uuid'],
            [NodeVolumeCopy::class, 'uuid'], [NodePublishedPort::class, 'uuid'], [NodeFirewallRule::class, 'uuid'], [NodeStack::class, 'uuid'],
            [NodeStackDeployment::class, 'uuid'], [EnvironmentVariable::class, 'uuid'], [ScheduledTask::class, 'uuid'],
            [ScheduledTaskExecution::class, 'uuid'], [ScheduledDatabaseBackup::class, 'uuid'], [ScheduledDatabaseBackupExecution::class, 'uuid'],
            [ScheduledVolumeBackup::class, 'uuid'], [ScheduledVolumeBackupExecution::class, 'uuid'],
        ] as [$model, $column]) {
            $this->previousIds[$model] = $model::query()->withoutGlobalScopes()
                ->where(fn ($query) => $query->where($column, 'like', 'visual-fixture-%')->orWhere($column, 'like', 'visualfixture%'))
                ->pluck('id', $column)->all();
        }

        ScheduledDatabaseBackupExecution::query()->whereIn('scheduled_database_backup_id', $databaseBackups->clone()->select('id'))->delete();
        $databaseBackups->get()->each(fn (ScheduledDatabaseBackup $backup) => $backup->s3Storages()->detach());
        $databaseBackups->toBase()->delete();
        ScheduledVolumeBackupExecution::query()->whereIn('scheduled_volume_backup_id', $volumeBackups->clone()->select('id'))->delete();
        $volumeBackups->toBase()->delete();
        $variables->toBase()->delete();
        ScheduledTaskExecution::query()->whereIn('scheduled_task_id', ScheduledTask::query()->whereIn('node_workload_id', $workloadIds)->select('id'))->toBase()->delete();
        SslCertificate::query()->whereIn('node_cluster_id', $clusterIds)->toBase()->delete();
        foreach ([NodeWorkload::class => $workloadIds, NodeStack::class => $stackIds] as $type => $ids) {
            DB::table('taggables')->where('taggable_type', $type)->whereIn('taggable_id', $ids)->delete();
        }
        // Previews reference their parent, and the foreign keys delete the rest.
        NodeWorkload::query()->withoutGlobalScopes()->whereIn('preview_of_id', $workloadIds)->toBase()->delete();
        NodeWorkload::query()->withoutGlobalScopes()->whereKey($workloadIds)->toBase()->delete();
        Node::query()->whereKey($nodeIds)->toBase()->delete();
        NodeCluster::query()->whereKey($clusterIds)->toBase()->delete();
        RegistryCredential::query()->where('uuid', 'like', 'visual-fixture-%')->toBase()->delete();
    }

    private function seedRegistryCredentials(): void
    {
        foreach (['visual-fixture-registry-credential' => 'Visual Registry', 'visual-fixture-registry-credential-unused' => 'Visual Unused Registry'] as $uuid => $name) {
            $this->create(RegistryCredential::class, $uuid, [
                'team_id' => self::TEAM_ID,
                'name' => $name,
                'registry' => self::REGISTRY,
                'username' => 'visual-fixture',
                'password' => self::FAKE_SECRET,
            ]);
        }
    }

    private function seedClusters(): void
    {
        $this->cluster = $this->create(NodeCluster::class, 'visual-fixture-cluster', [
            'team_id' => self::TEAM_ID,
            'created_by_user_id' => self::USER_ID,
            'name' => 'Visual Cluster',
            'description' => 'Cluster of the visual fixture',
            'cidr' => '10.241.0.0/24',
            'wireguard_interface' => 'coolify0',
            'wireguard_port' => 51820,
            'desired_revision' => 12,
            // The status that NodeCluster::deriveNetworkStatus() gives for these Nodes.
            'network_status' => 'degraded',
            'network_unhealthy_notified_at' => self::UPDATED_AT,
            'last_reconciled_at' => self::UPDATED_AT,
            'image_storage' => 'local',
            'ingress_tls_key' => base64_encode(str_repeat('v', 32)),
        ]);
        $this->create(NodeCluster::class, 'visual-fixture-cluster-empty', [
            'team_id' => self::TEAM_ID,
            'created_by_user_id' => self::USER_ID,
            'name' => 'Visual Empty Cluster',
            'description' => null,
            'cidr' => '10.242.0.0/24',
            'wireguard_interface' => 'coolify0',
            'wireguard_port' => 51820,
            'desired_revision' => 1,
            'network_status' => 'pending',
        ]);
        $this->create(NodeCluster::class, 'visual-fixture-cluster-failed', [
            'team_id' => self::TEAM_ID,
            'created_by_user_id' => self::USER_ID,
            'name' => 'Visual Failed Cluster',
            'description' => 'Cluster without an online ingress server',
            'cidr' => '10.243.0.0/24',
            'wireguard_interface' => 'coolify0',
            'wireguard_port' => 51820,
            'desired_revision' => 4,
            'network_status' => 'failed',
            'network_unhealthy_notified_at' => self::UPDATED_AT,
            'last_reconciled_at' => null,
            'image_storage' => 'external',
            'image_repository' => self::REGISTRY.'/visual/builds',
            'image_registry_credential_id' => RegistryCredential::query()->where('uuid', 'visual-fixture-registry-credential')->value('id'),
            'ingress_tls_key' => base64_encode(str_repeat('w', 32)),
            'ingress_tls_previous_key' => base64_encode(str_repeat('v', 32)),
        ]);
        // Before the applications: the settings of each application contain it.
        $this->createCertificate(null, 'Visual Cluster CA', []);
    }

    private function seedNodes(): void
    {
        $common = [
            'team_id' => self::TEAM_ID,
            'private_key_id' => Server::query()->whereKey(0)->value('private_key_id'),
            'role' => 'worker',
            'port' => 22,
            'user' => 'root',
            'sentinel_token' => self::FAKE_SECRET,
            'sentinel_url' => 'https://coolify.'.self::HOST,
            'sentinel_capabilities' => self::CAPABILITIES,
            'sentinel_version' => self::SENTINEL_VERSION,
            'is_reachable' => true,
            'is_usable' => true,
            'corrosion_status' => 'converged',
            'corrosion_version' => 'v1.0.0',
            'network_status' => 'converged',
            'network_applied_revision' => 12,
            'flux_trust_bundle_version' => 1,
            'flux_trust_bundle_acknowledged_at' => self::UPDATED_AT,
        ];
        // The metrics pages read Sentinel over SSH, so metrics are off.
        $settings = ['connection_timeout' => 10, 'server_timezone' => 'UTC', 'wildcard_domain' => null, 'is_metrics_enabled' => false];

        $this->createNode('ready', [...$common,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'visual-node-1',
            'description' => 'Ingress and builder of the visual fixture',
            'ip' => '192.0.2.101',
            'wireguard_ip' => '10.241.0.2',
            'workload_cidr' => '198.18.0.0/24',
            'wireguard_public_key' => base64_encode(str_repeat('1', 32)),
            'wireguard_last_handshake_at' => self::UPDATED_AT,
            'is_ingress' => true,
            'is_builder' => true,
            'is_gpu_enabled' => true,
            'concurrent_builds' => 2,
            'build_memory_limit_bytes' => 4 * 1024 ** 3,
            'build_cpu_limit_millis' => 2000,
            'build_cache_bytes' => 20 * 1024 ** 3,
            'settings' => [...$settings, 'wildcard_domain' => 'https://apps.'.self::HOST],
            'metadata' => [...$this->nodeMetadata('visual-node-1', 8, 16), 'onboarding' => ['status' => 'ready', 'step' => 'ready'],
                'builder_enabled' => true, 'builder_running' => true, 'builder_replace_pending' => false, 'builder_memory_limit_bytes' => 4 * 1024 ** 3,
                'ingress_enabled' => true, 'ingress_active' => true, 'ingress_tls_enabled' => true, 'ingress_route_count' => 5, 'ingress_caddy_version' => 'v2.11.7',
                'gpu_cdi_devices' => ['nvidia.com/gpu=0', 'nvidia.com/gpu=all'], 'gpu_cdi_check' => 'Found 1 NVIDIA GPU device (2 CDI names) in /etc/cdi/nvidia.yaml.',
                'ingress_certificates_at' => Carbon::parse(self::UPDATED_AT)->timestamp,
                'ingress_certificates' => [
                    ['host' => 'shop.'.self::HOST, 'status' => 'active', 'not_after' => Carbon::parse(self::NEVER)->timestamp, 'error' => '', 'next_attempt_at' => 0],
                    ['host' => 'docs.'.self::HOST, 'status' => 'failed', 'not_after' => 0, 'error' => 'The ACME server refused the order: rate limited.', 'next_attempt_at' => 0],
                    ['host' => 'api.'.self::HOST, 'status' => 'dns_mismatch', 'not_after' => 0, 'error' => 'The domain does not point to this cluster.', 'next_attempt_at' => 0],
                    ['host' => 'git.'.self::HOST, 'status' => 'active', 'not_after' => Carbon::parse(self::NEVER)->timestamp, 'error' => '', 'next_attempt_at' => 0],
                    ['host' => 'notes.'.self::HOST, 'status' => 'active', 'not_after' => Carbon::parse(self::NEVER)->timestamp, 'error' => '', 'next_attempt_at' => 0],
                ],
            ],
        ]);
        $this->createNode('worker', [...$common,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'visual-node-2',
            'description' => null,
            'ip' => '192.0.2.102',
            'wireguard_ip' => '10.241.0.3',
            'workload_cidr' => '198.18.1.0/24',
            'wireguard_public_key' => base64_encode(str_repeat('2', 32)),
            'wireguard_last_handshake_at' => self::UPDATED_AT,
            'is_ingress' => false,
            'is_builder' => false,
            'settings' => $settings,
            'metadata' => $this->nodeMetadata('visual-node-2', 4, 8),
        ]);
        $this->createNode('offline', [...$common,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'visual-node-3',
            'description' => 'Offline server of the visual fixture',
            'ip' => '192.0.2.103',
            'user' => 'coolify',
            'port' => 2222,
            'wireguard_ip' => '10.241.0.4',
            'workload_cidr' => '198.18.2.0/24',
            'wireguard_public_key' => base64_encode(str_repeat('3', 32)),
            'is_ingress' => false,
            'is_builder' => false,
            'is_reachable' => false,
            'unreachable_since' => self::UPDATED_AT,
            'unreachable_notified_at' => self::UPDATED_AT,
            'network_status' => 'error',
            'network_error' => 'Sentinel on visual-node-3 is not connected.',
            'network_applied_revision' => 11,
            'network_attempts' => 3,
            'settings' => $settings,
            'metadata' => $this->nodeMetadata('visual-node-3', 2, 4),
        ]);
        $this->createNode('unassigned', [...$common,
            'node_cluster_id' => null,
            'name' => 'visual-node-spare',
            'description' => null,
            'ip' => '192.0.2.104',
            'is_ingress' => false,
            'is_builder' => false,
            'is_usable' => false,
            'network_status' => null,
            'network_applied_revision' => null,
            'corrosion_status' => null,
            'corrosion_version' => null,
            'sentinel_capabilities' => null,
            'sentinel_version' => null,
            'flux_trust_bundle_version' => null,
            'flux_trust_bundle_acknowledged_at' => null,
            'flux_trust_bundle_error' => 'Sentinel cannot receive trust bundles over Flux. Upgrade Sentinel or repair trust over SSH.',
            'settings' => $settings,
            'metadata' => ['hostname' => 'visual-node-spare', 'os' => 'Debian GNU/Linux 13', 'arch' => 'aarch64', 'cpus' => 4, 'memory_bytes' => 8 * 1024 ** 3,
                'onboarding' => ['status' => 'failed', 'step' => 'sentinel', 'label' => 'Install Sentinel', 'error' => 'Sentinel did not connect to Coolify.', 'technical_error' => null, 'updated_at' => '2026-01-03T14:45:00+00:00']],
        ]);
        $this->seedFailedClusterNodes($common, $settings);
    }

    /**
     * Two ingress servers that are offline and not ready: the first one is the certificate issuer, the second one cannot build.
     *
     * @param  array<string, mixed>  $common
     * @param  array<string, mixed>  $settings
     */
    private function seedFailedClusterNodes(array $common, array $settings): void
    {
        $cluster = NodeCluster::query()->where('uuid', 'visual-fixture-cluster-failed')->sole();
        $common = [...$common,
            'node_cluster_id' => $cluster->id,
            'is_ingress' => true,
            'is_reachable' => false,
            'is_usable' => false,
            'unreachable_since' => self::UPDATED_AT,
            'unreachable_notified_at' => self::UPDATED_AT,
            'settings' => $settings,
        ];
        $this->createNode('failed-1', [...$common,
            'name' => 'visual-failed-node-1',
            'description' => null,
            'ip' => '192.0.2.105',
            'wireguard_ip' => '10.243.0.2',
            'workload_cidr' => '198.18.8.0/24',
            'wireguard_public_key' => base64_encode(str_repeat('5', 32)),
            'is_builder' => false,
            'network_status' => 'error',
            'network_error' => 'WireGuard on visual-failed-node-1 has no handshake with any other server of the cluster.',
            'metadata' => [...$this->nodeMetadata('visual-failed-node-1', 2, 4), 'ingress_tls_enabled' => true, 'onboarding' => ['status' => 'running', 'step' => 'networking']],
        ]);
        $this->createNode('failed-2', [...$common,
            'name' => 'visual-failed-node-2',
            'description' => 'Ingress and builder with a failed build service',
            'ip' => '192.0.2.106',
            'wireguard_ip' => '10.243.0.3',
            'workload_cidr' => '198.18.9.0/24',
            'wireguard_public_key' => base64_encode(str_repeat('6', 32)),
            'is_builder' => true,
            'network_status' => 'pending',
            'metadata' => [...$this->nodeMetadata('visual-failed-node-2', 2, 4), 'ingress_tls_enabled' => true, 'onboarding' => ['status' => 'review', 'step' => 'review'], 'build_error' => 'The build service did not start: no space left on device.'],
        ]);
        $this->saveQuietly($cluster, ['ingress_tls_issuer_node_id' => $this->nodes['failed-1']->id]);
    }

    /** @param  array<string, mixed>  $attributes */
    private function createNode(string $key, array $attributes): void
    {
        $uuid = "visual-fixture-node-{$key}";
        $this->nodes[$key] = $this->create(Node::class, $uuid, ['id' => self::NODE_IDS[$uuid], ...$attributes]);
    }

    /** @return array<string, mixed> */
    private function nodeMetadata(string $hostname, int $cpus, int $memoryGb): array
    {
        return [
            'hostname' => $hostname,
            'os' => 'Ubuntu 24.04',
            'arch' => 'x86_64',
            'kernel' => '6.8.0-155-generic',
            'cpus' => $cpus,
            'memory_bytes' => $memoryGb * 1024 ** 3,
            'memory_used_bytes' => (int) ($memoryGb * 1024 ** 3 * 0.4),
            'memory_available_bytes' => (int) ($memoryGb * 1024 ** 3 * 0.6),
            'cpu_usage_percent' => 12.5,
            'disk_total_bytes' => 100 * 1024 ** 3,
            'disk_available_bytes' => 64 * 1024 ** 3,
            'load_average' => ['one' => 0.6, 'five' => 0.38, 'fifteen' => 0.14],
            'container_runtime' => 'podman',
            'container_runtime_version' => '6.2.1',
            'sentinel_version' => self::SENTINEL_VERSION,
            'uptime_since' => '2026-01-01T08:00:00+00:00',
            'runtime_events' => 'watching',
            'onboarding' => ['status' => 'ready', 'step' => 'ready', 'label' => 'Server ready', 'error' => null, 'technical_error' => null, 'updated_at' => '2026-01-02T09:30:00+00:00'],
            'firewall_applied_revision' => 12,
            'ingress_applied_revision' => 12,
            // Not stale, so the inventory of the containers and volumes counts.
            'collected_at' => self::isoNever(),
            'received_at' => self::isoNever(),
            'container_inventory_observed_at' => self::isoNever(),
        ];
    }

    /** The running image application: domains, proxy options, published ports, volumes, files, variables, health check, limits, tags, and tasks. */
    private function seedImageApplication(): void
    {
        $image = self::REGISTRY.'/visual/shop:1.4.2';
        $workload = $this->createWorkload('cappimage', [
            'name' => 'Visual Shop',
            'description' => 'Image application of the visual fixture',
            'internal_dns_name' => 'visual-shop',
            ...$this->domains([
                ['https', 'shop.'.self::HOST, 8080, '', false],
                ['https', 'shop.'.self::HOST, 8081, '/admin', false],
                ['https', 'docs.'.self::HOST, 8080, '', true],
                ['https', 'api.'.self::HOST, 9000, '/v1', true],
                ['http', 'legacy.'.self::HOST, 8080, '', false],
            ]),
            'www_redirect' => 'www',
            'is_http_basic_auth_enabled' => true,
            'http_basic_auth_username' => 'visual',
            'http_basic_auth_password' => self::FAKE_SECRET,
            'http_basic_auth_password_hash' => '$2y$10$visualfixturevisualfixtureuvisualfixturevisualfixturevisua',
            'ingress_allowed_ips' => ['203.0.113.0/24'],
            'ingress_request_headers' => [['name' => 'X-Visual-Request', 'value' => 'fixture']],
            'ingress_response_headers' => [['name' => 'X-Frame-Options', 'value' => 'DENY']],
            'health_check_enabled' => true,
            'health_check_type' => 'http',
            'health_check_port' => '8080',
            'health_check_path' => '/health',
            'health_check_interval' => 15,
            'health_check_retries' => 3,
            'file_mounts' => [
                ['path' => '/etc/shop/config.yaml', 'content' => "currency: EUR\ncheckout: enabled\n", 'mode' => '0644'],
                ['path' => '/etc/shop/robots.txt', 'content' => "User-agent: *\nDisallow: /admin\n", 'mode' => ''],
            ],
            'custom_docker_run_options' => '--init --shm-size=128m',
            'custom_labels' => "com.example.team=visual\ncom.example.tier=frontend",
            'pre_deployment_command' => 'bin/migrate --dry-run',
            'post_deployment_command' => 'bin/cache warm',
        ], ['ready' => ['198.18.0.10']]);
        $this->createVariables($workload, 'cappimage', [
            ['APP_ENV', 'production', ['comment' => 'Runtime environment', 'is_literal' => true]],
            ['APP_KEY', self::FAKE_SECRET, ['is_shown_once' => true, 'is_file_secret' => true]],
            ['APP_BANNER', "line one\nline two", ['is_multiline' => true]],
            ['BUILD_MODE', 'release', ['is_runtime' => false]],
        ]);
        $uploads = $this->createVolume('uploads', ['node_workload_id' => $workload->id, 'node_id' => $this->nodes['ready']->id, 'name' => 'uploads', 'mount_path' => '/app/uploads']);
        $this->createVolume('cache', ['node_workload_id' => $workload->id, 'node_id' => null, 'name' => 'cache', 'mount_path' => '/app/cache']);
        $this->createVolume('sessions', ['node_workload_id' => $workload->id, 'node_id' => $this->nodes['ready']->id, 'name' => 'sessions', 'mount_path' => '/app/sessions', 'detached_at' => self::UPDATED_AT]);
        $this->create(NodeVolumeCopy::class, 'visual-fixture-volume-copy-uploads', [
            'node_volume_id' => $uploads->id, 'node_id' => $this->nodes['worker']->id, 'state' => 'retained', 'delete_after' => self::NEVER,
        ]);
        foreach ([['tcp', 2525, 25, []], ['udp', 5514, 514, ['203.0.113.0/24', '198.51.100.7/32']]] as [$protocol, $hostPort, $containerPort, $sources]) {
            $this->create(NodePublishedPort::class, "visual-fixture-port-{$protocol}", [
                'node_cluster_id' => $this->cluster->id, 'node_workload_id' => $workload->id,
                'protocol' => $protocol, 'host_port' => $hostPort, 'container_port' => $containerPort, 'source_cidrs' => $sources === [] ? null : $sources,
            ]);
        }

        $resources = ['cpu_limit' => 1.5, 'cpu_reservation' => 0.5, 'memory_limit_bytes' => 1024 * 1_048_576, 'memory_reservation_bytes' => 256 * 1_048_576];
        $old = $this->createRevision($workload, 'cappimage-1', self::REGISTRY.'/visual/shop:1.4.1', ['resources' => $resources]);
        $revision = $this->createRevision($workload, 'cappimage-2', $image, ['command' => ['serve', '--port', '8080'], 'resources' => $resources]);
        $this->createDeployment('image-old', $workload, $old, 'ready', 0, 'succeeded');
        $this->createDeployment('image-failed', $workload, $revision, 'ready', 10, 'failed', ['error' => 'The new container did not become healthy within 60 seconds.',
            'result' => ['sentinel_events' => $this->sentinelEvents(10, 'failed', 'The container exited with code 1.')]]);
        $this->createDeployment('image-timed-out', $workload, $revision, 'ready', 20, 'timed_out', ['error' => 'Sentinel did not answer within 10 minutes.']);
        $this->createDeployment('image-uncertain', $workload, $revision, 'ready', 30, 'uncertain', ['error' => 'The connection closed before the result.']);
        $this->createDeployment('image-cancelled', $workload, $revision, 'ready', 40, 'cancelled', ['requested_by_id' => null]);
        $this->createOperation('image-restart', 'ready', 'workload.lifecycle.v1', 50, 'succeeded', [
            'node_workload_id' => $workload->id, 'node_workload_revision_id' => $revision->id, 'request' => ['revision_uuid' => $revision->uuid, 'action' => 'restart', 'instance' => 1],
        ]);
        $this->createDeployment('image-succeeded', $workload, $revision, 'ready', 60, 'succeeded', ['result' => [
            'pre_deployment_command' => ['status' => 'succeeded', 'container' => $workload->uuid, 'server' => 'visual-node-1', 'output' => "2 migrations pending\n"],
            'post_deployment_command' => ['status' => 'failed', 'exit_code' => 1, 'container' => $workload->uuid, 'server' => 'visual-node-1', 'output' => "cache: connection refused\n"],
        ]]);
        $this->createContainer($workload, $revision, 'ready', ['health_status' => 'healthy', 'ports' => [
            ['host_ip' => '', 'host_port' => 2525, 'container_port' => 25, 'protocol' => 'tcp'],
        ]]);
        foreach ([[70, 'progressing', 'The container stopped. Sentinel started it again.'], [71, 'healthy', 'Sentinel started the container again, and it runs.'], [5, 'failed', 'The container stopped again. Sentinel starts it again after a backoff.']] as $index => [$minute, $status, $reason]) {
            NodeWorkloadEvent::query()->forceCreate([
                'node_id' => $this->nodes['ready']->id, 'node_workload_id' => $workload->id, 'node_workload_revision_id' => $revision->id,
                'event_id' => 'visual-fixture-event-'.($index + 1), 'status' => $status, 'reason' => $reason,
                'observed_at' => $this->at($minute), 'created_at' => $this->at($minute), 'updated_at' => $this->at($minute),
            ]);
        }

        $this->tag($workload);
        $this->createTask($workload, 'reports', ['name' => 'Send reports', 'command' => 'bin/reports send', 'frequency' => self::LEAP_DAY, 'enabled' => true], [
            ['success', 0, 12, "Sent 14 reports.\n"], ['failed', 60, 3, 'reports: SMTP connection refused'], ['running', 120, null, null],
        ]);
        $this->createTask($workload, 'prune', ['name' => 'Prune carts', 'command' => 'bin/carts prune --days 30', 'frequency' => 'daily', 'enabled' => false], []);
        $this->createVolumeBackup($uploads, 'uploads', true);
    }

    /** An application with two replicas on two Nodes, sticky sessions, and maintenance mode. */
    private function seedReplicaApplication(): void
    {
        $workload = $this->createWorkload('cappreplicas', [
            'name' => 'Visual Replicas',
            'description' => 'Application with 2 replicas of the visual fixture',
            'internal_dns_name' => 'visual-replicas',
            ...$this->domains([['http', 'replicas.'.self::HOST, 3000, '', false]]),
            'replicas' => 2,
            'is_sticky_session_enabled' => true,
            'sticky_session_cookie_name' => 'visual_replica',
            'sticky_session_max_age' => 3600,
            'is_maintenance_enabled' => true,
            'maintenance_page' => "<!doctype html>\n<title>Maintenance</title>\n<h1>Back soon</h1>\n",
        ], ['ready' => ['198.18.0.20'], 'worker' => ['198.18.1.20', 2]]);
        $workload->selectedNodes()->attach([$this->nodes['ready']->id, $this->nodes['worker']->id], ['created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT]);
        $revision = $this->createRevision($workload, 'cappreplicas', self::REGISTRY.'/visual/replicas:2.0.0');
        $this->createDeployment('replicas-1', $workload, $revision, 'ready', 0, 'succeeded');
        $this->createDeployment('replicas-2', $workload, $revision, 'worker', 1, 'succeeded', ['request' => ['instance' => 2]]);
        $this->createContainer($workload, $revision, 'ready');
        $this->createContainer($workload, $revision, 'worker', instance: 2);
    }

    /** A Git application with watch paths, build options, a registry credential, and the preview of a pull request. */
    private function seedGitApplication(): void
    {
        $git = [
            'source_type' => 'dockerfile',
            'git_repository' => 'https://git.'.self::HOST.'/visual/storefront',
            'git_branch' => 'main',
            'base_directory' => 'apps/storefront',
            'dockerfile_location' => 'docker/Dockerfile',
        ];
        $workload = $this->createWorkload('cappgit', [
            ...$git,
            'name' => 'Visual Storefront',
            'description' => 'Git application of the visual fixture',
            'internal_dns_name' => 'visual-storefront',
            ...$this->domains([['https', 'git.'.self::HOST, 3000, '', false]]),
            'watch_paths' => "apps/storefront/**\n!**/*.md",
            'docker_registry_image_name' => self::REGISTRY.'/visual/storefront',
            'docker_registry_image_tag' => 'latest',
            'registry_credential_id' => RegistryCredential::query()->where('uuid', 'visual-fixture-registry-credential')->value('id'),
            'is_auto_cancel_building_deployments_enabled' => true,
            'is_git_lfs_enabled' => false,
            'preview_deployments_enabled' => true,
            'fork_preview_deployments_enabled' => false,
        ], ['ready' => ['198.18.0.30']]);
        $this->createVariables($workload, 'cappgit', [
            ['NODE_ENV', 'production', []],
            ['NPM_TOKEN', self::FAKE_SECRET, ['is_shown_once' => true, 'is_runtime' => false]],
            ['API_URL', 'https://api.'.self::HOST, ['is_buildtime' => false]],
        ]);
        $this->createVariables($workload, 'cappgit-preview', [['API_URL', 'https://staging.'.self::HOST, ['is_preview' => true]]]);

        $old = $this->createRevision($workload, 'cappgit-1', $this->builtImage($workload, 'visual-fixture-build-git-old'), hash: 'visual-fixture-outdated');
        $this->createBuild('git-old', $workload, 0, 'succeeded', ['node_workload_revision_id' => $old->id, 'commit_sha' => self::PREVIOUS_COMMIT]);
        $this->createDeployment('git-old', $workload, $old, 'ready', 2, 'succeeded');
        $this->createBuild('git-failed', $workload, 10, 'failed', ['error' => 'The Dockerfile step "RUN npm ci" exited with code 1.']);
        $this->createBuild('git-cancelled', $workload, 20, 'cancelled', ['requested_by_user_id' => null, 'is_webhook' => true]);
        // The hash differs from the settings, so the page shows that the configuration changed.
        $revision = $this->createRevision($workload, 'cappgit-2', $this->builtImage($workload, 'visual-fixture-build-git-succeeded'), hash: 'visual-fixture-changed');
        $this->createBuild('git-succeeded', $workload, 30, 'succeeded', ['node_workload_revision_id' => $revision->id]);
        $this->createDeployment('git-succeeded', $workload, $revision, 'ready', 32, 'succeeded');
        $this->createContainer($workload, $revision, 'ready');
        $this->tag($workload);

        $preview = $this->createWorkload('capppreview', [
            ...$git,
            'name' => 'Visual Storefront PR 42',
            'git_branch' => 'feature/checkout',
            'internal_dns_name' => 'visual-storefront-pr-42',
            ...$this->domains([['https', '42.git.'.self::HOST, 3000, '', false]]),
            'preview_of_id' => $workload->id,
            'pull_request_id' => 42,
            'pull_request_url' => 'https://git.'.self::HOST.'/visual/storefront/pull/42',
            'pull_request_ref' => 'refs/pull/42/head',
        ], ['worker' => ['198.18.1.30']]);
        $previewRevision = $this->createRevision($preview, 'capppreview', $this->builtImage($preview, 'visual-fixture-build-preview'));
        $this->createBuild('preview', $preview, 40, 'succeeded', ['node_workload_revision_id' => $previewRevision->id, 'git_branch' => 'feature/checkout', 'is_webhook' => true, 'requested_by_user_id' => null]);
        $this->createDeployment('preview', $preview, $previewRevision, 'worker', 42, 'succeeded', ['requested_by_id' => null]);
        $this->createContainer($preview, $previewRevision, 'worker');
    }

    /** An application from an inline Dockerfile with an active build and active deployments. Their durations are live. */
    private function seedDockerfileApplication(): void
    {
        $workload = $this->createWorkload('cappdockerfile', [
            'source_type' => 'dockerfile_inline',
            'name' => 'Visual Dockerfile',
            'description' => 'Dockerfile application of the visual fixture',
            'internal_dns_name' => 'visual-dockerfile',
            'dockerfile' => "FROM nginx:alpine\nRUN echo \"visual fixture\" > /usr/share/nginx/html/index.html\nEXPOSE 80\n",
        ], ['worker' => ['198.18.1.40']]);
        $revision = $this->createRevision($workload, 'cappdockerfile', $this->builtImage($workload, 'visual-fixture-build-dockerfile-succeeded'));
        $this->createBuild('dockerfile-succeeded', $workload, 0, 'succeeded', ['node_workload_revision_id' => $revision->id]);
        $this->createDeployment('dockerfile-succeeded', $workload, $revision, 'worker', 2, 'succeeded');
        $this->createDeployment('dockerfile-running', $workload, $revision, 'worker', 10, 'running');
        $this->createDeployment('dockerfile-queued', $workload, $revision, 'worker', 20, 'queued');
        $this->createBuild('dockerfile-running', $workload, 30, 'running');
        $this->createBuild('dockerfile-queued', $workload, 40, 'queued', ['is_waiting' => true]);
        $this->createContainer($workload, $revision, 'worker');
    }

    private function seedExitedApplication(): void
    {
        $workload = $this->createWorkload('cappexited', [
            'name' => 'Visual Exited',
            'description' => 'Stopped application of the visual fixture',
            'desired_state' => 'stopped',
        ], ['worker' => ['198.18.1.50']]);
        $revision = $this->createRevision($workload, 'cappexited', self::REGISTRY.'/visual/exited:1.0.0');
        $this->createDeployment('exited', $workload, $revision, 'worker', 0, 'succeeded');
        $this->createContainer($workload, $revision, 'worker', ['state' => 'exited', 'exit_code' => 0]);
        $this->createOperation('exited-stop', 'worker', 'workload.lifecycle.v1', 10, 'succeeded', [
            'node_workload_id' => $workload->id, 'node_workload_revision_id' => $revision->id, 'request' => ['revision_uuid' => $revision->uuid, 'action' => 'stop', 'instance' => 1],
        ]);
        // More than one page of the deployment history.
        foreach (range(1, 12) as $restart) {
            NodeWorkloadEvent::query()->forceCreate([
                'node_id' => $this->nodes['worker']->id, 'node_workload_id' => $workload->id, 'node_workload_revision_id' => $revision->id,
                'event_id' => 'visual-fixture-event-exited-'.$restart, 'status' => 'progressing', 'reason' => 'The container stopped. Sentinel started it again.',
                'observed_at' => $this->at($restart), 'created_at' => $this->at($restart), 'updated_at' => $this->at($restart),
            ]);
        }
    }

    /** The states of the "Move to another server" dialog with a source that is offline, and the callouts of such an application. */
    private function seedMoveApplications(): void
    {
        $move = $this->createWorkload('cappmove', [
            'name' => 'Visual Move',
            'description' => 'Application on two servers of the visual fixture',
            'source_type' => 'dockerfile_inline',
            'dockerfile' => "FROM nginx:alpine\n",
        ], ['worker' => ['198.18.1.90'], 'offline' => ['198.18.2.60']]);
        $revision = $this->createRevision($move, 'cappmove', $this->builtImage($move, 'visual-fixture-build-move-succeeded'));
        $this->createContainer($move, $revision, 'worker');

        $offline = $this->createWorkload('cappoffline', [
            'name' => 'Visual Offline',
            'description' => 'Application on the offline server of the visual fixture',
        ], ['offline' => ['198.18.2.61']]);
        $this->createVolume('offline-data', ['node_workload_id' => $offline->id, 'node_id' => $this->nodes['offline']->id, 'name' => 'data', 'mount_path' => '/data']);
        $revision = $this->createRevision($offline, 'cappoffline', self::REGISTRY.'/visual/offline:1.0.0');
        $this->createContainer($offline, $revision, 'offline');

        $lost = $this->createWorkload('capplostimage', [
            'name' => 'Visual Lost Image',
            'description' => 'Application with an image that is only on the offline server of the visual fixture',
            'source_type' => 'dockerfile_inline',
            'dockerfile' => "FROM nginx:alpine\n",
        ], ['offline' => ['198.18.2.62']]);
        $this->createContainer($lost, $this->createRevision($lost, 'capplostimage', $this->builtImage($lost, 'visual-fixture-build-lost-succeeded')), 'offline');
    }

    private function seedDatabases(): void
    {
        $postgres = $this->createWorkload('cdbpostgres', [
            'name' => 'Visual Postgres',
            'description' => 'Database of the visual fixture',
            'internal_dns_name' => 'visual-postgres',
            'database_type' => 'postgresql',
            'health_check_enabled' => true,
            'health_check_type' => 'cmd',
            'health_check_command' => 'pg_isready -h 127.0.0.1',
            'health_check_interval' => 15,
            'health_check_retries' => 5,
            'enable_ssl' => true,
            'ssl_mode' => 'verify-full',
            'ssl_host_names' => 'db.'.self::HOST,
            'database_config' => "max_connections = 200\nshared_buffers = 256MB\n",
            'database_init_scripts' => [['filename' => '01-extensions.sql', 'content' => "CREATE EXTENSION IF NOT EXISTS pg_trgm;\n"]],
        ], ['ready' => ['198.18.0.60']]);
        $this->createVariables($postgres, 'cdbpostgres', [
            ['POSTGRES_USER', 'visual', []],
            ['POSTGRES_PASSWORD', self::FAKE_SECRET, []],
            ['POSTGRES_DB', 'visual', []],
        ]);
        $this->createCertificate($postgres, 'visual-postgres.default.coolify.internal', ['DNS:visual-postgres.default.coolify.internal', 'DNS:db.'.self::HOST]);
        $volume = $this->createVolume('postgres', ['node_workload_id' => $postgres->id, 'node_id' => $this->nodes['ready']->id, 'name' => 'data', 'mount_path' => '/var/lib/postgresql/data']);
        $old = $this->createRevision($postgres, 'cdbpostgres-1', self::REGISTRY.'/postgres:16-alpine');
        // The owner of the SSL key file comes from the image of the revision before.
        $revision = $this->createRevision($postgres, 'cdbpostgres-2', self::REGISTRY.'/postgres:17-alpine');
        $this->createDeployment('postgres-failed', $postgres, $old, 'ready', 0, 'failed', ['error' => 'The image could not be pulled.']);
        $this->createDeployment('postgres', $postgres, $revision, 'ready', 10, 'succeeded');
        $this->createContainer($postgres, $revision, 'ready', ['health_status' => 'healthy']);
        $this->tag($postgres);
        $this->createTask($postgres, 'vacuum', ['name' => 'Vacuum', 'command' => 'vacuumdb --all', 'frequency' => 'weekly', 'enabled' => false], [['success', 0, 41, "vacuumdb: vacuuming database \"visual\"\n"]]);

        $s3 = S3Storage::query()->where('uuid', 'visual-fixture-s3-aws')->first();
        foreach (['daily' => $s3?->id, 'weekly' => null] as $frequency => $storageId) {
            $backup = $this->create(ScheduledDatabaseBackup::class, "visual-fixture-cdb-backup-{$frequency}", [
                'team_id' => self::TEAM_ID,
                'enabled' => false,
                'save_s3' => $storageId !== null,
                'frequency' => $frequency,
                'database_type' => NodeWorkload::class,
                'database_id' => $postgres->id,
                's3_storage_id' => $storageId,
                'databases_to_backup' => 'visual',
                'dump_all' => $frequency === 'weekly',
                'timeout' => 3600,
            ]);
            $backup->s3Storages()->sync(array_filter([$storageId]));
            if ($frequency === 'weekly') {
                continue;
            }
            foreach ([
                'failed' => ['status' => 'failed', 'message' => 'pg_dump: error: connection to server failed: the database is not running.', 'created_at' => $this->at(0), 'finished_at' => $this->at(0, 5)],
                'success' => ['status' => 'success', 'size' => '1048576', 'filename' => '/visual/visual-postgres/pg-dump-visual-1767346200.dmp', 'message' => null, 's3_uploaded' => true, 'sha256' => str_repeat('ab', 32), 'created_at' => $this->at(60), 'finished_at' => $this->at(60, 42)],
                'running' => ['status' => 'running', 'message' => null, 'created_at' => $this->at(120), 'finished_at' => null],
            ] as $state => $execution) {
                $this->create(ScheduledDatabaseBackupExecution::class, "visual-fixture-cdb-execution-{$state}", [
                    ...$execution, 'scheduled_database_backup_id' => $backup->id, 'database_name' => 'visual', 'updated_at' => $execution['finished_at'] ?? $execution['created_at'],
                ]);
            }
        }
        $this->createVolumeBackup($volume, 'postgres', false);

        $redis = $this->createWorkload('cdbredis', [
            'name' => 'Visual Redis',
            'internal_dns_name' => 'visual-redis',
            'database_type' => 'redis',
            'health_check_enabled' => true,
            'health_check_type' => 'cmd',
            'health_check_command' => 'redis-cli ping',
        ], ['worker' => ['198.18.1.60']]);
        $this->createVariables($redis, 'cdbredis', [
            ['REDIS_USERNAME', 'default', []],
            ['REDIS_PASSWORD', self::FAKE_SECRET, ['is_shown_once' => true]],
        ]);
        $this->createVolume('redis', ['node_workload_id' => $redis->id, 'node_id' => $this->nodes['worker']->id, 'name' => 'data', 'mount_path' => '/data']);
        $redisRevision = $this->createRevision($redis, 'cdbredis', self::REGISTRY.'/redis:8-alpine');
        $this->createDeployment('redis', $redis, $redisRevision, 'worker', 0, 'succeeded');
        $this->createContainer($redis, $redisRevision, 'worker', ['health_status' => 'unhealthy']);
    }

    /** A Compose stack: a web service with a domain, a worker that shares its volume, and a database. */
    private function seedStack(): void
    {
        $stack = $this->create(NodeStack::class, 'visual-fixture-stack', [
            'team_id' => self::TEAM_ID,
            'project_id' => $this->environment->project_id,
            'environment_id' => $this->environment->id,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'Visual Notes',
            'dns_label' => 'visual-notes',
            'compose_raw' => self::COMPOSE,
            'compose_parsed' => Yaml::parse(self::COMPOSE),
            'variables' => ['SERVICE_USER_DB' => 'visual', 'SERVICE_PASSWORD_DB' => self::FAKE_SECRET, 'SERVICE_URL_WEB' => 'https://notes.'.self::HOST],
            'deploy_status' => 'deployed',
        ]);
        $this->tag($stack);
        $uploads = $this->createVolume('stack-uploads', ['node_stack_id' => $stack->id, 'node_id' => $this->nodes['ready']->id, 'name' => 'uploads', 'mount_path' => null]);

        $services = [
            'web' => ['notes-web:3.1.0', '198.18.0.71', ['health_status' => 'healthy'], $this->domains([['https', 'notes.'.self::HOST, 3000, '', false]]),
                [['DATABASE_URL', 'postgres://visual:'.self::FAKE_SECRET.'@db:5432/notes', []]]],
            'worker' => ['notes-worker:3.1.0', '198.18.0.72', ['state' => 'exited', 'exit_code' => 1], [], [['QUEUE', 'default', []]]],
            'db' => ['postgres:17-alpine', '198.18.0.73', ['health_status' => 'healthy'], [],
                [['POSTGRES_USER', 'visual', []], ['POSTGRES_PASSWORD', self::FAKE_SECRET, []], ['POSTGRES_DB', 'notes', []]]],
        ];
        foreach ($services as $service => [$image, $ip, $container, $attributes, $variables]) {
            $workload = $this->createWorkload("cstack{$service}", [
                'name' => "visual-notes-{$service}",
                'internal_dns_name' => "visual-notes-{$service}",
                'node_stack_id' => $stack->id,
                'stack_service' => $service,
                ...($service === 'db' ? ['database_type' => 'postgresql', 'stack_health_check' => ['command' => 'pg_isready', 'description' => 'pg_isready', 'interval_seconds' => 10, 'timeout_seconds' => 5, 'retries' => 5, 'start_period_seconds' => 5]] : []),
                ...$attributes,
            ], ['ready' => [$ip]]);
            $this->createVariables($workload, "cstack{$service}", $variables);
            if ($service === 'db') {
                $this->createVolume('stack-db', ['node_workload_id' => $workload->id, 'node_id' => $this->nodes['ready']->id, 'name' => 'notes-data', 'mount_path' => '/var/lib/postgresql/data']);
            } else {
                NodeVolumeMount::query()->forceCreate(['node_volume_id' => $uploads->id, 'node_workload_id' => $workload->id, 'mount_path' => '/app/uploads', 'read_only' => $service === 'worker', 'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT]);
            }
            $revision = $this->createRevision($workload, "cstack{$service}", self::REGISTRY.'/'.($service === 'db' ? '' : 'visual/').$image);
            $this->createDeployment("stack-{$service}", $workload, $revision, 'ready', 0, 'succeeded');
            $this->createContainer($workload, $revision, 'ready', $container);
        }
        $this->createTask($this->workloads['cstackweb'], 'digest', ['name' => 'Send digest', 'command' => 'bin/digest', 'frequency' => 'daily', 'enabled' => false], [['success', 0, 4, "Sent 3 digests.\n"]]);
        $this->createVolumeBackup($uploads, 'stack-uploads', false);

        foreach ([
            ['failed', 0, 'The service web did not become healthy.', self::USER_ID],
            ['deployed', 10, null, self::USER_ID],
            // It has no builds, so DeployNodeStackJob::resumeStalled() does not resume it.
            ['deploying', 20, null, null],
        ] as [$status, $minute, $error, $userId]) {
            $this->create(NodeStackDeployment::class, "visual-fixture-stack-deployment-{$status}", [
                'node_stack_id' => $stack->id, 'requested_by_id' => $userId, 'status' => $status, 'error' => $error, 'commit_sha' => $status === 'deployed' ? self::COMMIT : null,
                'finished_at' => $status === 'deploying' ? null : $this->at($minute, 48), 'is_push' => $userId === null,
                'created_at' => $this->at($minute), 'updated_at' => $status === 'deploying' ? self::NEVER : $this->at($minute, 48),
            ]);
        }
    }

    /** A stack from Git: a failed deploy, a summary of the last Compose change, and shared volumes that left the file. */
    private function seedGitStack(): void
    {
        $compose = <<<'YAML'
        services:
          agent:
            image: 'registry.visual-fixture.invalid/visual/agent:2.0.0'
            volumes:
              - '/var/run/docker.sock:/var/run/docker.sock'
          api:
            build:
              context: ./api
              target: runtime
            depends_on:
              - agent

        YAML;
        $stack = $this->create(NodeStack::class, 'visual-fixture-stack-git', [
            'team_id' => self::TEAM_ID,
            'project_id' => $this->environment->project_id,
            'environment_id' => $this->environment->id,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'Visual Git Stack',
            'dns_label' => 'visual-git-stack',
            'compose_raw' => $compose,
            'compose_parsed' => Yaml::parse($compose),
            'compose_changes' => ['commit_sha' => self::COMMIT, 'synced_at' => self::CREATED_AT, 'added' => ['agent'], 'changed' => ['api'], 'removed' => ['cache', 'queue'], 'kept_volumes' => ['cache-data', 'queue-data']],
            'git_repository' => 'https://git.'.self::HOST.'/visual/stack.git',
            'git_branch' => 'main',
            'base_directory' => '/deploy',
            'compose_location' => '/compose.yaml',
            'commit_sha' => self::COMMIT,
            'is_git_lfs_enabled' => false,
            'deploy_status' => 'failed',
            'deploy_error' => 'The build of the service api failed: the target "runtime" does not exist.',
        ]);
        foreach (['cache-data', 'queue-data'] as $name) {
            $this->createVolume("git-stack-{$name}", ['node_stack_id' => $stack->id, 'node_id' => $this->nodes['ready']->id, 'name' => $name, 'mount_path' => null]);
        }
        $agent = $this->createWorkload('cgitagent', [
            'name' => 'visual-git-stack-agent', 'internal_dns_name' => 'visual-git-stack-agent', 'node_stack_id' => $stack->id, 'stack_service' => 'agent',
        ], ['ready' => ['198.18.0.81']]);
        $revision = $this->createRevision($agent, 'cgitagent', self::REGISTRY.'/visual/agent:2.0.0', ['container_socket_paths' => ['/var/run/docker.sock']]);
        $this->createContainer($agent, $revision, 'ready');
        $this->createWorkload('cgitapi', [
            'name' => 'visual-git-stack-api', 'internal_dns_name' => 'visual-git-stack-api', 'node_stack_id' => $stack->id, 'stack_service' => 'api', 'source_type' => 'dockerfile',
            'git_repository' => 'https://git.'.self::HOST.'/visual/stack.git', 'git_branch' => 'main', 'base_directory' => 'deploy/api', 'dockerfile_location' => 'Dockerfile', 'build_target' => 'runtime',
        ], ['ready' => ['198.18.0.82']]);
    }

    private function seedEmptyStack(): void
    {
        $this->create(NodeStack::class, 'visual-fixture-stack-empty', [
            'team_id' => self::TEAM_ID,
            'project_id' => $this->environment->project_id,
            'environment_id' => $this->environment->id,
            'node_cluster_id' => $this->cluster->id,
            'name' => 'Visual Empty Stack',
            'dns_label' => 'visual-empty-stack',
            'compose_raw' => "services: {}\n",
            'compose_parsed' => ['services' => []],
            'deploy_status' => 'deploying',
            // DeployNodeStackJob::failStale() fails a stack that deploys for too long.
            'updated_at' => self::NEVER,
        ]);
    }

    private function seedFirewallRules(): void
    {
        foreach ([
            'shop-postgres' => ['source_workload_id' => $this->workloads['cappimage']->id, 'destination_workload_id' => $this->workloads['cdbpostgres']->id, 'protocol' => 'tcp', 'port' => 5432],
            'git-redis' => ['source_workload_id' => $this->workloads['cappgit']->id, 'destination_workload_id' => $this->workloads['cdbredis']->id, 'protocol' => 'tcp', 'port' => 6379],
            'node-shop' => ['source_node_id' => $this->nodes['worker']->id, 'destination_workload_id' => $this->workloads['cappimage']->id, 'protocol' => 'udp', 'port' => 514],
        ] as $key => $rule) {
            $this->create(NodeFirewallRule::class, "visual-fixture-firewall-{$key}", ['node_cluster_id' => $this->cluster->id, ...$rule]);
        }
    }

    /** Operations of the Nodes themselves, in every status, for the Activity page and the cluster pages. */
    private function seedNodeOperations(): void
    {
        $userId = ['requested_by_id' => self::USER_ID];
        $this->createOperation('node-upgrade-failed', 'ready', 'sentinel.upgrade.v1', 80, 'failed', [...$userId, 'request' => ['version' => '98.0.0', 'previous_version' => '97.0.0'], 'error' => 'Sentinel 98.0.0 did not reconnect with its capabilities within 5 minutes. The previous version was restored.']);
        $this->createOperation('node-upgrade', 'ready', 'sentinel.upgrade.v1', 90, 'succeeded', [...$userId, 'request' => ['version' => self::SENTINEL_VERSION, 'previous_version' => '97.0.0']]);
        $this->createOperation('node-cleanup', 'ready', 'image.prune.v1', 100, 'succeeded', ['request' => ['trigger' => 'schedule'], 'result' => ['trigger' => 'schedule', 'freed_bytes' => 734_003_200, 'removed_images' => [], 'removed_images_count' => 3, 'removed_containers' => [], 'kept_images' => 7]]);
        $this->createOperation('node-firewall', 'ready', 'network.firewall.reconcile.v1', 110, 'verifying');
        $this->createOperation('node-ingress', 'ready', 'ingress.reconcile.v1', 111, 'dispatched');
        $this->createOperation('node-builder', 'ready', 'builder.reconcile.v1', 112, 'queued');
        $this->createOperation('node-copy', 'worker', 'image.copy.v1', 95, 'succeeded', ['node_workload_id' => $this->workloads['cappreplicas']->id, 'request' => ['source_node_uuid' => $this->nodes['ready']->uuid], 'result' => ['size_bytes' => 52_428_800, 'bytes_sent' => 52_428_800]]);
        $this->createOperation('node-wireguard', 'offline', 'network.wireguard.reconcile.v1', 60, 'timed_out', ['error' => 'The server did not answer within 60 seconds.']);
        $this->createOperation('node-ping', 'offline', 'system.ping.v1', 70, 'failed', ['error' => 'server is not connected']);
    }

    /** The volume names that the Nodes report, with one volume that no record owns, and one external container. */
    private function seedNodeInventory(): void
    {
        foreach (['ready', 'worker'] as $key) {
            $node = $this->nodes[$key];
            // The inventory misses one volume of the Git stack.
            $volumes = NodeVolume::query()->where('node_id', $node->id)->where('uuid', '!=', 'visual-fixture-volume-git-stack-queue-data')->get()->map(fn (NodeVolume $volume): string => $volume->podmanName());
            $this->saveQuietly($node, ['volume_inventory' => $volumes->push(NodeVolume::PODMAN_PREFIX."visual-fixture-orphan-{$key}")->sort()->values()->all()]);
        }
        $this->create(NodeContainer::class, 'visual-fixture-container-external', [
            'node_id' => $this->nodes['ready']->id, 'runtime_id' => hash('sha256', 'external'), 'name' => 'node-exporter', 'image' => 'quay.io/prometheus/node-exporter:v1.9.0',
            'state' => 'running', 'ports' => [['host_ip' => '127.0.0.1', 'host_port' => 9100, 'container_port' => 9100, 'protocol' => 'tcp']], 'labels' => [],
            'management_state' => 'external', 'is_managed' => false, 'runtime_created_at' => self::CREATED_AT, 'runtime_started_at' => self::CREATED_AT, 'observed_at' => self::NEVER,
        ]);
    }

    /** The Flux connection of the ready Nodes, the locks of their refresh jobs, and the image architectures. */
    private function seedCache(): void
    {
        foreach (['ready', 'worker'] as $key) {
            $node = $this->nodes[$key];
            Cache::forever($node->cacheKey(), [
                'status' => 'connected',
                'sentinel_version' => self::SENTINEL_VERSION,
                'capabilities' => self::CAPABILITIES,
                'last_heartbeat_at' => self::isoNever(),
                'last_event_at_unix_ms' => Carbon::parse(self::NEVER)->getTimestampMs(),
            ]);
            foreach ([new RefreshNodeContainersJob($node->id), new RefreshNodeInformationJob($node->id)] as $job) {
                $lock = Cache::lock(UniqueLock::getKey($job));
                $lock->forceRelease();
                $lock->get();
            }
        }
        Cache::forget($this->nodes['offline']->cacheKey());
        Cache::forget($this->nodes['unassigned']->cacheKey());
        Cache::forget($this->nodes['failed-1']->cacheKey());
        Cache::forget($this->nodes['failed-2']->cacheKey());

        Cache::forever("image-architectures:warning:{$this->workloads['cappoffline']->id}", [
            'image' => self::REGISTRY.'/visual/offline:1.0.0',
            'error' => 'The registry did not answer.',
        ]);

        // The callouts of the Backups page: a failed import with a finished restore, and a running import.
        foreach ($this->workloads as $workload) {
            Cache::forget("node-database-import:{$workload->id}");
            Cache::forget("node-database-restore:{$workload->id}");
        }
        $updatedAt = Carbon::parse(self::CREATED_AT)->toIso8601String();
        Cache::forever("node-database-import:{$this->workloads['cdbredis']->id}", ['state' => 'failed', 'file' => 'visual.rdb.gz', 'error' => "The import failed.\nBad RDB format.", 'updated_at' => $updatedAt]);
        Cache::forever("node-database-restore:{$this->workloads['cdbredis']->id}", ['state' => 'succeeded', 'database' => 'all databases', 'updated_at' => $updatedAt]);
        Cache::forever("node-database-import:{$this->workloads['cstackdb']->id}", ['state' => 'running', 'file' => 'visual.dump', 'bytes_done' => 52428800, 'bytes_total' => 104857600, 'updated_at' => $updatedAt]);

        // The answer of ReadImageArchitectures, so no page asks the registry that does not exist.
        NodeWorkloadRevision::query()->whereIn('node_workload_id', collect($this->workloads)->pluck('id'))->where('image', 'like', self::REGISTRY.'/%')->pluck('image')->unique()
            ->each(function (string $image): void {
                [$registry, $path] = explode('/', $image, 2);
                [$repository, $tag] = explode(':', $path, 2);
                Cache::forever('image-architectures:ref:'.hash('sha256', "{$registry}/{$repository}@{$tag}\0anonymous"), ['architectures' => ['amd64', 'arm64'], 'error' => null]);
            });
    }

    /**
     * @param  array<string, mixed>  $attributes
     * @param  array<string, array{0: string, 1?: int}>  $placements  The container IP and the instance, by Node key.
     */
    private function createWorkload(string $key, array $attributes, array $placements): NodeWorkload
    {
        $secrets = array_fill_keys(NodeWorkload::MANUAL_WEBHOOK_SECRETS, self::FAKE_SECRET);
        $workload = $this->create(NodeWorkload::class, "visualfixture{$key}", [
            'team_id' => self::TEAM_ID,
            'project_id' => $this->environment->project_id,
            'environment_id' => $this->environment->id,
            'desired_state' => 'running',
            'source_type' => 'image',
            ...$secrets,
            ...$attributes,
        ]);
        foreach ($placements as $node => $placement) {
            $workload->nodes()->attach($this->nodes[$node]->id, ['container_ip' => $placement[0], 'instance' => $placement[1] ?? 1, 'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT]);
        }

        return $this->workloads[$key] = $workload->refresh();
    }

    /**
     * @param  list<array{0: string, 1: string, 2: int, 3: string, 4: bool}>  $routes  Scheme, host, container port, path, and noindex.
     * @return array{domains: list<string>, domain_routes: list<array<string, mixed>>}
     */
    private function domains(array $routes): array
    {
        return [
            'domains' => collect($routes)->pluck(1)->unique()->values()->all(),
            'domain_routes' => array_map(fn (array $route): array => array_combine(['scheme', 'host', 'port', 'path', 'noindex'], $route), $routes),
        ];
    }

    /** @param  list<array{0: string, 1: string, 2: array<string, mixed>}>  $variables */
    private function createVariables(NodeWorkload $workload, string $prefix, array $variables): void
    {
        foreach ($variables as $index => [$key, $value, $attributes]) {
            $this->create(EnvironmentVariable::class, 'visual-fixture-env-'.$prefix.'-'.strtolower(str_replace('_', '-', $key)), [
                'key' => $key, 'value' => $value, 'resourceable_type' => NodeWorkload::class, 'resourceable_id' => $workload->id, 'version' => '4.0.0', 'order' => $index + 1,
                'is_preview' => false, 'is_runtime' => true, 'is_buildtime' => true, ...$attributes,
            ]);
        }
    }

    /** @param  array<string, mixed>  $attributes */
    private function createVolume(string $key, array $attributes): NodeVolume
    {
        return $this->create(NodeVolume::class, "visual-fixture-volume-{$key}", ['team_id' => self::TEAM_ID, ...$attributes]);
    }

    /**
     * The revision of the current settings, so the page shows no pending configuration change without a `$hash`.
     *
     * @param  array<string, mixed>  $configuration
     */
    private function createRevision(NodeWorkload $workload, string $key, string $image, array $configuration = [], ?string $hash = null): NodeWorkloadRevision
    {
        $configuration = $workload->withWorkloadSettings(['restart_policy' => 'unless-stopped', ...$configuration]);
        $environment = $workload->runtimeEnvironment();
        $secrets = $workload->runtimeSecrets();
        $files = array_column($workload->workloadFiles(), 'content_base64', 'path');

        return $this->create(NodeWorkloadRevision::class, "visual-fixture-revision-{$key}", [
            'node_workload_id' => $workload->id,
            'image' => $image,
            'configuration' => $configuration,
            'environment' => $environment,
            'secrets' => $secrets === [] ? null : $secrets,
            'file_contents' => $files === [] ? null : $files,
            'configuration_hash' => $hash ?? NodeWorkload::configurationHash($image, $configuration, $environment, $secrets),
        ]);
    }

    /** @param  array<string, mixed>  $attributes */
    private function createContainer(NodeWorkload $workload, NodeWorkloadRevision $revision, string $node, array $attributes = [], int $instance = 1): void
    {
        $name = 'coolify-'.$workload->setId($instance).'-main';
        $this->create(NodeContainer::class, "visual-fixture-container-{$workload->uuid}-{$instance}", [
            'node_id' => $this->nodes[$node]->id, 'node_workload_id' => $workload->id, 'node_workload_revision_id' => $revision->id,
            'runtime_id' => hash('sha256', $name), 'name' => $name, 'image' => $revision->image, 'state' => 'running', 'health_status' => null, 'restart_count' => 0, 'ports' => [],
            'labels' => ['coolify.managed' => 'true', 'coolify.workload' => $workload->setId($instance), 'coolify.revision' => $revision->uuid],
            'management_state' => 'managed', 'is_managed' => true, 'runtime_created_at' => self::CREATED_AT, 'runtime_started_at' => self::CREATED_AT, 'observed_at' => self::NEVER,
            ...$attributes,
        ]);
    }

    /**
     * @param  array{request?: array<string, mixed>, result?: array<string, mixed>, error?: string, requested_by_id?: ?int}  $attributes
     */
    private function createDeployment(string $key, NodeWorkload $workload, NodeWorkloadRevision $revision, string $node, int $minute, string $status, array $attributes = []): NodeOperation
    {
        return $this->createOperation($key, $node, 'workload.deploy.v1', $minute, $status, [
            'requested_by_id' => self::USER_ID,
            ...$attributes,
            'node_workload_id' => $workload->id,
            'node_workload_revision_id' => $revision->id,
            'request' => ['revision_uuid' => $revision->uuid, 'configuration_hash' => $revision->configuration_hash, 'pull_policy' => 'missing', 'instance' => 1, ...($attributes['request'] ?? [])],
            'result' => match ($status) {
                'succeeded' => [
                    'name' => 'coolify-'.$workload->setId((int) ($attributes['request']['instance'] ?? 1)).'-main', 'converged_by' => 'sentinel',
                    'sentinel_events' => $this->sentinelEvents($minute, 'healthy', ''),
                    ...($attributes['result'] ?? []),
                ],
                default => $attributes['result'] ?? null,
            },
        ]);
    }

    /** @return list<array{at: string, status: string, reason: string}> */
    private function sentinelEvents(int $minute, string $status, string $reason): array
    {
        return [
            ['at' => $this->at($minute, 5), 'status' => 'progressing', 'reason' => 'Sentinel deploys the revision.'],
            ['at' => $this->at($minute, 9), 'status' => 'progressing', 'reason' => 'Sentinel started the new container and waits until it is healthy.'],
            ['at' => $this->at($minute, 40), 'status' => $status, 'reason' => $reason],
        ];
    }

    /** @param  array<string, mixed>  $attributes */
    private function createOperation(string $key, string $node, string $commandType, int $minute, string $status, array $attributes = []): NodeOperation
    {
        $isFinal = in_array($status, ['succeeded', 'failed', 'timed_out', 'cancelled'], true);
        $wasSent = ! in_array($status, ['queued', 'cancelled'], true);

        return $this->create(NodeOperation::class, "visual-fixture-operation-{$key}", [
            'node_id' => $this->nodes[$node]->id,
            'command_type' => $commandType,
            'idempotency_key' => "visual-fixture:{$key}",
            'status' => $status,
            'attempt_count' => $wasSent ? 1 : 0,
            'request' => [],
            'dispatched_at' => $wasSent ? $this->at($minute, 2) : null,
            'started_at' => $wasSent && $status !== 'dispatched' ? $this->at($minute, 3) : null,
            'completed_at' => $isFinal ? $this->at($minute, 42) : null,
            'created_at' => $this->at($minute),
            // RecoverStaleOperations looks at the age of the last update.
            'updated_at' => $isFinal ? $this->at($minute, 42) : self::NEVER,
            ...$attributes,
        ]);
    }

    /** @param  array<string, mixed>  $attributes */
    private function createBuild(string $key, NodeWorkload $workload, int $minute, string $status, array $attributes = []): void
    {
        $uuid = "visual-fixture-build-{$key}";
        $isFinal = in_array($status, ['succeeded', 'failed', 'cancelled'], true);
        $build = $this->create(NodeBuild::class, $uuid, [
            'node_workload_id' => $workload->id,
            'node_id' => $status === 'queued' ? null : $this->nodes['ready']->id,
            'node_cluster_id' => $this->cluster->id,
            'requested_by_user_id' => self::USER_ID,
            'source_type' => $workload->source_type,
            'git_repository' => $workload->git_repository,
            'git_branch' => $workload->git_branch,
            'base_directory' => $workload->base_directory,
            'dockerfile_location' => $workload->dockerfile_location,
            'dockerfile' => $workload->dockerfile,
            'commit_sha' => $workload->buildsFromGit() ? self::COMMIT : null,
            'image' => $status === 'succeeded' ? $this->builtImage($workload, $uuid) : null,
            'image_digest' => $status === 'succeeded' ? self::DIGEST : null,
            'architecture' => 'amd64',
            'status' => $status,
            'started_at' => $status === 'queued' ? null : $this->at($minute, 1),
            'finished_at' => $isFinal ? $this->at($minute, 55) : null,
            'created_at' => $this->at($minute),
            'updated_at' => $isFinal ? $this->at($minute, 55) : self::NEVER,
            ...$attributes,
        ]);
        if ($status === 'queued') {
            return;
        }
        $lines = [
            '==> Building with Dockerfile',
            '#1 [internal] load build definition from Dockerfile',
            '#1 transferring dockerfile: 524B done',
            '#1 DONE 0.0s',
            '',
            '#2 [1/2] FROM docker.io/library/nginx:alpine',
            '#2 CACHED',
            ...match ($status) {
                'succeeded' => ['', '#3 exporting to docker image format', '#3 DONE 0.1s', '==> Built '.$this->builtImage($workload, $uuid)],
                'failed' => ['', '#3 [2/2] RUN npm ci', '#3 ERROR: process "/bin/sh -c npm ci" did not complete successfully: exit code: 1', 'error: failed to solve: exit code: 1'],
                default => [],
            },
        ];
        NodeBuildLogLine::query()->insert(array_map(
            fn (string $line, int $index): array => ['node_build_id' => $build->id, 'logged_at' => $this->at($minute, 2 + $index), 'line' => $line],
            $lines,
            array_keys($lines),
        ));
    }

    private function builtImage(NodeWorkload $workload, string $buildUuid): string
    {
        return "localhost/{$workload->uuid}:{$buildUuid}";
    }

    /**
     * @param  array<string, mixed>  $attributes
     * @param  list<array{0: string, 1: int, 2: ?int, 3: ?string}>  $executions  Status, minute, seconds, and output.
     */
    private function createTask(NodeWorkload $workload, string $key, array $attributes, array $executions): void
    {
        $task = $this->create(ScheduledTask::class, "visual-fixture-ctask-{$key}", ['team_id' => self::TEAM_ID, 'node_workload_id' => $workload->id, 'timeout' => 300, ...$attributes]);
        foreach ($executions as [$status, $minute, $seconds, $output]) {
            $finishedAt = $seconds === null ? null : $this->at($minute, $seconds);
            $this->create(ScheduledTaskExecution::class, "visual-fixture-ctask-{$key}-{$status}", [
                'scheduled_task_id' => $task->id, 'status' => $status, 'message' => $output, 'duration' => $seconds,
                'started_at' => $this->at($minute), 'finished_at' => $finishedAt, 'created_at' => $this->at($minute), 'updated_at' => $finishedAt ?? $this->at($minute),
            ]);
        }
    }

    private function createVolumeBackup(NodeVolume $volume, string $key, bool $enabled): void
    {
        $storageId = S3Storage::query()->where('uuid', 'visual-fixture-s3-aws')->value('id');
        $backup = $this->create(ScheduledVolumeBackup::class, "visual-fixture-cvolume-backup-{$key}", [
            'backupable_type' => NodeVolume::class, 'backupable_id' => $volume->id, 'team_id' => self::TEAM_ID, 's3_storage_id' => $storageId,
            'frequency' => $enabled ? self::LEAP_DAY : 'daily', 'enabled' => $enabled, 'save_s3' => true, 'disable_local_backup' => true, 'stop_during_backup' => true, 'timeout' => 3600,
        ]);
        foreach ([
            'failed' => ['message' => 'The upload to the S3 storage failed: access denied.', 'created_at' => $this->at(0), 'finished_at' => $this->at(0, 9)],
            'success' => ['message' => null, 'size' => 7_340_032, 'filename' => "/visual/volumes/{$key}-1767346200.tar.gz", 's3_uploaded' => true, 'sha256' => str_repeat('cd', 32), 'created_at' => $this->at(60), 'finished_at' => $this->at(60, 31)],
            'running' => ['message' => null, 'created_at' => $this->at(120), 'finished_at' => null],
        ] as $status => $execution) {
            $this->create(ScheduledVolumeBackupExecution::class, "visual-fixture-cvolume-execution-{$key}-{$status}", [
                ...$execution, 'scheduled_volume_backup_id' => $backup->id, 's3_storage_id' => $storageId, 'status' => $status, 'updated_at' => $execution['finished_at'] ?? $execution['created_at'],
            ]);
        }
    }

    /**
     * The certificate of a database, or the CA of the cluster without a workload.
     *
     * @param  list<string>  $names
     */
    private function createCertificate(?NodeWorkload $workload, string $commonName, array $names): void
    {
        $this->saveQuietly(new SslCertificate, [
            'ssl_certificate' => $this->fakePem('CERTIFICATE'),
            'ssl_private_key' => $this->fakePem('PRIVATE KEY'),
            'resource_type' => $workload === null ? null : NodeWorkload::class,
            'resource_id' => $workload?->id,
            'node_cluster_id' => $this->cluster->id,
            'common_name' => $commonName,
            'subject_alternative_names' => $names,
            'valid_until' => self::NEVER,
            'is_ca_certificate' => $workload === null,
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ]);
    }

    private function tag(NodeWorkload|NodeStack $resource): void
    {
        $tag = Tag::query()->firstOrCreate(['team_id' => self::TEAM_ID, 'name' => 'visual-fixture-cluster-tag']);
        $resource->tags()->syncWithoutDetaching([$tag->id]);
    }

    private function fakePem(string $label): string
    {
        return "-----BEGIN {$label}-----\n".chunk_split(str_repeat('VISUALFIXTURENOTAREALKEY', 8), 64, "\n")."-----END {$label}-----\n";
    }

    private function at(int $minute, int $second = 0): string
    {
        return Carbon::parse(self::HISTORY)->addMinutes($minute)->addSeconds($second)->toDateTimeString();
    }

    private static function isoNever(): string
    {
        return Carbon::parse(self::NEVER)->toIso8601String();
    }

    /**
     * Creates the record with its ID from before the reset and with the defaults of the database, without model events.
     *
     * @template TModel of Model
     *
     * @param  class-string<TModel>  $model
     * @param  array<string, mixed>  $attributes
     * @return TModel
     */
    private function create(string $model, string $uuid, array $attributes): Model
    {
        $previousId = $this->previousIds[$model][$uuid] ?? null;
        $record = new $model;
        $this->saveQuietly($record, [
            ...($previousId === null ? [] : ['id' => $previousId]),
            'uuid' => $uuid,
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
            ...$attributes,
        ]);

        return $record;
    }

    /** @param  array<string, mixed>  $attributes */
    private function saveQuietly(Model $record, array $attributes): void
    {
        $record->timestamps = false;
        $record->forceFill($attributes)->saveQuietly();
    }
}
