<?php

namespace App\Mcp\Tools;

use App\Models\Application;
use Laravel\Mcp\Server\Tools\Annotations\IsDestructive;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly(false)]
#[IsDestructive]
class ManageApplication extends RestActionTool
{
    protected string $name = 'manage_application';

    protected string $description = 'Update, delete, clone, or move an application of the authenticated team, or add or remove an additional server destination. Requires write ability, and delete ability for delete; instant_deploy, manual webhook secrets, a new Compose path, clone_volumes, and remove_server also need deploy. Same validation and permissions as the REST API.';

    protected function actions(): array
    {
        return [
            'update' => ['method' => 'PATCH', 'path' => 'applications/{uuid}', 'ability' => 'write', 'description' => 'update application settings (data: same fields as the REST update, e.g. name, domains, git_branch, ports_exposes, build_command, is_container_label_readonly_enabled, include_coolify_default_variables, is_image_scan_enabled, traefik_certificate_resolver (null = server setting, "none" = no resolver); instant_deploy, manual_webhook_secret_*, and a new docker_compose_location or base_directory of a Git-based Docker Compose application need deploy ability)'],
            'delete' => ['method' => 'DELETE', 'path' => 'applications/{uuid}', 'ability' => 'delete', 'confirm' => true, 'description' => 'delete the application and its containers (data: delete_volumes, delete_connected_networks, delete_configurations, docker_cleanup)'],
            'clone' => ['method' => 'POST', 'path' => 'applications/{uuid}/clone', 'ability' => 'write', 'description' => 'clone the application to a destination of the team (data: destination_uuid, name, clone_volumes; clone_volumes needs deploy ability)'],
            'move' => ['method' => 'POST', 'path' => 'applications/{uuid}/move', 'ability' => 'write', 'confirm' => true, 'description' => 'move the application to another environment of the team (data: environment_uuid)'],
            'add_server' => ['method' => 'POST', 'path' => 'applications/{uuid}/destinations', 'ability' => 'write', 'description' => 'attach an additional destination on another server (data: destination_uuid)'],
            'remove_server' => ['method' => 'DELETE', 'path' => 'applications/{uuid}/destinations/{destination_uuid}', 'ability' => 'delete', 'confirm' => true, 'description' => 'stop the application on an additional server and detach its destination; needs delete and deploy ability'],
        ];
    }

    protected function callRestApi(string $method, string $path, array $pathParams = [], array $body = []): array
    {
        // MCP hides embedded credentials even from tokens that can read them through REST.
        if ($method === 'PATCH' && isset($pathParams['uuid']) && is_string($body['git_repository'] ?? null)) {
            $stored = Application::ownedByCurrentTeamAPI(request()->user()->currentAccessToken()->team_id)
                ->where('uuid', $pathParams['uuid'])
                ->value('git_repository');

            if ($body['git_repository'] !== $stored && $body['git_repository'] === gitUrlWithoutCredentials($stored)) {
                unset($body['git_repository']);
            }
        }

        return parent::callRestApi($method, $path, $pathParams, $body);
    }

    protected function pathParams(): array
    {
        return [
            'uuid' => 'Application UUID.',
            'destination_uuid' => 'Destination UUID to detach (remove_server only).',
        ];
    }

    protected function dataDescription(): string
    {
        return 'Request body, same fields as the REST API. update: application fields; delete: delete_volumes, delete_connected_networks, delete_configurations, docker_cleanup; clone: destination_uuid, name, clone_volumes; move: environment_uuid; add_server: destination_uuid.';
    }
}
