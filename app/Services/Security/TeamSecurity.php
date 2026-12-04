<?php

namespace App\Services\Security;

use App\Actions\Server\CheckUpdates;
use App\Enums\SecurityFindingSeverity;
use App\Models\PersonalAccessToken;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The security findings of a team, for the team Security page: its servers, its resources, and the team itself, most
 * severe first. Reads only stored data (settings, scan results, tokens, members); it runs nothing on a server.
 *
 * Each check is a method that returns its findings. Servers that were transferred to another instance are archives
 * and are not checked.
 *
 * @phpstan-type SecurityFinding array{key: string, severity: SecurityFindingSeverity, category: 'server'|'resource'|'team', title: string, detail: ?string, subject: string, subjectUrl: ?string, actionLabel: ?string, actionUrl: ?string}
 */
final class TeamSecurity
{
    /** Key prefix of the findings for images to update now. */
    private const UPDATE_NOW_KEY_PREFIX = 'resource-update-now-';

    /** A patch check older than this is out of date. */
    private const PATCH_CHECK_MAX_AGE_DAYS = 7;

    /** The most member names that the two-factor finding lists. */
    private const MAX_NAMES = 5;

    public const CATEGORIES = ['server' => 'Servers', 'resource' => 'Resources', 'team' => 'Team'];

    /**
     * @param  Collection<int, SecurityFinding>  $findings
     */
    private function __construct(public readonly Collection $findings) {}

    /**
     * @param  Collection<int, Model>|null  $updateNowResources  The resources of
     *                                                           `TeamVulnerabilities::updateNowResourceModels()`, when
     *                                                           the caller loaded them already.
     */
    public static function load(Team $team, ?Collection $updateNowResources = null): self
    {
        $servers = Server::query()
            ->where('team_id', $team->id)
            ->with(['settings', 'hostScan'])
            ->get()
            ->reject(fn (Server $server): bool => $server->isTransferredAway())
            ->values();

        $checks = [
            fn (): array => self::pendingUpdates($servers),
            fn (): array => self::patchCheckProblems($servers),
            fn (): array => self::automaticSecurityUpdatesOff($servers),
            fn (): array => self::hostVulnerabilities($servers),
            fn (): array => self::sshHostKey($servers),
            fn (): array => self::imageScanningOff($servers),
            fn (): array => self::imagesToUpdate($updateNowResources ?? TeamVulnerabilities::updateNowResourceModels($team->id)),
            fn (): array => self::publicDatabases($team),
            fn (): array => self::riskyApiTokens($team),
            fn (): array => self::membersWithoutTwoFactor($team),
        ];

        $findings = collect($checks)
            ->flatMap(fn (callable $check): array => $check())
            ->sort(fn (array $a, array $b): int => [$a['severity']->order(), mb_strtolower($a['subject']), $a['key']]
                <=> [$b['severity']->order(), mb_strtolower($b['subject']), $b['key']])
            ->values();

        return new self($findings);
    }

    /** The findings without the images to update now. The dashboard lists them through VulnerabilitiesCheck. */
    public function withoutImagesToUpdate(): self
    {
        return new self($this->findings
            ->reject(fn (array $finding): bool => str_starts_with($finding['key'], self::UPDATE_NOW_KEY_PREFIX))
            ->values());
    }

    /**
     * Updates that the last patch check found: security updates are High, other updates are Low.
     *
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function pendingUpdates(Collection $servers): array
    {
        $findings = [];
        foreach ($servers as $server) {
            $status = $server->settings?->patchStatus();
            if ($status === null || $status['error'] !== null || $status['updates'] === 0) {
                continue;
            }
            $security = $status['security'];
            $reboot = $status['reboot_required'] ? ' A reboot is required.' : '';
            $findings[] = self::finding(
                key: "server-updates-{$server->uuid}",
                severity: $security > 0 ? SecurityFindingSeverity::High : SecurityFindingSeverity::Low,
                category: 'server',
                title: $security > 0
                    ? self::count($security, 'security update').' pending'
                    : self::count($status['updates'], 'package update').' pending',
                detail: ($security > 0 ? self::count($status['updates'], 'update').' in total, checked ' : 'Checked ').$status['checked_at']->diffForHumans().'.'.$reboot,
                subject: $server->name,
                subjectUrl: self::serverUrl($server),
                actionLabel: 'Update packages',
                actionUrl: route('server.security.patches', ['server_uuid' => $server->uuid]),
            );
        }

        return $findings;
    }

    /**
     * A failed patch check, or none in the last 7 days. Servers that Coolify cannot reach are skipped: their check
     * cannot run, and the server list already shows them.
     *
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function patchCheckProblems(Collection $servers): array
    {
        $findings = [];
        foreach ($servers as $server) {
            // Server::isFunctional() also deletes the SSH mux file; this page only reads.
            if ($server->settings?->is_reachable !== true || $server->settings->is_usable !== true || $server->settings->force_disabled) {
                continue;
            }
            $status = $server->settings?->patchStatus();
            [$title, $detail] = match (true) {
                $status === null => ['Packages were never checked for updates', null],
                $status['error'] !== null => ['The patch check failed', str($status['error'])->limit(200)->toString()],
                $status['checked_at']->lt(now()->subDays(self::PATCH_CHECK_MAX_AGE_DAYS)) => ['Packages were not checked for updates in the last '.self::PATCH_CHECK_MAX_AGE_DAYS.' days', 'Last checked '.$status['checked_at']->diffForHumans().'.'],
                default => [null, null],
            };
            if ($title === null) {
                continue;
            }
            $findings[] = self::finding(
                key: "server-patch-check-{$server->uuid}",
                severity: SecurityFindingSeverity::Low,
                category: 'server',
                title: $title,
                detail: $detail,
                subject: $server->name,
                subjectUrl: self::serverUrl($server),
                actionLabel: 'Check now',
                actionUrl: route('server.security.patches', ['server_uuid' => $server->uuid]),
            );
        }

        return $findings;
    }

    /**
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function automaticSecurityUpdatesOff(Collection $servers): array
    {
        return $servers
            ->reject(fn (Server $server): bool => $server->settings?->is_auto_security_updates_enabled === true)
            ->map(fn (Server $server): array => self::finding(
                key: "server-auto-updates-{$server->uuid}",
                severity: SecurityFindingSeverity::Low,
                category: 'server',
                title: 'Automatic security updates are off',
                detail: null,
                subject: $server->name,
                subjectUrl: self::serverUrl($server),
                actionLabel: 'Turn on',
                actionUrl: route('server.security.patches', ['server_uuid' => $server->uuid]),
            ))
            ->values()
            ->all();
    }

    /**
     * Vulnerabilities in the OS packages that an update fixes, from the last host scan: critical ones are Critical,
     * high ones are High. Counted from the stored findings, without the kernels that the server does not run. A
     * truncated scan stores at most ServerHostScan::MAX_STORED_FINDINGS, so the count can be lower than the real one.
     *
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function hostVulnerabilities(Collection $servers): array
    {
        $findings = [];
        foreach ($servers as $server) {
            $scan = $server->hostScan;
            if ($scan === null || $scan->scanned_at === null) {
                continue;
            }
            $runningKernel = data_get($scan->summary, 'running_kernel');
            $fixable = ['critical' => 0, 'high' => 0];
            foreach ($scan->findingList() as $finding) {
                if ($finding->fixedIn === null || ! isset($fixable[$finding->severity])
                    || CheckUpdates::isOtherKernelPackage($finding->package, $finding->version, $runningKernel)) {
                    continue;
                }
                $fixable[$finding->severity]++;
            }
            foreach (['critical' => SecurityFindingSeverity::Critical, 'high' => SecurityFindingSeverity::High] as $level => $severity) {
                if ($fixable[$level] === 0) {
                    continue;
                }
                $findings[] = self::finding(
                    key: "server-host-{$level}-{$server->uuid}",
                    severity: $severity,
                    category: 'server',
                    title: self::count($fixable[$level], "{$level} vulnerability", "{$level} vulnerabilities").' in OS packages',
                    detail: 'A package update fixes '.($fixable[$level] === 1 ? 'it' : 'them').'. Scanned '.$scan->scanned_at->diffForHumans().'.',
                    subject: $server->name,
                    subjectUrl: self::serverUrl($server),
                    actionLabel: 'View',
                    actionUrl: route('server.security.vulnerabilities', ['server_uuid' => $server->uuid]).'#server-host-vulnerabilities-section',
                );
            }
        }

        return $findings;
    }

    /**
     * A host key that did not match the pinned key is High: Coolify may talk to another machine. A disabled host
     * key check is Medium.
     *
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function sshHostKey(Collection $servers): array
    {
        $findings = [];
        foreach ($servers as $server) {
            $settings = $server->settings;
            $finding = match (true) {
                filled($settings?->ssh_host_key_pending) => [SecurityFindingSeverity::High, 'The SSH host key changed', 'The server sent a host key that does not match the pinned key. Confirm the change only if you expected it.', 'Review'],
                $settings?->is_ssh_host_key_check_disabled === true => [SecurityFindingSeverity::Medium, 'The SSH host key check is off', 'Coolify connects to the server without checking its host key.', 'Turn on'],
                default => null,
            };
            if ($finding === null) {
                continue;
            }
            [$severity, $title, $detail, $actionLabel] = $finding;
            $findings[] = self::finding(
                key: "server-host-key-{$server->uuid}",
                severity: $severity,
                category: 'server',
                title: $title,
                detail: $detail,
                subject: $server->name,
                subjectUrl: self::serverUrl($server),
                actionLabel: $actionLabel,
                actionUrl: route('server.security', ['server_uuid' => $server->uuid]).'#server-host-key-section',
            );
        }

        return $findings;
    }

    /**
     * @param  Collection<int, Server>  $servers
     * @return list<SecurityFinding>
     */
    private static function imageScanningOff(Collection $servers): array
    {
        return $servers
            ->reject(fn (Server $server): bool => TeamVulnerabilities::scansImages($server))
            ->map(fn (Server $server): array => self::finding(
                key: "server-image-scan-{$server->uuid}",
                severity: SecurityFindingSeverity::Low,
                category: 'server',
                title: 'Image scanning is off',
                detail: 'Images on this server are not checked for vulnerabilities.',
                subject: $server->name,
                subjectUrl: self::serverUrl($server),
                actionLabel: 'Turn on',
                actionUrl: route('server.security.vulnerabilities', ['server_uuid' => $server->uuid]),
            ))
            ->values()
            ->all();
    }

    /**
     * Resources with an image that has a fixed vulnerability with an exploit signal (status "Update now").
     *
     * @param  Collection<int, Model>  $resources
     * @return list<SecurityFinding>
     */
    private static function imagesToUpdate(Collection $resources): array
    {
        return $resources
            ->map(fn (Model $resource): array => self::finding(
                key: self::UPDATE_NOW_KEY_PREFIX.$resource->getAttribute('uuid'),
                severity: SecurityFindingSeverity::High,
                category: 'resource',
                title: 'An image needs a security update now',
                detail: 'A vulnerability with a known exploit has a fix in a newer image.',
                subject: (string) $resource->getAttribute('name'),
                subjectUrl: TeamVulnerabilities::vulnerabilitiesUrl($resource),
                actionLabel: 'View',
                actionUrl: TeamVulnerabilities::vulnerabilitiesUrl($resource),
            ))
            ->values()
            ->all();
    }

    /**
     * Standalone databases and databases of services with a public port.
     *
     * @return list<SecurityFinding>
     */
    private static function publicDatabases(Team $team): array
    {
        $inTeam = fn (Builder $query): Builder => $query->whereRelation('environment.project', 'team_id', $team->id);

        $standalone = collect(STANDALONE_DATABASE_MODELS)
            ->flatMap(fn (string $class) => $inTeam($class::query()->where('is_public', true))->with('environment.project')->get())
            ->map(function (Model $database): array {
                $url = self::resourceUrl('project.database.configuration', $database, ['database_uuid' => $database->getAttribute('uuid')]);

                return self::publicDatabaseFinding($database, (string) $database->getAttribute('name'), $url);
            });

        $services = $inTeam(Service::query())
            ->whereHas('databases', fn (Builder $query) => $query->where('is_public', true))
            ->with(['environment.project', 'databases' => fn ($query) => $query->where('is_public', true)])
            ->get()
            ->flatMap(fn (Service $service) => $service->databases->map(function (Model $database) use ($service): array {
                $name = filled($database->getAttribute('human_name')) ? $database->getAttribute('human_name') : $database->getAttribute('name');
                $url = self::resourceUrl('project.service.index', $service, ['service_uuid' => $service->uuid, 'stack_service_uuid' => $database->getAttribute('uuid')]);

                return self::publicDatabaseFinding($database, "{$name} in {$service->name}", $url);
            }));

        return $standalone->concat($services)->values()->all();
    }

    /**
     * @return SecurityFinding
     */
    private static function publicDatabaseFinding(Model $database, string $subject, ?string $url): array
    {
        $port = $database->getAttribute('public_port');

        return self::finding(
            key: 'resource-public-port-'.$database->getAttribute('uuid'),
            severity: SecurityFindingSeverity::Medium,
            category: 'resource',
            title: 'The database is configured with a public port',
            detail: filled($port) ? "Port {$port} is published on the server. A firewall can still block it." : null,
            subject: $subject,
            subjectUrl: $url,
            actionLabel: 'Review',
            actionUrl: $url,
        );
    }

    /**
     * API tokens of the team with the `root` ability or without an expiry date. Expired tokens are skipped. A paused
     * token stays in the list, because it gets its access again when it is resumed. Only the owner sees a token on the
     * API tokens page, so only the tokens of the user get a link.
     *
     * @return list<SecurityFinding>
     */
    private static function riskyApiTokens(Team $team): array
    {
        return PersonalAccessToken::query()
            ->where('team_id', $team->id)
            ->where(fn (Builder $query) => $query->whereNull('expires_at')->orWhere('expires_at', '>', now()))
            ->with('tokenable')
            ->get(['id', 'tokenable_type', 'tokenable_id', 'name', 'abilities', 'expires_at', 'paused_at'])
            ->map(function (PersonalAccessToken $token): ?array {
                $root = in_array('root', $token->abilities ?? [], true);
                $noExpiry = $token->expires_at === null;
                if (! $root && ! $noExpiry) {
                    return null;
                }
                $owner = $token->tokenable instanceof User ? $token->tokenable : null;
                $isOwn = $owner !== null && $owner->id === auth()->id();
                $detail = trim(($token->isPaused() ? 'It is paused, and gets its access again when it is resumed. ' : '').($isOwn ? '' : 'Only its owner can change it.'));

                return self::finding(
                    key: "team-token-{$token->id}",
                    severity: SecurityFindingSeverity::Low,
                    category: 'team',
                    title: match (true) {
                        $root && $noExpiry => 'An API token has root access and never expires',
                        $root => 'An API token has root access',
                        default => 'An API token never expires',
                    },
                    detail: $detail === '' ? null : $detail,
                    subject: $token->name.' ('.($owner?->name ?? 'deleted user').')',
                    subjectUrl: null,
                    actionLabel: $isOwn ? 'Review' : null,
                    actionUrl: $isOwn ? route('security.api-tokens') : null,
                );
            })
            ->filter()
            ->values()
            ->all();
    }

    /**
     * @return list<SecurityFinding>
     */
    private static function membersWithoutTwoFactor(Team $team): array
    {
        $members = $team->members()->whereNull('two_factor_confirmed_at')->orderBy('name')->get(['users.id', 'users.name']);
        if ($members->isEmpty()) {
            return [];
        }
        $names = $members->take(self::MAX_NAMES)->pluck('name')->implode(', ');
        $more = $members->count() > self::MAX_NAMES ? ' and '.($members->count() - self::MAX_NAMES).' more' : '';

        return [self::finding(
            key: 'team-two-factor',
            severity: SecurityFindingSeverity::Low,
            category: 'team',
            title: self::count($members->count(), 'member has', 'members have').' no two-factor authentication',
            detail: $names.$more.'.',
            subject: $team->name,
            subjectUrl: route('team.index'),
            actionLabel: 'View members',
            actionUrl: route('team.member.index'),
        )];
    }

    /**
     * @param  'server'|'resource'|'team'  $category
     * @return SecurityFinding
     */
    private static function finding(string $key, SecurityFindingSeverity $severity, string $category, string $title, ?string $detail, string $subject, ?string $subjectUrl, ?string $actionLabel, ?string $actionUrl): array
    {
        return compact('key', 'severity', 'category', 'title', 'detail', 'subject', 'subjectUrl', 'actionLabel', 'actionUrl');
    }

    private static function serverUrl(Server $server): string
    {
        return route('server.show', ['server_uuid' => $server->uuid]);
    }

    /**
     * A page of a resource. Null when its environment or project is gone.
     *
     * @param  array<string, string>  $parameters
     */
    private static function resourceUrl(string $name, Model $resource, array $parameters): ?string
    {
        $environment = $resource->getAttribute('environment');
        if (! $environment?->project) {
            return null;
        }

        return route($name, ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid, ...$parameters]);
    }

    /**
     * "1 security update", "3 security updates".
     */
    private static function count(int $count, string $singular, ?string $plural = null): string
    {
        return $count.' '.($count === 1 ? $singular : ($plural ?? $singular.'s'));
    }
}
