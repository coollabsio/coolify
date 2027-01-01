<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Models\NodeStack;
use App\Support\ClusterStackData;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The Deployment Logs page of a cluster stack (livewire/project/cluster-stack/partials/deployments.blade.php):
 * components/resource/sections/ClusterStackDeployments.svelte.
 */
class ClusterStackDeploymentsSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-stack.deployments'];
    }

    public static function component(): string
    {
        return 'ClusterStackDeployments';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        return [
            'pollInterval' => 10000,
            'deployments' => array_map(fn (array $deployment): array => [
                ...$deployment,
                'status' => ucfirst($deployment['status']),
                // The page has no form, so a text that changes with the poll resets nothing.
                'createdAt' => $deployment['createdAt']?->diffForHumans(),
            ], ClusterStackData::deployments($resource)),
        ];
    }
}
