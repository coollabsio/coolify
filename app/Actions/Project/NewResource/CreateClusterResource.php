<?php

namespace App\Actions\Project\NewResource;

use App\Actions\Node\CreateClusterDatabaseWorkload;
use App\Actions\Node\CreateClusterStack;
use App\Enums\NodeDatabaseType;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\User;
use App\Rules\DockerImageFormat;
use App\Services\NodeStack\NodeStackCompose;
use App\Support\ClusterTargets;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Creates the database or one-click service that the "New resource" page shows for a cluster target.
 * Livewire\Project\Resource\Create and its Svelte version (Web\Project\ResourceCreateController) use this action.
 */
class CreateClusterResource
{
    use AsAction;

    /**
     * Checks the type, the image, and the target before the page shows the pending resource, so an unknown or foreign
     * target fails on the page load. Returns false for a type that the page does not create itself (a form, or
     * PostgreSQL without an image: the picker asks for it).
     */
    public static function canCreate(string $type, Project $project, Environment $environment, string $target, ?string $databaseImage): bool
    {
        $databaseType = NodeDatabaseType::tryFrom($type);
        if ($databaseType !== null) {
            if ($databaseType === NodeDatabaseType::POSTGRESQL && ! $databaseImage) {
                return false;
            }
            Gate::authorize('create', [NodeWorkload::class, $environment]);
            Validator::make(['image' => $databaseImage], ['image' => ['nullable', 'string', 'max:255', new DockerImageFormat]])->validate();
        } elseif (str_starts_with($type, 'one-click-service-')) {
            Gate::authorize('create', [NodeStack::class, $environment]);
            self::template($type);
        } else {
            return false;
        }
        ClusterTargets::resolve($project, $target);

        return true;
    }

    /**
     * Creates the resource without a deployment. The caller has run canCreate().
     *
     * @param  string  $target  `cluster:<uuid>` or `node:<uuid>`
     * @param  bool  $spread  Each service of a stack runs on the least loaded server of the cluster.
     * @return array{created: NodeWorkload|NodeStack|null, error: array{title: string, message: string}|null}
     */
    public function handle(string $type, Project $project, Environment $environment, string $target, bool $spread, ?string $databaseImage, User $user): array
    {
        abort_unless((int) $environment->project_id === (int) $project->id, 403);
        [$cluster, $targetNode] = ClusterTargets::resolve($project, $target);
        $databaseType = NodeDatabaseType::tryFrom($type);
        if ($databaseType !== null) {
            Gate::forUser($user)->authorize('create', [NodeWorkload::class, $environment]);
            try {
                return ['created' => CreateClusterDatabaseWorkload::run($project, $environment, $cluster, $databaseType, $user, $targetNode, $databaseImage), 'error' => null];
            } catch (RuntimeException $exception) {
                return ['created' => null, 'error' => ['title' => 'The database could not be created', 'message' => $exception->getMessage()]];
            }
        }
        Gate::forUser($user)->authorize('create', [NodeStack::class, $environment]);
        ['key' => $template, 'compose' => $compose] = self::template($type);
        try {
            return ['created' => CreateClusterStack::run($project, $environment, $cluster, $compose, $user, $targetNode, template: $template, spread: $targetNode === null && $spread), 'error' => null];
        } catch (RuntimeException|ValidationException $exception) {
            return ['created' => null, 'error' => ['title' => 'The stack could not be created', 'message' => $exception->getMessage()]];
        }
    }

    /**
     * The page of a created cluster resource: the route name and its parameters.
     *
     * @return array{0: string, 1: array<string, string>}
     */
    public static function createdRoute(Project $project, Environment $environment, NodeWorkload|NodeStack $created): array
    {
        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];

        return $created instanceof NodeStack
            ? ['project.cluster-stack.show', [...$parameters, 'stack_uuid' => $created->uuid]]
            : ['project.cluster-application.show', [...$parameters, 'workload_uuid' => $created->uuid]];
    }

    /** @return array{key: string, compose: string} The one-click service template, or a 404. */
    private static function template(string $type): array
    {
        $templates = get_service_templates();
        $key = (string) resolve_service_template_key(str($type)->after('one-click-service-')->value(), $templates);
        $compose = NodeStackCompose::templateCompose($key, $templates);
        abort_if($compose === null, 404);

        return ['key' => $key, 'compose' => $compose];
    }
}
