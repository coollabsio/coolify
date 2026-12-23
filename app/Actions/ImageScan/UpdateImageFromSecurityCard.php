<?php

namespace App\Actions\ImageScan;

use App\Models\Service;
use App\Models\User;
use App\Services\ImageScan\ImageUpdateRefused;
use App\Services\ImageScan\ResourceFindings;
use App\Services\ImageScan\SecurityAction;
use App\Services\ImageScan\SecurityCard;
use App\Services\ImageScan\SecurityStatus;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The update buttons of the Security main card: updates the image to a candidate of an action (handle), or runs a
 * merged service update with every image of the action in one change and one restart (handleMerged). The action is
 * looked up again in the current status. Returns the toast as the arguments of a Livewire dispatch.
 */
class UpdateImageFromSecurityCard
{
    use AsAction;

    /**
     * @param  string|null  $ownerUuid  On a service page: the application or database whose scan offers the candidate.
     * @return array{0: string, 1: string}
     */
    public function handle(ResourceFindings $findings, string $candidateRef, ?string $ownerUuid, User $user): array
    {
        $resource = $findings->resource;
        Gate::forUser($user)->authorize('update', $resource);

        $target = $resource;
        if ($resource instanceof Service) {
            $target = $findings->owners()->first(fn (Model $owner): bool => filled($ownerUuid) && $owner->getAttribute('uuid') === $ownerUuid);
            abort_unless($target instanceof Model, 404);
        }

        $refusal = self::refusal(collect(SecurityStatus::forResource($resource)->actions)->first(
            fn (SecurityAction $action): bool => $action->ref === $candidateRef
                || collect($action->parts)->contains(fn (array $part): bool => $part['ref'] === $candidateRef),
        ));
        if ($refusal !== null) {
            return ['error', $refusal];
        }

        return self::start(fn () => UpdateResourceImage::run($target, $candidateRef, $user), $findings);
    }

    /**
     * @return array{0: string, 1: string}
     */
    public function handleMerged(ResourceFindings $findings, string $actionKey, User $user): array
    {
        $resource = $findings->resource;
        Gate::forUser($user)->authorize('update', $resource);
        abort_unless($resource instanceof Service, 404);

        $action = collect(SecurityStatus::forResource($resource)->actions)
            ->first(fn (SecurityAction $action): bool => $action->parts !== [] && SecurityCard::key($action) === $actionKey);
        $refusal = self::refusal($action);
        if ($refusal !== null) {
            return ['error', $refusal];
        }

        $owners = $findings->owners();
        $parts = [];
        foreach ($action->parts as $part) {
            $owner = $owners->first(fn (Model $owner): bool => $owner->getMorphClass() === $part['owner_type'] && (string) $owner->getKey() === (string) $part['owner_id']);
            abort_unless($owner instanceof Model && is_string($part['ref']), 404);
            $parts[] = ['owner' => $owner, 'ref' => $part['ref']];
        }

        return self::start(fn () => UpdateResourceImage::make()->handleParts($resource, $parts, $user), $findings);
    }

    /**
     * @return array{0: string, 1: string}
     */
    private static function start(\Closure $update, ResourceFindings $findings): array
    {
        try {
            $update();
        } catch (ImageUpdateRefused $e) {
            return ['error', $e->getMessage()];
        } catch (AuthorizationException|HttpExceptionInterface $e) {
            throw $e;
        } catch (Throwable $e) {
            report($e);

            return ['error', 'The update could not start.'];
        }

        $findings->forget();

        return ['success', 'Update started.'];
    }

    /**
     * Why the page does not run an update: it is no longer an action of the current status, or the action has no
     * button (Coolify's own resources, a server another Coolify instance manages, an image set in a compose file).
     */
    private static function refusal(?SecurityAction $action): ?string
    {
        return match (true) {
            ! $action instanceof SecurityAction => 'This update is no longer offered. Reload the page.',
            ! $action->button => 'Coolify cannot run this update. Follow the steps on this page instead.',
            default => null,
        };
    }
}
