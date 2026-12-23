<?php

namespace App\Actions\ImageScan;

use App\Jobs\ScanResourceImagesJob;
use App\Models\Application;
use App\Models\Server;
use App\Models\User;
use App\Services\ImageScan\ImageScanPolicyResolver;
use App\Services\ImageScan\ResourceFindings;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\RateLimiter;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Scan now" of the Security page of a resource: queues a scan of the images the resource runs, at most once a
 * minute per resource. Returns the toast as the arguments of a Livewire dispatch (type, message).
 */
class StartResourceImageScan
{
    use AsAction;

    /**
     * @return array{0: string, 1: string}
     */
    public function handle(ResourceFindings $findings, User $user): array
    {
        $resource = $findings->resource;
        Gate::forUser($user)->authorize('update', $resource);

        if ($findings->progress() !== null) {
            return ['error', 'A scan is already running.'];
        }

        $policy = ImageScanPolicyResolver::for($resource);
        if ($policy->scanServer instanceof Server && $policy->scanServer->isTransferredAway()) {
            return ['error', 'Another Coolify instance manages this server now.'];
        }

        if (! $policy->scanEnabled) {
            return ['error', 'Image scanning is off for this resource.'];
        }

        $imageRefs = [];
        if ($resource instanceof Application) {
            $imageRefs = ResourceFindings::applicationImageRefs($resource);
            if ($imageRefs === []) {
                return ['error', 'Deploy the app first.'];
            }
        }

        $started = RateLimiter::attempt(
            "image-scan-now:{$resource->getMorphClass()}:{$resource->getKey()}",
            1,
            function () use ($resource, $imageRefs): void {
                // Marked first: a sync queue runs the job inside dispatch().
                ScanResourceImagesJob::markQueued($resource, $imageRefs);
                ScanResourceImagesJob::dispatch($resource, null, $imageRefs, pullWhenMissing: true);
            },
            60,
        );

        if (! $started) {
            return ['error', 'A scan started less than a minute ago. Try again later.'];
        }

        auditLog('ui.image_scan.scan_now', [
            'team_id' => $resource->team()?->id,
            'resource_type' => $resource->getMorphClass(),
            'resource_uuid' => (string) $resource->getAttribute('uuid'),
        ]);

        return ['success', 'Scan started'];
    }
}
