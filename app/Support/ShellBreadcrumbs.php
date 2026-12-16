<?php

namespace App\Support;

use App\Models\S3Storage;
use Illuminate\Http\Request;

/**
 * The top bar breadcrumb of the Svelte shell (shared as the `breadcrumbs` Inertia prop), after the
 * team switcher. It follows components/top-breadcrumb.blade.php for the pages that have a Svelte
 * version. A page can replace it with its own `breadcrumbs` prop of the same shape.
 *
 * @phpstan-type Switcher array{title: string, label: string, uuid: string|null, items: list<array{label: string, uuid: string|null, href: string, active: bool}>, status: array{ok: bool, okText: string, failText: string, failTone: 'error'|'warning', event: string|null}|null}
 */
final class ShellBreadcrumbs
{
    /**
     * @return array{context: array{label: string, href: string}|null, switchers: list<Switcher>}
     */
    public static function forRequest(Request $request): array
    {
        $switchers = [];

        $storageUuid = $request->route('storage_uuid');
        if (is_string($storageUuid) && currentTeam()) {
            $storages = S3Storage::ownedByCurrentTeam()->orderBy('name')->get();
            $current = $storages->firstWhere('uuid', $storageUuid);
            if ($current) {
                $switchers[] = [
                    'title' => 'Storage',
                    'label' => $current->name,
                    'uuid' => $current->uuid,
                    'items' => $storages->map(fn (S3Storage $storage): array => [
                        'label' => $storage->name,
                        'uuid' => $storage->uuid,
                        'href' => route('storage.show', ['storage_uuid' => $storage->uuid]),
                        'active' => $storage->uuid === $current->uuid,
                    ])->values()->all(),
                    // Storage pages send storage-status-changed ({isUsable}) after a connection test.
                    'status' => [
                        'ok' => (bool) $current->is_usable,
                        'okText' => 'Connected',
                        'failText' => 'Not usable',
                        'failTone' => 'error',
                        'event' => 'storage-status-changed',
                    ],
                ];
            }
        }

        return ['context' => self::context($request), 'switchers' => $switchers];
    }

    /**
     * The section of a top-level page ("/ Storage"). The Blade breadcrumb hides it on project pages.
     *
     * @return array{label: string, href: string}|null
     */
    private static function context(Request $request): ?array
    {
        if ($request->route('project_uuid')) {
            return null;
        }

        [$label, $routeName] = match (true) {
            $request->routeIs('dashboard') => ['Dashboard', 'dashboard'],
            $request->routeIs('project.index', 'project.canvas.index') => ['Projects', 'project.index'],
            $request->routeIs('terminal') => ['Terminal', 'terminal'],
            $request->routeIs('server.*') => ['Servers', 'server.index'],
            $request->routeIs('source.*') => ['Sources', 'source.all'],
            $request->routeIs('destination.*') => ['Destinations', 'destination.index'],
            $request->routeIs('registries.*') => ['Registries', 'registries.index'],
            $request->routeIs('storage.*') => ['Storage', 'storage.index'],
            $request->routeIs('shared-variables.*') => ['Shared Variables', 'shared-variables.index'],
            $request->routeIs('team.*') => ['Team', 'team.index'],
            $request->routeIs('notifications.*') => ['Notifications', 'notifications.email'],
            $request->routeIs('security.*') => ['Keys & Tokens', 'security.private-key.index'],
            $request->routeIs('tags.*') => ['Tags', 'tags.show'],
            $request->routeIs('settings.*') => ['Settings', 'settings.index'],
            $request->routeIs('profile*') => ['Profile', 'profile'],
            $request->routeIs('admin.*') => ['Admin', 'admin.index'],
            default => [null, null],
        };

        return $label ? ['label' => $label, 'href' => route($routeName)] : null;
    }
}
