<?php

namespace App\Jobs;

use App\Actions\Node\CleanupNodeImages;
use App\Actions\Sentinel\FetchFluxNodeInformation;
use App\Models\Node;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Http\Client\RequestException;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;

class RefreshNodeInformationJob implements ShouldBeUnique, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public int $tries = 1;

    public int $timeout = 30;

    public function __construct(public int $nodeId) {}

    public function uniqueId(): string
    {
        return (string) $this->nodeId;
    }

    public function handle(): void
    {
        $node = Node::query()->where('is_usable', true)->find($this->nodeId);
        if ($node === null || ! $node->hasRecentFluxHeartbeat()) {
            return;
        }

        try {
            FetchFluxNodeInformation::run($node);
        } catch (RequestException $exception) {
            // 503/504: the Node went offline after the heartbeat check. The next scheduled refresh tries again.
            if (in_array($exception->response->status(), [503, 504], true)) {
                return;
            }
            throw $exception;
        }
        // The disk threshold of the image cleanup (decision 0027), like v4 `docker_cleanup_threshold`.
        rescue(fn () => CleanupNodeImages::startWhenAboveThreshold($node->refresh()), report: false);
    }
}
