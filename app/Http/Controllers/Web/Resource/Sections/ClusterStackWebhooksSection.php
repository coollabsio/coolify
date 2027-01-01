<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The Webhooks page of a cluster stack (livewire/project/cluster-stack/partials/webhooks.blade.php):
 * components/resource/sections/ClusterStackWebhooks.svelte.
 */
class ClusterStackWebhooksSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-stack.webhooks'];
    }

    public static function component(): string
    {
        return 'ClusterStackWebhooks';
    }

    public static function props(Model $resource, Request $request): array
    {
        return [
            'deployWebhook' => url('/api/v1/cluster-stacks/'.$resource->uuid.'/deploy'),
            'hasGitSource' => $resource->hasGitSource(),
        ];
    }
}
