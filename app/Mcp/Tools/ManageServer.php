<?php

namespace App\Mcp\Tools;

use Laravel\Mcp\Server\Tools\Annotations\IsDestructive;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly(false)]
#[IsDestructive]
class ManageServer extends RestActionTool
{
    protected string $name = 'manage_server';

    protected string $description = 'Add, update, delete, or validate a server of the authenticated team, restore its previous IP, and read or change its Sentinel settings. Requires write ability, and delete ability for delete; changing proxy_type, deleting with force or delete_from_provider, validating with install, and update_sentinel also need deploy. get_sentinel needs read. Same validation and permissions as the REST API.';

    protected function actions(): array
    {
        return [
            'create' => ['method' => 'POST', 'path' => 'servers', 'ability' => 'write', 'description' => 'add a server (data: ip, private_key_uuid, name, description, port, user, server_role, proxy_type, instant_validate)'],
            'update' => ['method' => 'PATCH', 'path' => 'servers/{uuid}', 'ability' => 'write', 'description' => 'update a server (data: name, description, ip, port, user, private_key_uuid, validate_private_key (default true tests the connection with a new key), server_role, proxy_type, concurrent_builds, dynamic_timeout, deployment_queue_limit, connection_timeout, is_terminal_enabled, server_disk_usage_*, wildcard_domain, server_timezone, backup_compression_cpu_percentage; changing proxy_type needs deploy ability)'],
            'delete' => ['method' => 'DELETE', 'path' => 'servers/{uuid}', 'ability' => 'delete', 'confirm' => true, 'description' => 'delete a server without resources (the Coolify host cannot be deleted)'],
            'validate' => ['method' => 'POST', 'path' => 'servers/{uuid}/validate', 'ability' => 'write', 'description' => 'start a server validation (data: install=true also installs Docker and needs deploy ability)'],
            'get_sentinel' => ['method' => 'GET', 'path' => 'servers/{uuid}/sentinel', 'ability' => 'read', 'description' => 'Sentinel and metrics settings of a server'],
            'update_sentinel' => ['method' => 'PATCH', 'path' => 'servers/{uuid}/sentinel', 'ability' => 'write', 'description' => 'change Sentinel settings, needs deploy ability too (data: is_build_server_sentinel_enabled turns Sentinel on or off on a build server, is_metrics_enabled, is_sentinel_debug_enabled, sentinel_metrics_refresh_rate_seconds, sentinel_metrics_history_days, sentinel_push_interval_seconds, sentinel_custom_url, traffic_*, is_geoip_enabled, geoip_refresh_days, traffic_ip_mode)'],
            'restore_previous_ip' => ['method' => 'POST', 'path' => 'servers/{uuid}/previous-ip/restore', 'ability' => 'write', 'description' => 'put back the IP that Coolify replaced with a placeholder because the server stayed unreachable, then start a server validation'],
        ];
    }

    protected function pathParams(): array
    {
        return [
            'uuid' => 'Server UUID (not needed for create).',
        ];
    }

    protected function dataDescription(): string
    {
        return 'Request body, same fields as the REST API: name, description, ip, port, user, private_key_uuid, server_role (deployment|build|both), proxy_type, instant_validate, install (validate only); for update_sentinel the fields of PATCH /servers/{uuid}/sentinel.';
    }
}
