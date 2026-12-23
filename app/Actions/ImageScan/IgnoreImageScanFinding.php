<?php

namespace App\Actions\ImageScan;

use App\Enums\AccessLevel;
use App\Jobs\RefreshImageScanSummariesJob;
use App\Models\ImageScanIgnore;
use App\Models\Service;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\ResourceFindings;
use App\Services\ImageScan\ResourceScans;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Ignores a vulnerability ID or all vulnerabilities of a package, for the resource (or, on a service page, the
 * application or database the finding belongs to) or for every resource of the team. Throws a ValidationException
 * for invalid input; the caller shows its first message as an error toast.
 */
class IgnoreImageScanFinding
{
    use AsAction;

    /**
     * @param  string  $kind  vulnerability|package
     * @param  string  $scope  resource|team
     * @param  string  $expires  30|90|never (days)
     * @param  string|null  $ownerUuid  On a service page: the application or database the finding belongs to.
     *
     * @throws ValidationException
     */
    public function handle(ResourceFindings $findings, string $target, string $kind, string $scope, string $expires, string $reason, ?string $ownerUuid, User $user): ImageScanIgnore
    {
        $resource = $findings->resource;
        Gate::forUser($user)->authorize('update', $resource);
        $teamId = $resource->team()?->id;
        abort_unless($teamId !== null, 404);

        if ($scope === 'team') {
            abort_unless(app(AccessResolver::class)->allowsTeamWide($user, AccessLevel::Write, $teamId), 403);
        }

        $package = $kind === 'package' ? (preg_replace('/\p{Cc}/u', '', $target) ?? '') : null;
        $data = [
            'kind' => $kind,
            'scope' => $scope,
            'expires' => $expires,
            'vulnerability_id' => $kind === 'vulnerability' ? $target : null,
            'package' => $package,
            'reason' => trim($reason),
        ];
        Validator::make($data, [
            ...ImageScanIgnore::validationRules(),
            'kind' => ['required', 'in:vulnerability,package'],
            'scope' => ['required', 'in:resource,team'],
            'expires' => ['required', 'in:'.implode(',', ResourceFindings::EXPIRES)],
        ])->validate();

        $owner = $resource instanceof Service
            ? $findings->owners()->first(fn (Model $owner): bool => $ownerUuid !== null && $owner->getAttribute('uuid') === $ownerUuid)
            : $resource;
        abort_unless($owner instanceof Model, 404);

        $matching = $findings->ownerFindings($owner, $kind, $kind === 'package' ? (string) $package : $target);
        if ($matching === []) {
            Validator::make([], [])->after(fn ($validator) => $validator->errors()
                ->add($kind === 'package' ? 'package' : 'vulnerability_id', 'This is not in the scan results.'))->validate();
        }

        // Spec 15.2: an ignore of a problem with an exploit signal expires after at most 90 days.
        if ($expires === 'never' && collect($matching)->contains(fn (Finding $finding): bool => ResourceFindings::hasExploitSignal($finding))) {
            Validator::make([], [])->after(fn ($validator) => $validator->errors()
                ->add('expires', 'Attackers are using or are likely to use this problem, so its ignore must expire. Choose 30 or 90 days.'))->validate();
        }

        $ignore = ImageScanIgnore::query()->create([
            'team_id' => $teamId,
            'resource_type' => $scope === 'resource' ? $owner->getMorphClass() : null,
            'resource_id' => $scope === 'resource' ? $owner->getKey() : null,
            'vulnerability_id' => $data['vulnerability_id'],
            'package' => $data['package'],
            'reason' => $data['reason'],
            'expires_at' => $expires === 'never' ? null : now()->addDays((int) $expires),
            'created_by' => $user->id,
        ]);

        $findings->forgetRows();
        ResourceScans::refreshSummaries($findings->currentScans());
        if ($scope === 'team') {
            RefreshImageScanSummariesJob::dispatch($teamId);
        }

        auditLog('ui.image_scan.ignore_added', [
            'team_id' => $teamId,
            'resource_type' => $ignore->resource_type,
            'resource_uuid' => $scope === 'resource' ? $owner->getAttribute('uuid') : null,
            'vulnerability_id' => $ignore->vulnerability_id,
            'package' => $ignore->package,
            'expires_at' => $ignore->expires_at?->toIso8601String(),
        ]);

        return $ignore;
    }
}
