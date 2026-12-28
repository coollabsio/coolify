<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\ApiToken\ChangeApiToken;
use App\Actions\ApiToken\CreateTrustedPublisher;
use App\Actions\ApiToken\ListApiTokenScopes;
use App\Actions\ApiToken\ResolveApiTokenAccess;
use App\Actions\ApiToken\SaveApiToken;
use App\Http\Controllers\Controller;
use App\Models\TrustedPublisher;
use App\Services\Access\AccessResolver;
use App\Support\SecurityLayout;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Laravel\Sanctum\PersonalAccessToken;

/**
 * The Svelte (Inertia) version of the API token page (Livewire\Security\ApiTokens).
 *
 * The page never gets a token value. "Create token" and "Roll" answer with the new plain text value as JSON, once;
 * the browser keeps it only in the "Copy your token" dialog.
 */
class ApiTokenController extends Controller
{
    public function index(): Response
    {
        $user = auth()->user();
        $teamId = currentTeam()->id;
        $scopeOptions = ListApiTokenScopes::run($user, $teamId);
        $scopeLabels = ListApiTokenScopes::labels($scopeOptions);
        // Tokens of trusted publishers live for minutes; Livewire lists them only as a count on their publisher.
        $tokens = $user->tokens()->where('team_id', $teamId)->whereNull('trusted_publisher_id')->latest()->get();
        $search = collect(ListApiTokenScopes::searchIndex($tokens, $scopeLabels))->pluck('search', 'id');
        $settings = instanceSettings();

        return Inertia::render('Security/ApiTokens', [
            'title' => 'API Tokens | Coolify',
            ...SecurityLayout::props(),
            // components/api-disabled-callout.blade.php
            'apiDisabled' => $settings->is_api_enabled ? null : [
                'isInstanceAdmin' => isInstanceAdmin(),
                'settingsUrl' => route('settings.advanced', absolute: false),
            ],
            'canCreate' => Gate::allows('create', PersonalAccessToken::class),
            'canUse' => [
                'root' => $user->can('useRootPermissions', PersonalAccessToken::class),
                'write' => $user->can('useWritePermissions', PersonalAccessToken::class),
                'deploy' => $user->can('useDeployPermissions', PersonalAccessToken::class),
                'terminal' => $user->can('useTerminalPermissions', PersonalAccessToken::class),
                'sensitive' => $user->can('useSensitivePermissions', PersonalAccessToken::class),
                'delete' => $user->can('useDeletePermissions', PersonalAccessToken::class),
                'teamScope' => app(AccessResolver::class)->coversWholeTeam($user, $teamId),
            ],
            'expirationOptions' => collect(ResolveApiTokenAccess::EXPIRATION_OPTIONS)
                ->map(fn (string $label, int $days): array => ['value' => (string) $days, 'label' => $label])
                ->values()
                ->push(['value' => '', 'label' => 'Never'])
                ->all(),
            'scopeOptions' => $scopeOptions,
            'scopeLabels' => (object) $scopeLabels->all(),
            'tokens' => $tokens->map(fn (PersonalAccessToken $token): array => $this->tokenData($token, $scopeLabels->all(), (string) $search[(string) $token->id]))->values()->all(),
            'trustedPublishers' => CreateTrustedPublisher::ownPublishers($user, $teamId)->get()
                ->map(fn (TrustedPublisher $publisher): array => $this->publisherData($publisher))->values()->all(),
            'publisherDefaults' => [
                'audience' => base_url(),
                'issuers' => CreateTrustedPublisher::ISSUERS,
                'maxTokenTtlMinutes' => TrustedPublisher::MAX_TOKEN_TTL_MINUTES,
            ],
            'urls' => [
                'store' => route('security.api-tokens.store', absolute: false),
                'storePublisher' => route('security.api-tokens.publishers.store', absolute: false),
            ],
        ]);
    }

    /**
     * Livewire ApiTokens::addTrustedPublisher(). Validation errors are field errors (422).
     */
    public function storePublisher(Request $request): JsonResponse
    {
        try {
            $this->authorize('create', PersonalAccessToken::class);
            $teamId = currentTeam()->id;
            $access = $this->validatedAccess($request, $teamId, publisher: true);
            $input = $request->only(['issuerPreset', 'customIssuer', 'audience', 'subject', 'claims', 'tokenTtlMinutes']);
            $attributes = CreateTrustedPublisher::attributesOf(
                Validator::make($input, CreateTrustedPublisher::rules(), CreateTrustedPublisher::messages())->validate(),
            );
            CreateTrustedPublisher::run(auth()->user(), $teamId, $access['description'], $attributes, $access['permissions'], $access['scopes']);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Trusted publisher created.']]);
    }

    /**
     * Livewire ApiTokens::deleteTrustedPublisher() (components/ui/ModalConfirmation.svelte contract). Its issued
     * tokens stop working at once. A publisher of another user or team is not found (404).
     */
    public function destroyPublisher(int $publisher_id): JsonResponse
    {
        try {
            CreateTrustedPublisher::delete(auth()->user(), currentTeam()->id, $publisher_id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json([]);
    }

    /**
     * Livewire ApiTokens::addNewToken(): the new plain text value, once. Validation errors are field errors (422).
     *
     * @return JsonResponse {token: string}
     */
    public function store(Request $request): JsonResponse
    {
        try {
            $this->authorize('create', PersonalAccessToken::class);
            $teamId = currentTeam()->id;
            $access = $this->validatedAccess($request, $teamId);
            $token = SaveApiToken::run(auth()->user(), $teamId, null, $access['description'], $access['permissions'], $access['scopes'], $access['expiresInDays']);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        // Do NOT strip the numeric prefix (e.g. "69|...") — Sanctum uses it to index and look up tokens.
        return response()->json(['token' => $token->plainTextToken])->header('Cache-Control', 'no-store');
    }

    /**
     * Livewire ApiTokens::updateToken(). The token value does not change.
     */
    public function update(Request $request, int $token_id): JsonResponse
    {
        try {
            $token = $this->ownToken($token_id);
            $this->authorize('update', $token);
            $teamId = currentTeam()->id;
            $access = $this->validatedAccess($request, $teamId, editing: true);
            SaveApiToken::run(auth()->user(), $teamId, $token, $access['description'], $access['permissions'], $access['scopes'], $access['expiresInDays']);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'API token updated.']]);
    }

    /**
     * Livewire ApiTokens::setPaused(): the browser sends the wanted state.
     */
    public function pause(Request $request, int $token_id): JsonResponse
    {
        try {
            $token = $this->ownToken($token_id);
            $this->authorize('update', $token);
            $paused = $request->boolean('paused');
            ChangeApiToken::run($token, $paused ? 'pause' : 'resume', currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => $paused ? 'API token paused.' : 'API token resumed.']]);
    }

    /**
     * Livewire ApiTokens::roll() (components/ui/ModalConfirmation.svelte contract): the new plain text value, once.
     *
     * @return JsonResponse {token: string}
     */
    public function roll(int $token_id): JsonResponse
    {
        try {
            $token = $this->ownToken($token_id);
            $this->authorize('update', $token);
            $plainTextToken = ChangeApiToken::run($token, 'roll', currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['token' => $plainTextToken])->header('Cache-Control', 'no-store');
    }

    /**
     * Livewire ApiTokens::revoke() (components/ui/ModalConfirmation.svelte contract).
     */
    public function revoke(int $token_id): JsonResponse
    {
        try {
            $token = $this->ownToken($token_id);
            $this->authorize('delete', $token);
            ChangeApiToken::run($token, 'revoke', currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json([]);
    }

    /**
     * Livewire ApiTokens::validateTokenForm(): the field rules (errors on the field names, 422), then the access check.
     *
     * @return array{description: string, permissions: list<string>, scopes: list<array{scope: string, uuid: string}>|null, expiresInDays: int|string|null}
     *
     * @throws ValidationException
     * @throws \Exception with the message for the user
     */
    private function validatedAccess(Request $request, int $teamId, bool $editing = false, bool $publisher = false): array
    {
        $input = $request->only(['description', 'expiresInDays', 'permissions', 'scopeMode', 'selectedScopes']);
        $input['selectedScopes'] ??= [];
        // A trusted publisher has no expiry: TrustedPublisherForm keeps expiresInDays null.
        if ($publisher) {
            $input['expiresInDays'] = null;
        }
        $validated = Validator::make($input, ResolveApiTokenAccess::rules($editing), ResolveApiTokenAccess::messages())->validate();

        $selectedScopes = is_array($input['selectedScopes']) ? array_values(array_filter($input['selectedScopes'], 'is_string')) : [];
        $selectedScopes = ListApiTokenScopes::withoutCoveredScopes(ListApiTokenScopes::run(auth()->user(), $teamId), $selectedScopes);
        $access = ResolveApiTokenAccess::run(auth()->user(), $teamId, $validated['permissions'], (string) $validated['scopeMode'], $selectedScopes);

        return [...$access, 'description' => (string) $validated['description'], 'expiresInDays' => $validated['expiresInDays'] ?? null];
    }

    /**
     * Livewire ApiTokens::findOwnToken(): a token of the user in the session team.
     */
    private function ownToken(int $id): PersonalAccessToken
    {
        return auth()->user()->tokens()
            ->where('team_id', currentTeam()->id)
            ->where('id', $id)
            ->firstOrFail();
    }

    /**
     * handleError() of the Livewire component: an error toast with the message (`failed: true`).
     */
    private function errorToast(\Throwable $e): JsonResponse
    {
        if ($e instanceof ModelNotFoundException) {
            abort(404);
        }

        try {
            $message = (string) handleError($e);
        } catch (\Exception $thrown) {
            $message = $thrown->getMessage();
        }

        return response()->json(['failed' => true, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($message)]]);
    }

    /**
     * One row of the token table. No token value.
     *
     * @param  array<string, string>  $scopeLabels
     * @return array<string, mixed>
     */
    private function tokenData(PersonalAccessToken $token, array $scopeLabels, string $search): array
    {
        $scopes = $token->scopes === null ? null : collect($token->scopes)
            ->map(fn ($scope): array => [
                'type' => $scope['scope'] ?? 'scope',
                'label' => $scopeLabels[($scope['scope'] ?? '').':'.($scope['uuid'] ?? '')] ?? 'Unavailable '.($scope['scope'] ?? 'scope'),
            ])
            ->sortBy([
                fn ($a, $b) => array_search($a['type'], ['project', 'environment', 'resource']) <=> array_search($b['type'], ['project', 'environment', 'resource']),
                fn ($a, $b) => strnatcasecmp($a['label'], $b['label']),
            ])
            ->values();

        return [
            'id' => $token->id,
            'name' => $token->name,
            'isPaused' => $token->isPaused(),
            'abilities' => array_values($token->abilities ?? []),
            'scopes' => $scopes?->all(),
            'scopesKey' => md5(json_encode($token->scopes)),
            'scopeSummary' => $scopes?->countBy('type')->map(fn ($count, $type) => $count.' '.Str::plural($type, $count))->join(', '),
            'lastUsed' => $token->last_used_at?->diffForHumans() ?? 'Never',
            'createdAt' => $token->created_at->format('Y-m-d'),
            'expires' => match (true) {
                ! $token->expires_at => 'Never',
                $token->expires_at->isPast() => null,
                default => $token->expires_at->format('Y-m-d'),
            },
            'isOwn' => auth()->id() === $token->tokenable_id,
            'editValues' => ResolveApiTokenAccess::valuesOf($token),
            'search' => $search,
            'urls' => [
                'update' => route('security.api-tokens.update', ['token_id' => $token->id], absolute: false),
                'pause' => route('security.api-tokens.pause', ['token_id' => $token->id], absolute: false),
                'roll' => route('security.api-tokens.roll', ['token_id' => $token->id], absolute: false),
                'revoke' => route('security.api-tokens.revoke', ['token_id' => $token->id], absolute: false),
            ],
        ];
    }

    /**
     * One row of the trusted publisher list (the rows of livewire/security/api-tokens.blade.php).
     *
     * @return array<string, mixed>
     */
    private function publisherData(TrustedPublisher $publisher): array
    {
        return [
            'id' => $publisher->id,
            'uuid' => $publisher->uuid,
            'name' => $publisher->name,
            'issuer' => $publisher->issuer,
            'subject' => $publisher->subject,
            'claims' => (object) ($publisher->claims ?? []),
            'abilities' => array_values($publisher->abilities ?? []),
            'scopeSummary' => $publisher->scopes === null ? 'All resources in the team' : count($publisher->scopes).' selected',
            'tokenTtlMinutes' => $publisher->token_ttl_minutes,
            'audience' => $publisher->audience,
            'lastUsed' => $publisher->last_used_at?->diffForHumans() ?? 'never',
            'activeTokens' => (int) $publisher->active_tokens_count,
            'activeTokensLabel' => Str::plural('token', (int) $publisher->active_tokens_count),
            'destroyUrl' => route('security.api-tokens.publishers.destroy', ['publisher_id' => $publisher->id], absolute: false),
        ];
    }
}
