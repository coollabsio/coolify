<?php

namespace App\Support;

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\IntegrationToken;
use App\Models\RegistryCredential;

/**
 * The props of resources/js/inertia/components/security/SecurityLayout.svelte, the Svelte version of
 * components/security/settings-layout.blade.php (the frame of the Keys & Tokens pages).
 */
class SecurityLayout
{
    /**
     * @return array{securityLayout: array{searchItems: array<int, array<string, mixed>>}}
     */
    public static function props(): array
    {
        $user = auth()->user();
        $items = collect([
            ['label' => 'Private Keys', 'route' => 'security.private-key.index'],
            ['label' => 'API Tokens', 'route' => 'security.api-tokens'],
            $user?->can('viewAny', CloudProviderToken::class) ? ['label' => 'Cloud Tokens', 'route' => 'security.cloud-tokens'] : null,
            $user?->can('viewAny', IntegrationToken::class) ? ['label' => 'Integration Tokens', 'route' => 'security.integration-tokens'] : null,
            nodesEnabled() && $user?->can('viewAny', RegistryCredential::class) ? ['label' => 'Registry Credentials', 'route' => 'security.registry-credentials'] : null,
            $user?->can('viewAny', CloudInitScript::class) ? ['label' => 'Cloud-Init Scripts', 'route' => 'security.cloud-init-scripts'] : null,
        ])->filter()->values();

        return [
            'securityLayout' => [
                // [data-settings-search-items]: the "This page" scope of the command palette.
                'searchItems' => settingsSearchItems(['Keys & Tokens' => $items], []),
            ],
        ];
    }
}
