<?php

namespace App\Actions\ApiToken;

use App\Enums\AccessLevel;
use App\Enums\AccessScope;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use Illuminate\Validation\Rule;
use Laravel\Sanctum\PersonalAccessToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Checks that the user may give a token the validated permissions and scopes, and returns them in the stored form.
 * Never trusts what the page showed: it checks the current user's access in the team again. Livewire\Security\ApiTokens
 * and Web\Security\ApiTokenController validate with rules() and messages() first.
 */
class ResolveApiTokenAccess
{
    use AsAction;

    /**
     * Expiry choices in days. The labels are those of the "Expires in" listbox.
     */
    public const EXPIRATION_OPTIONS = [
        7 => '7 days',
        30 => '30 days',
        60 => '60 days',
        90 => '90 days',
        365 => '1 year',
    ];

    /**
     * Expiry choice in the edit form that keeps the current expiry date.
     */
    public const KEEP_EXPIRY = 'keep';

    /**
     * @return array<string, mixed>
     */
    public static function rules(bool $editing = false): array
    {
        $expiryChoices = array_keys(self::EXPIRATION_OPTIONS);
        if ($editing) {
            $expiryChoices[] = self::KEEP_EXPIRY;
        }

        return [
            'description' => 'required|min:3|max:255',
            'expiresInDays' => ['nullable', Rule::in($expiryChoices)],
            'permissions' => 'required|array|min:1',
            'permissions.*' => ['required', 'string', Rule::in(['read', 'read:sensitive', 'write', 'write:sensitive', 'deploy', 'delete', 'root', 'terminal'])],
            'scopeMode' => ['required', Rule::in(['team', 'selected'])],
            'selectedScopes' => ['exclude_unless:scopeMode,selected', 'required', 'array', 'min:1'],
            'selectedScopes.*' => ['string', 'regex:/^(project|environment|resource|server):[A-Za-z0-9_-]+$/'],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'selectedScopes.required' => 'Select at least one project, environment, resource, or server.',
        ];
    }

    /**
     * @param  list<string>  $permissions  the validated permissions
     * @param  list<string>  $selectedScopes  the selected scopes without the covered ones (ListApiTokenScopes::withoutCoveredScopes())
     * @return array{permissions: list<string>, scopes: list<array{scope: string, uuid: string}>|null}
     *
     * @throws \Exception with the message for the user
     */
    public function handle(User $user, int $teamId, array $permissions, string $scopeMode, array $selectedScopes): array
    {
        $permissions = array_values($permissions);
        sort($permissions);
        $scopes = $scopeMode === 'selected' ? $this->parseSelectedScopes($user, $selectedScopes, $teamId) : null;

        if (in_array('write:sensitive', $permissions, true) && ! $user->isAdminOfTeam($teamId)) {
            throw new \Exception('You do not have permission to give tokens write:sensitive permissions.');
        }
        if (in_array('terminal', $permissions, true)) {
            if (! $user->isAdminOfTeam($teamId)) {
                throw new \Exception('You do not have permission to give tokens terminal permissions.');
            }
            if ($permissions !== ['terminal']) {
                throw new \Exception('A terminal token must have only the terminal permission.');
            }
        }
        $levels = AccessLevel::parseMany($permissions);
        $grants = $scopes === null
            ? [Grant::team($levels)]
            : array_map(fn (Grant $scope) => new Grant($scope->scope, $scope->uuid, $levels), $scopes);
        if (! app(AccessResolver::class)->userHolds($user, $teamId, $grants)) {
            throw new \Exception('A token cannot have more access than you have. Choose fewer permissions or narrower projects, environments, resources, or servers.');
        }

        return [
            'permissions' => $permissions,
            'scopes' => $scopes === null ? null : array_map(fn (Grant $scope) => ['scope' => $scope->scope->value, 'uuid' => $scope->uuid], $scopes),
        ];
    }

    /**
     * @param  list<string>  $selectedScopes
     * @return list<Grant> scopes without levels; a token's levels are its abilities
     */
    private function parseSelectedScopes(User $user, array $selectedScopes, int $teamId): array
    {
        $resolver = app(AccessResolver::class);
        $scopes = [];
        foreach (array_unique($selectedScopes) as $selected) {
            [$scope, $uuid] = explode(':', $selected, 2);
            $grant = new Grant(AccessScope::from($scope), $uuid, []);
            if ($grant->scope === AccessScope::Server && ! $resolver->coversWholeTeam($user, $teamId)) {
                throw new \Exception('Only users with access to the whole team can limit a token to servers.');
            }
            $layer = $resolver->resolve($teamId, [new Grant($grant->scope, $uuid, [AccessLevel::Read])]);
            $existsInTeam = match ($grant->scope) {
                AccessScope::Project => $layer->visibleProjectIds() !== [],
                AccessScope::Environment => $layer->fullEnvironmentIds() !== [],
                AccessScope::Resource => $layer->resourceUuids() !== [],
                AccessScope::Server => $layer->serverUuids() !== [],
                AccessScope::Team => false,
            };
            if (! $existsInTeam) {
                throw new \Exception('A selected project, environment, resource, or server does not exist in this team.');
            }
            $scopes[] = $grant;
        }

        return $scopes;
    }

    /**
     * The edit form values of a token. The browser fills the edit modal with them, so opening it needs no request.
     *
     * @return array{id: int, description: string, permissions: list<string>, scopeMode: string, selectedScopes: list<string>, expiresInDays: string, keepLabel: string}
     */
    public static function valuesOf(PersonalAccessToken $token): array
    {
        $permissions = $token->abilities ?? ['read'];
        sort($permissions);
        $currentExpiry = $token->expires_at?->format('Y-m-d') ?? 'Never';

        return [
            'id' => $token->id,
            'description' => $token->name,
            'permissions' => $permissions,
            'scopeMode' => $token->scopes === null ? 'team' : 'selected',
            'selectedScopes' => array_map(fn (Grant $scope) => "{$scope->scope->value}:{$scope->uuid}", Grant::listFrom($token->scopes)),
            'expiresInDays' => self::KEEP_EXPIRY,
            'keepLabel' => 'Keep current ('.($token->expires_at?->isPast() ? 'expired '.$currentExpiry : $currentExpiry).')',
        ];
    }
}
