<?php

namespace App\Services\ImageScan;

use App\Enums\AccessLevel;
use App\Enums\ImageScanGateMode;
use App\Enums\ImageScanOnError;
use App\Jobs\RefreshImageScanSummariesJob;
use App\Models\Application;
use App\Models\ImageScan;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Services\Access\AccessResolver;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;

/**
 * The scan rules and ignores of one level (instance, team, server, application, database, or service): the logic of
 * the Livewire ScanSettings component and of its Svelte version (Web\ImageScan\ScanSettingsController). The scope is
 * loaded and authorized again for every request.
 *
 * A null value inherits from the level above. Databases and services have no rules of their own: their scope lists
 * only their ignores (a service with the ignores of its applications and databases).
 */
final class ScanSettingsScope
{
    public const SCOPES = ['instance', 'team', 'server', 'application', 'database', 'service'];

    /** Scopes that only list their ignores. */
    private const IGNORE_ONLY_SCOPES = ['database', 'service'];

    private const LEVEL_NAMES = ['instance' => 'Coolify', 'team' => 'team', 'server' => 'server'];

    /** Rule property (Livewire name) => policy column. */
    public const RULE_FIELDS = ['gateMode' => 'gate_mode', 'onScanError' => 'on_scan_error', 'countMedium' => 'count_medium'];

    public function __construct(public readonly string $scopeType, public readonly ?string $scopeUuid)
    {
        abort_unless(in_array($scopeType, self::SCOPES, true), 404);
    }

    /**
     * Loads the scope and checks that the user may see it. Null is the instance level.
     */
    public function load(): ?Model
    {
        $user = auth()->user();
        abort_unless($user !== null, 403);

        if ($this->scopeType === 'instance') {
            abort_unless(isInstanceAdmin(), 403);

            return null;
        }

        $scope = match ($this->scopeType) {
            'team' => ctype_digit((string) $this->scopeUuid) ? Team::query()->find((int) $this->scopeUuid) : null,
            'server' => Server::query()->where('uuid', (string) $this->scopeUuid)->first(),
            'application' => Application::query()->where('uuid', (string) $this->scopeUuid)->first(),
            // Found only within the user's teams.
            'database', 'service' => ResourceScans::find($this->scopeType, (string) $this->scopeUuid, $user->teams->pluck('id')->all()),
        };
        $teamId = $this->teamIdOf($scope);
        abort_unless($teamId !== null && $user->teams->contains('id', $teamId), 404);

        if ($this->isResourceScope($scope)) {
            Gate::authorize('view', $scope);
        } else {
            abort_unless(app(AccessResolver::class)->coversWholeTeam($user, $teamId), 404);
        }

        return $scope;
    }

    public function isIgnoreOnly(): bool
    {
        return in_array($this->scopeType, self::IGNORE_ONLY_SCOPES, true);
    }

    /**
     * The values of the fields when the page opens: rule property => option value ('' inherits).
     *
     * @return array{gateMode: string, onScanError: string, countMedium: string, appScanEnabled: string, buildsByTeam: string, scanNewServers: string}
     */
    public function values(?Model $scope): array
    {
        $values = ['gateMode' => '', 'onScanError' => '', 'countMedium' => '', 'appScanEnabled' => '1', 'buildsByTeam' => '', 'scanNewServers' => '0'];
        if ($this->isIgnoreOnly()) {
            return $values;
        }

        $policy = ImageScanPolicyResolver::forScope($scope);
        $values['gateMode'] = $policy->gate_mode?->value ?? '';
        $values['onScanError'] = $policy->on_scan_error?->value ?? '';
        $values['countMedium'] = self::boolToOption($policy->count_medium);

        if ($scope instanceof Application) {
            $values['appScanEnabled'] = self::boolToOption((bool) $scope->settings?->is_image_scan_enabled);
            $values['buildsByTeam'] = self::boolToOption($scope->settings?->image_builds_by_team);
        }
        if ($scope instanceof Team) {
            $values['scanNewServers'] = self::boolToOption((bool) $scope->scan_images_on_new_servers);
        }

        return $values;
    }

    /**
     * The validation rules of a rule field (gate_mode, on_scan_error, count_medium). The instance level has no
     * level above, so it needs a value.
     *
     * @return list<mixed>
     */
    public function ruleValidation(string $column, ?Model $scope): array
    {
        $rules = ImageScanPolicy::validationRules()[$column];
        if ($scope === null) {
            $rules = ['required', ...array_filter($rules, fn ($rule) => $rule !== 'nullable')];
        }

        return array_values($rules);
    }

    /**
     * Saves a validated rule value. Returns the refusal message and the stored value when the rule cannot change:
     * Block deploys of an app whose scan is off.
     *
     * @return array{error: string, value: string}|null
     */
    public function saveRule(?Model $scope, string $column, ?string $value): ?array
    {
        $policy = ImageScanPolicyResolver::forScope($scope);
        if ($column === 'gate_mode' && $scope instanceof Application && ! $scope->settings?->is_image_scan_enabled) {
            return ['error' => 'Turn on the scan for this app first.', 'value' => $policy->gate_mode?->value ?? ''];
        }

        $value = $value === '' || $value === null ? null : $value;
        $policy->{$column} = $column === 'count_medium' ? self::optionToBool($value) : $value;
        $policy->save();
        if ($column === 'count_medium') {
            $this->refreshStatuses($scope);
        }
        $this->audit($scope, $column);

        return null;
    }

    public function saveAppScanEnabled(Application $application, string $value): void
    {
        $application->settings->is_image_scan_enabled = $value === '1';
        $application->settings->save();
        $this->audit($application, 'is_image_scan_enabled');
    }

    public function saveBuildsByTeam(Application $application, ?string $value): void
    {
        $application->settings->image_builds_by_team = self::optionToBool($value);
        $application->settings->save();
        $this->audit($application, 'image_builds_by_team');
    }

    public function saveScanNewServers(Team $team, string $value): void
    {
        $team->scan_images_on_new_servers = $value === '1';
        $team->save();
        $this->audit($team, 'scan_images_on_new_servers');
    }

    /**
     * Removes an ignore of this level. On a resource page only the ignores of that resource (for a service: of its
     * applications and databases); team-wide ignores are removed on the team settings.
     */
    public function removeIgnore(?Model $scope, string $uuid): void
    {
        $ignore = match (true) {
            $scope instanceof Team => ImageScanIgnore::query()
                ->where('team_id', $scope->id)
                ->whereNull('resource_id'),
            $this->isResourceScope($scope) => $this->resourceIgnores($scope),
            default => null,
        };
        $ignore = $ignore?->where('uuid', $uuid)->first();
        abort_unless($ignore instanceof ImageScanIgnore, 404);
        $this->authorizeEdit($scope);

        $ignore->delete();
        if ($ignore->resource_id === null) {
            RefreshImageScanSummariesJob::dispatch((int) $ignore->team_id);
        } elseif ($this->isResourceScope($scope)) {
            ResourceScans::refreshSummaries(ResourceScans::current($scope));
        }
        auditLog('ui.image_scan.ignore_removed', [
            'team_id' => $ignore->team_id,
            'scope' => $this->scopeType,
            'scope_uuid' => $this->scopeUuid,
            'vulnerability_id' => $ignore->vulnerability_id,
            'package' => $ignore->package,
        ]);
    }

    public function authorizeEdit(?Model $scope): void
    {
        match (true) {
            $scope === null => abort_unless(isInstanceAdmin(), 403),
            $scope instanceof Team => abort_unless($this->canEditTeam($scope), 403),
            default => Gate::authorize('update', $scope),
        };
    }

    public function canEdit(?Model $scope): bool
    {
        return match (true) {
            $scope === null => isInstanceAdmin(),
            $scope instanceof Team => $this->canEditTeam($scope),
            default => auth()->user()->can('update', $scope),
        };
    }

    /**
     * The data of the view: the options, the inherit labels, and the ignores (models; see ignoreRows() for JSON).
     *
     * @return array<string, mixed>
     */
    public function viewData(?Model $scope): array
    {
        $ignores = $this->ignores($scope);

        return [
            'canEdit' => $this->canEdit($scope),
            'inheritLabels' => $this->inheritLabels($scope),
            'gateModeOptions' => collect(ImageScanGateMode::cases())
                ->map(fn (ImageScanGateMode $mode) => array_filter(['value' => $mode->value, 'label' => $mode->label(), 'description' => $mode->description()], fn ($value) => $value !== null))
                ->all(),
            'onScanErrorOptions' => collect(ImageScanOnError::cases())
                ->map(fn (ImageScanOnError $option) => ['value' => $option->value, 'label' => $option->label()])
                ->all(),
            'countMediumOptions' => [['value' => '1', 'label' => 'Yes'], ['value' => '0', 'label' => 'No']],
            'appScanOn' => $scope instanceof Application ? (bool) $scope->settings?->is_image_scan_enabled : true,
            'isDockerImage' => $scope instanceof Application && $scope->build_pack === 'dockerimage',
            'showsIgnores' => $scope instanceof Team || $this->isResourceScope($scope),
            'showsTeamSettingsLink' => $this->showsTeamSettingsLink($scope),
            'ignores' => $ignores,
            'ownerNames' => $this->ownerNames($scope, $ignores),
        ];
    }

    /**
     * The ignores of viewData() as JSON rows, in the columns of the ignores table.
     *
     * @param  Collection<int, ImageScanIgnore>  $ignores
     * @param  array<string, string>  $ownerNames
     * @return list<array{uuid: string, vulnerabilityId: ?string, package: ?string, reason: string, expires: string, setFor: string, isTeamWide: bool}>
     */
    public static function ignoreRows(Collection $ignores, array $ownerNames): array
    {
        return $ignores->map(fn (ImageScanIgnore $ignore): array => [
            'uuid' => (string) $ignore->uuid,
            'vulnerabilityId' => $ignore->vulnerability_id,
            'package' => $ignore->package,
            'reason' => (string) $ignore->reason,
            'expires' => $ignore->expires_at?->format('Y-m-d') ?? 'Never',
            'setFor' => $ignore->resource_id === null ? 'All team resources' : ($ownerNames[$ignore->uuid] ?? 'This resource'),
            'isTeamWide' => $ignore->resource_id === null,
        ])->values()->all();
    }

    /**
     * An application, database, or service: a resource with its own Security page.
     */
    public function isResourceScope(?Model $scope): bool
    {
        return $scope instanceof Application || ($scope !== null && $this->isIgnoreOnly());
    }

    public function teamIdOf(?Model $scope): ?int
    {
        return match (true) {
            $scope instanceof Team => $scope->id,
            $scope instanceof Server => $scope->team_id,
            $scope !== null && method_exists($scope, 'team') => $scope->team()?->id,
            default => null,
        };
    }

    /**
     * Writes the stored statuses again after "Count medium problems" changed: of the app now, of the team of a team
     * or server in a job, and of every team with scans for the instance.
     */
    private function refreshStatuses(?Model $scope): void
    {
        if ($scope instanceof Application) {
            ResourceScans::refreshSummaries(ResourceScans::current($scope));

            return;
        }

        $teamIds = $scope === null
            ? Server::query()->whereIn('id', ImageScan::query()->select('server_id'))->distinct()->pluck('team_id')->all()
            : [$this->teamIdOf($scope)];
        foreach (array_filter($teamIds, fn ($teamId): bool => $teamId !== null) as $teamId) {
            RefreshImageScanSummariesJob::dispatch((int) $teamId);
        }
    }

    /**
     * The ignores of a resource: of an application or database itself, of the applications and databases of a service
     * (the Security page sets them there), and of the service.
     *
     * @return Builder<ImageScanIgnore>
     */
    private function resourceIgnores(Model $scope): Builder
    {
        $owners = $scope instanceof Service ? ResourceScans::owners($scope)->push($scope) : collect([$scope]);

        return ImageScanIgnore::query()
            ->where('team_id', $this->teamIdOf($scope))
            ->where(fn (Builder $query) => $owners->each(fn (Model $owner) => $query->orWhere(fn (Builder $query) => $query
                ->where('resource_type', $owner->getMorphClass())
                ->where('resource_id', $owner->getKey()))));
    }

    /**
     * Team scan settings apply to every resource of the team, so they need team-wide write.
     */
    private function canEditTeam(Team $team): bool
    {
        return app(AccessResolver::class)->allowsTeamWide(auth()->user(), AccessLevel::Write, $team->id);
    }

    private function audit(?Model $scope, string $field): void
    {
        auditLog('ui.image_scan.settings_updated', [
            'team_id' => $this->teamIdOf($scope),
            'scope' => $this->scopeType,
            'scope_uuid' => $this->scopeUuid,
            'changed_fields' => [$field],
        ]);
    }

    private static function boolToOption(?bool $value): string
    {
        return match ($value) {
            true => '1',
            false => '0',
            null => '',
        };
    }

    private static function optionToBool(?string $value): ?bool
    {
        return match ($value) {
            '1' => true,
            '0' => false,
            default => null,
        };
    }

    /**
     * @return array<string, string>|null Inherit option label per rule field, null for the instance level.
     */
    private function inheritLabels(?Model $scope): ?array
    {
        if ($scope === null || $this->isIgnoreOnly()) {
            return null;
        }

        $inherited = ImageScanPolicyResolver::inheritedFor($scope);
        $label = fn (string $field, string $valueLabel) => 'Use '.self::LEVEL_NAMES[$inherited[$field]['source']].' default ('.$valueLabel.')';

        return [
            'gate_mode' => $label('gate_mode', $inherited['gate_mode']['value']->label()),
            'on_scan_error' => $label('on_scan_error', $inherited['on_scan_error']['value']->label()),
            'count_medium' => $label('count_medium', $inherited['count_medium']['value'] ? 'Yes' : 'No'),
        ];
    }

    /**
     * @return Collection<int, ImageScanIgnore>
     */
    private function ignores(?Model $scope): Collection
    {
        return match (true) {
            $scope instanceof Team => ImageScanIgnore::query()
                ->where('team_id', $scope->id)
                ->whereNull('resource_id')
                ->latest()
                ->get(),
            $this->isResourceScope($scope) => ImageScanIgnore::query()
                ->where('team_id', $this->teamIdOf($scope))
                ->where(fn (Builder $query) => $query
                    ->whereNull('resource_id')
                    ->orWhereIn('id', $this->resourceIgnores($scope)->select('id')))
                ->orderByRaw('resource_id is null')
                ->latest()
                ->get(),
            default => collect(),
        };
    }

    /**
     * For a service: the name of the application or database each ignore was set for.
     *
     * @param  Collection<int, ImageScanIgnore>  $ignores
     * @return array<string, string> By ignore uuid.
     */
    private function ownerNames(?Model $scope, Collection $ignores): array
    {
        if (! $scope instanceof Service) {
            return [];
        }

        $names = ResourceScans::owners($scope)->mapWithKeys(fn (Model $owner): array => [
            $owner->getMorphClass().':'.$owner->getKey() => (string) ($owner->getAttribute('human_name') ?: $owner->getAttribute('name')),
        ]);

        return $ignores
            ->filter(fn (ImageScanIgnore $ignore): bool => $ignore->resource_id !== null && $names->has($ignore->resource_type.':'.$ignore->resource_id))
            ->mapWithKeys(fn (ImageScanIgnore $ignore): array => [(string) $ignore->uuid => $names->get($ignore->resource_type.':'.$ignore->resource_id)])
            ->all();
    }

    /**
     * The team settings page opens the session team, so the link is shown only when that is the team of the
     * resource and the user can open team-wide pages.
     */
    private function showsTeamSettingsLink(?Model $scope): bool
    {
        $teamId = $this->isResourceScope($scope) ? $this->teamIdOf($scope) : null;

        return $teamId !== null
            && currentTeam()?->id === $teamId
            && app(AccessResolver::class)->coversWholeTeam(auth()->user(), $teamId);
    }
}
