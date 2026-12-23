<?php

namespace App\Actions\Shared;

use App\Models\Application;
use App\Models\Service;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\GetLogs::instantSave() and its Svelte endpoint (Web\Resource\ResourceLogsController):
 * remembers whether the runtime log viewer shows timestamps. An application keeps it in its settings, a service in
 * the service application or database of the container. Databases do not keep it. The caller checks `update`.
 */
class SaveLogTimestamps
{
    use AsAction;

    public function handle(Model $resource, ?string $container, bool $showTimeStamps): void
    {
        if ($resource->getMorphClass() === Application::class) {
            $resource->settings->is_include_timestamps = $showTimeStamps;
            $resource->settings->save();
        }
        if ($resource->getMorphClass() === Service::class) {
            $serviceName = str($container)->beforeLast('-')->value();
            $subType = $resource->applications()->where('name', $serviceName)->first();
            if ($subType) {
                $subType->is_include_timestamps = $showTimeStamps;
                $subType->save();
            } else {
                $subType = $resource->databases()->where('name', $serviceName)->first();
                if ($subType) {
                    $subType->is_include_timestamps = $showTimeStamps;
                    $subType->save();
                }
            }
        }
    }
}
