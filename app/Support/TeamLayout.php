<?php

namespace App\Support;

use App\Models\Team;
use App\Models\User;

/**
 * The `teamLayout` prop of the Svelte team pages (components/team/TeamLayout.svelte), like
 * components/team/settings-layout.blade.php: the team pages for the "This page" scope of the command palette. The
 * pages themselves are in the Team submenu of the main sidebar (App\Support\Navigation).
 */
class TeamLayout
{
    /**
     * @return array{searchItems: list<array{label: string, breadcrumb: string, search_text: string, href: string, navigate: bool}>}
     */
    public static function props(User $user, Team $team): array
    {
        $items = array_values(array_filter([
            ['label' => 'General', 'route' => 'team.index'],
            ['label' => 'Members', 'route' => 'team.member.index'],
            $user->isAdminOfTeam($team->id) ? ['label' => 'Audit log', 'route' => 'team.audit-log'] : null,
            ['label' => 'Image Scanning', 'route' => 'team.image-scanning'],
            isInstanceAdmin() ? ['label' => 'Admin View', 'route' => 'team.admin-view'] : null,
            $user->can('delete', $team) ? ['label' => 'Danger Zone', 'route' => 'team.danger-zone'] : null,
        ]));

        return ['searchItems' => settingsSearchItems(['Team' => $items], [])];
    }
}
