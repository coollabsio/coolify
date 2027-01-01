<?php

namespace App\Support;

/**
 * The page menu of the Svelte cluster and Node pages (components/cluster/PageMenu.svelte), from the menu items of
 * ClusterLayout and NodeLayout.
 */
final class ClusterPageMenu
{
    /**
     * An item has `key` (the activeMenu value), `label`, `icon`, `group`, and `route` (a page of this menu: it can be
     * starred and searched) or `href` (a link to another page), or `disabled`. Optional: `visible`, `navigate`,
     * `warning`, `upgrade`.
     *
     * @param  list<array<string, mixed>>  $items
     * @param  array<string, string>  $routeParameters
     * @return array{menu: list<array{group: string, items: list<array<string, mixed>>}>, searchItems: list<array<string, mixed>>}
     */
    public static function props(array $items, array $routeParameters): array
    {
        $groups = collect($items)
            ->filter(fn (array $item): bool => $item['visible'] ?? true)
            ->groupBy('group');

        return [
            'menu' => $groups->map(fn ($groupItems, string $group): array => [
                'group' => $group,
                'items' => $groupItems->map(fn (array $item): array => [
                    'key' => $item['key'],
                    'label' => $item['label'],
                    'icon' => $item['icon'],
                    // The route name: the key of a star (components/starred-menu).
                    'route' => $item['route'] ?? null,
                    'href' => isset($item['route']) ? route($item['route'], $routeParameters, absolute: false) : ($item['href'] ?? null),
                    'disabled' => $item['disabled'] ?? false,
                    'navigate' => $item['navigate'] ?? true,
                    'warning' => $item['warning'] ?? false,
                    'upgrade' => $item['upgrade'] ?? false,
                ])->values()->all(),
            ])->values()->all(),
            // The command palette ("This page") covers only the pages of this menu.
            'searchItems' => settingsSearchItems(
                $groups->map(fn ($groupItems) => $groupItems->filter(fn (array $item): bool => isset($item['route']))->values())
                    ->filter(fn ($groupItems): bool => $groupItems->isNotEmpty()),
                $routeParameters,
            ),
        ];
    }
}
