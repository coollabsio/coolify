<?php

namespace App\Actions\Search;

use App\Models\GithubApp;
use App\Models\User;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "new resource" items of the global search (type "new"): quick actions, applications, databases, and the
 * one-click services the user may create. The Livewire palette (Livewire\GlobalSearch) and its Svelte version
 * (Web\SearchController) use this action.
 */
class BuildCreatableItems
{
    use AsAction;

    /**
     * @return list<array<string, mixed>>
     */
    public function handle(User $user): array
    {
        $items = collect();

        // === Quick Actions Category ===

        // Project - can be created if user has createAnyResource permission
        if ($user->can('createAnyResource')) {
            $items->push([
                'name' => 'Project',
                'description' => 'Create a new project to organize your resources',
                'quickcommand' => '(type: new project)',
                'type' => 'project',
                'category' => 'Quick Actions',
                'component' => 'project.add-empty',
            ]);
        }

        // Server - can be created if user is admin or owner
        if ($user->isAdmin() || $user->isOwner()) {
            $items->push([
                'name' => 'Server',
                'description' => 'Add a new server to deploy your applications',
                'quickcommand' => '(type: new server)',
                'type' => 'server',
                'category' => 'Quick Actions',
                'component' => 'server.create',
            ]);
        }

        // Team - can be created by anyone (they become owner of new team)
        $items->push([
            'name' => 'Team',
            'description' => 'Create a new team to collaborate with others',
            'quickcommand' => '(type: new team)',
            'type' => 'team',
            'category' => 'Quick Actions',
            'component' => 'team.create',
        ]);

        // Storage - can be created if user is admin or owner
        if ($user->isAdmin() || $user->isOwner()) {
            $items->push([
                'name' => 'Storage',
                'description' => 'Add S3, SFTP, FTPS, or WebDAV storage for backups',
                'quickcommand' => '(type: new storage)',
                'type' => 'storage',
                'category' => 'Quick Actions',
                'component' => 'storage.create',
            ]);
        }

        // Private Key - can be created if user is admin or owner
        if ($user->isAdmin() || $user->isOwner()) {
            $items->push([
                'name' => 'Private Key',
                'description' => 'Add an SSH private key for server access',
                'quickcommand' => '(type: new private key)',
                'type' => 'private-key',
                'category' => 'Quick Actions',
                'component' => 'security.private-key.create',
            ]);
        }

        // GitHub Source - can be created if user can create a GitHub App
        if ($user->can('create', GithubApp::class)) {
            $items->push([
                'name' => 'GitHub App',
                'description' => 'Connect a GitHub app for source control',
                'quickcommand' => '(type: new github)',
                'type' => 'source',
                'category' => 'Quick Actions',
                'component' => 'source.github.create',
            ]);
        }

        // Canvas - deploy resources visually; can be used if user has createAnyResource permission
        if ($user->can('createAnyResource')) {
            $items->push([
                'name' => 'Canvas',
                'description' => 'Deploy resources visually on the deploy canvas',
                'quickcommand' => '(type: new canvas)',
                'type' => 'canvas',
                'category' => 'Quick Actions',
                'route' => 'deploy-canvas',
            ]);
        }

        // === Applications Category ===

        if ($user->can('createAnyResource')) {
            // Git-based applications
            $items->push([
                'name' => 'Public Git Repository',
                'description' => 'Deploy from any public Git repository',
                'quickcommand' => '(type: new public)',
                'type' => 'public',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            $items->push([
                'name' => 'Private Repository (GitHub App)',
                'description' => 'Deploy private repositories through GitHub Apps',
                'quickcommand' => '(type: new private github)',
                'type' => 'private-gh-app',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            $items->push([
                'name' => 'Private Repository (Gitea App)',
                'description' => 'Deploy private repositories through Gitea Apps',
                'quickcommand' => '(type: new private gitea)',
                'type' => 'private-gitea-app',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            $items->push([
                'name' => 'Private Repository (Deploy Key)',
                'description' => 'Deploy private repositories with a deploy key',
                'quickcommand' => '(type: new private deploy)',
                'type' => 'private-deploy-key',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            // Docker-based applications
            $items->push([
                'name' => 'Dockerfile',
                'description' => 'Deploy a simple Dockerfile without Git',
                'quickcommand' => '(type: new dockerfile)',
                'type' => 'dockerfile',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            $items->push([
                'name' => 'Docker Compose',
                'description' => 'Deploy complex applications with Docker Compose',
                'quickcommand' => '(type: new compose)',
                'type' => 'docker-compose-empty',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);

            $items->push([
                'name' => 'Docker Image',
                'description' => 'Deploy an existing Docker image from any registry',
                'quickcommand' => '(type: new image)',
                'type' => 'docker-image',
                'category' => 'Applications',
                'resourceType' => 'application',
            ]);
        }

        // === Databases Category ===

        if ($user->can('createAnyResource')) {
            $items->push([
                'name' => 'PostgreSQL',
                'description' => 'Robust, advanced open-source database',
                'quickcommand' => '(type: new postgresql)',
                'type' => 'postgresql',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/postgresql.svg'),
                'logo_dark' => versioned_logo_url('svgs/postgresql-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'MySQL',
                'description' => 'Popular open-source relational database',
                'quickcommand' => '(type: new mysql)',
                'type' => 'mysql',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/mysql.svg'),
                'logo_dark' => versioned_logo_url('svgs/mysql-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'MariaDB',
                'description' => 'Community-developed fork of MySQL',
                'quickcommand' => '(type: new mariadb)',
                'type' => 'mariadb',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/mariadb.svg'),
                'logo_dark' => versioned_logo_url('svgs/mariadb-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'Redis / Valkey',
                'description' => 'In-memory data structure store (Redis or Valkey)',
                'quickcommand' => '(type: new redis or new valkey)',
                'type' => 'redis',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/resources/redis-valkey.svg'),
                'logo_dark' => versioned_logo_url('svgs/resources/redis-valkey-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'KeyDB',
                'description' => 'High-performance Redis alternative',
                'quickcommand' => '(type: new keydb)',
                'type' => 'keydb',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/keydb.svg'),
                'logo_dark' => versioned_logo_url('svgs/keydb-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'Dragonfly',
                'description' => 'Modern in-memory datastore',
                'quickcommand' => '(type: new dragonfly)',
                'type' => 'dragonfly',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/dragonfly.svg'),
                'logo_dark' => versioned_logo_url('svgs/dragonfly-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'MongoDB',
                'description' => 'Document-oriented NoSQL database',
                'quickcommand' => '(type: new mongodb)',
                'type' => 'mongodb',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/mongodb.svg'),
                'logo_dark' => versioned_logo_url('svgs/mongodb-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'Clickhouse',
                'description' => 'Column-oriented database for analytics',
                'quickcommand' => '(type: new clickhouse)',
                'type' => 'clickhouse',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/clickhouse-icon.svg'),
                'logo_dark' => versioned_logo_url('svgs/clickhouse-icon-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'InfluxDB',
                'description' => 'Time series database for metrics and events',
                'quickcommand' => '(type: new influxdb)',
                'type' => 'influxdb',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/influxdb.svg'),
                'logo_dark' => versioned_logo_url('svgs/influxdb-dark.svg'),
                'resourceType' => 'database',
            ]);

            $items->push([
                'name' => 'SQLite',
                'description' => 'Lightweight file-based relational database',
                'quickcommand' => '(type: new sqlite)',
                'type' => 'sqlite',
                'category' => 'Databases',
                'logo' => versioned_logo_url('svgs/resources/sqlite.svg'),
                'logo_dark' => versioned_logo_url('svgs/resources/sqlite-dark.svg'),
                'resourceType' => 'database',
            ]);
        }

        return $items->merge(self::services($user))->values()->all();
    }

    /**
     * The one-click services, built once per request.
     *
     * @return list<array<string, mixed>>
     */
    public static function services(User $user): array
    {
        static $cachedServices = null;

        if (! $user->can('createAnyResource')) {
            return [];
        }

        if ($cachedServices !== null) {
            return $cachedServices;
        }

        $items = collect();

        foreach (get_service_templates() as $serviceKey => $service) {
            $items->push([
                'name' => str($serviceKey)->headline()->toString(),
                'description' => data_get($service, 'slogan', 'Deploy '.str($serviceKey)->headline()),
                'type' => 'one-click-service-'.$serviceKey,
                'category' => 'Services',
                'resourceType' => 'service',
            ] + service_logo_urls(data_get($service, 'logo')) + array_filter([
                'amd_only' => data_get($service, 'amd_only') ? true : null,
                'arm_only' => data_get($service, 'arm_only') ? true : null,
                'outdated' => data_get($service, 'outdated') ? true : null,
            ]));
        }

        $cachedServices = $items->toArray();

        return $cachedServices;
    }
}
