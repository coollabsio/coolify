<?php

namespace App\Http\Controllers\Web\Resource\EnvironmentVariables;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use App\Services\SecretManagers\ResourceSecretManager;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The "Secret manager" part of the environment variables section: Livewire Project\Shared\SecretManagerLinks.
 * Every endpoint needs `update` on the resource like the Livewire methods; linking a token and saving its settings
 * also need `useTeamCredentials` (ResourceSecretManager::link() and SecretManagerLinks::saveSettings()).
 * Only key names leave the server, never secret values.
 */
class SecretManagerController extends Controller
{
    /** Seconds that the browsed key names stay valid for "Add as variable" (SecretManagerLinks::$keys). */
    private const BROWSED_KEYS_SECONDS = 1800;

    public static function routes(string $type): void
    {
        $name = "project.{$type}.secret-manager";
        Route::post('/secret-manager/token', [self::class, 'token'])->name("{$name}.token");
        Route::post('/secret-manager/settings', [self::class, 'settings'])->name("{$name}.settings");
        Route::post('/secret-manager/remove', [self::class, 'remove'])->name("{$name}.remove");
        Route::post('/secret-manager/keys', [self::class, 'keys'])->name("{$name}.keys");
        Route::post('/secret-manager/reference', [self::class, 'reference'])->name("{$name}.reference");
        Route::post('/secret-manager/import', [self::class, 'import'])->name("{$name}.import");
    }

    /**
     * The props of secret-manager-links.blade.php. Users who cannot update the resource see only the provider,
     * the token name, and the source summary (no token list, no settings). A source whose token does not allow the
     * environment of the resource is only reported as unavailable, without its token, provider, or settings.
     *
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    public static function props(Model $resource, string $type, array $parameters): array
    {
        $manager = app(ResourceSecretManager::class);
        $link = $resource->secretManagerLink()->with('integrationToken')->first();
        $availableTokens = $manager->availableTokens($resource);
        $canUpdate = Gate::allows('update', $resource);

        return [
            'canUpdate' => $canUpdate,
            'canUseTeamCredentials' => Gate::allows('useTeamCredentials', $resource),
            'canViewIntegrationTokens' => Gate::allows('viewAny', IntegrationToken::class),
            'integrationTokensUrl' => route('security.integration-tokens', absolute: false),
            'hasTokens' => $availableTokens->isNotEmpty(),
            'tokens' => $canUpdate
                ? $availableTokens->map(fn (IntegrationToken $item): array => ['value' => $item->uuid, 'label' => $item->name.' ('.$item->providerName().')'])->values()->all()
                : [],
            'link' => $link ? self::linkProps($link, $canUpdate) : null,
            // SecretManagerLinks::otherSources(): the named sources, read-only.
            'otherSources' => $manager->otherSources($resource)->map(fn (SecretManagerLink $source): array => [
                'name' => $source->sourceName(),
                'reference' => $source->referenceFor('KEY'),
                ...($source->isAvailable() ? [
                    'unavailable' => false,
                    'providerName' => $source->integrationToken->providerName(),
                    'tokenName' => (string) $source->integrationToken->name,
                ] : ['unavailable' => true]),
            ])->values()->all(),
            'urls' => collect(['token', 'settings', 'remove', 'keys', 'reference', 'import'])
                ->mapWithKeys(fn (string $action): array => [$action => route("project.{$type}.secret-manager.{$action}", $parameters, absolute: false)])
                ->all(),
        ];
    }

    /**
     * @return array<string, mixed>
     */
    private static function linkProps(SecretManagerLink $link, bool $canUpdate): array
    {
        if (! $link->isAvailable()) {
            return ['unavailable' => true];
        }
        $token = $link->integrationToken;

        return [
            'unavailable' => false,
            'tokenUuid' => $canUpdate ? $token->uuid : null,
            'provider' => $token->provider,
            'providerName' => $token->providerName(),
            'tokenName' => $token->name,
            'dopplerTokenType' => $token->dopplerTokenType(),
            'summary' => $link->sourceSummary(),
            'settings' => $canUpdate ? (object) ($link->settings ?? []) : (object) [],
        ];
    }

    /**
     * SecretManagerLinks::updatedIntegrationTokenUuid(): links the selected token (settings stay optional).
     */
    public function token(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate([
            'integration_token_uuid' => ['required', 'string'],
            'settings' => ['nullable', 'array'],
        ]);

        $token = $this->manager()->findToken($resource, (string) $request->input('integration_token_uuid'));
        if (! $token) {
            return SectionResponse::toasts([]);
        }

        // The settings of an unavailable source are never carried over, also not when the browser still sends them.
        $link = $this->availableLink($resource);
        $settings = (array) $request->input('settings', $link?->settings ?? []);
        if ($link?->integrationToken?->provider !== $token->provider
            || $link?->integrationToken?->dopplerTokenType() !== $token->dopplerTokenType()) {
            $settings = [];
        }

        $rules = collect(['integration_token_uuid' => ['required', 'string']] + $this->manager()->settingsRules($token))
            ->map(fn (array $rules, string $field): array => str_starts_with($field, 'settings.')
                ? array_map(fn (string $rule): string => $rule === 'required' ? 'nullable' : $rule, $rules)
                : $rules)
            ->all();
        $validated = Validator::make(['integration_token_uuid' => $token->uuid, 'settings' => $settings], $rules)->validate();

        try {
            $this->manager()->link($resource, $token, data_get($validated, 'settings', []), 'ui');
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Secret manager source saved. References resolve at the next deployment.');
    }

    /**
     * SecretManagerLinks::saveSettings(): the provider settings of the linked token (on blur).
     */
    public function settings(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $this->authorize('useTeamCredentials', $resource);

        $link = $this->availableLink($resource);
        if (! $link) {
            return SectionResponse::toasts([]);
        }

        $rules = ['settings' => ['nullable', 'array']] + $this->manager()->settingsRules($link->integrationToken);
        $validated = $request->validate($rules);

        try {
            $settings = array_filter(data_get($validated, 'settings', []) ?? [], fn ($value) => filled($value));
            $link->update(['settings' => $settings ?: null]);
            $this->manager()->audit('ui', $resource, 'settings_updated');
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Secret manager settings saved.');
    }

    public function remove(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        try {
            $this->manager()->unlink($resource, 'ui');
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Secret manager source removed. Existing {{vault.*}} references will fail the next deployment until they are removed too.');
    }

    /**
     * SecretManagerLinks::loadKeys(): the remote key names, and which of them are not valid variable names.
     * {unavailable: true} tells an open page to reload: its source was removed or lost its access.
     */
    public function keys(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        $link = $this->availableLink($resource);
        if (! $link) {
            return SectionResponse::toasts([], ['unavailable' => true]);
        }

        try {
            $keys = $this->manager()->keyNames($resource, $link, 'ui');
        } catch (\Throwable $e) {
            return SectionResponse::error('Could not fetch keys: '.e($e->getMessage()));
        }
        Cache::put($this->browsedKeysCacheKey($request, $link), $keys, self::BROWSED_KEYS_SECONDS);

        return response()->json([
            'keys' => $keys,
            'invalid' => array_values(array_filter($keys, fn (string $key): bool => ! ValidationPatterns::isValidEnvironmentVariableKey($key))),
        ]);
    }

    /**
     * SecretManagerLinks::addReference(): only a key of the last browsed list.
     */
    public function reference(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $key = (string) $request->validate(['key' => ['required', 'string']])['key'];

        $link = $this->availableLink($resource);
        $browsed = $link ? Cache::get($this->browsedKeysCacheKey($request, $link), []) : [];
        if (! in_array($key, $browsed, true)) {
            return SectionResponse::toasts([]);
        }

        try {
            $this->manager()->addReference($resource, $key, 'ui');
        } catch (ValidationException $e) {
            return SectionResponse::error(e($e->validator->errors()->first('key')));
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success('Added '.e($key).' as {{vault.'.e($key).'}}.');
    }

    /**
     * SecretManagerLinks::importAll().
     */
    public function import(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        $link = $this->availableLink($resource);
        if (! $link) {
            return SectionResponse::toasts([]);
        }

        try {
            ['imported' => $imported, 'skipped' => $skipped] = $this->manager()->importAll($resource, $link, 'ui');
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::success($this->importResultMessage($imported, $skipped));
    }

    /**
     * SecretManagerLinks::importResultMessage().
     *
     * @param  list<string>  $imported
     * @param  list<string>  $skipped
     */
    private function importResultMessage(array $imported, array $skipped): string
    {
        if ($imported === [] && $skipped === []) {
            return 'All remote keys already exist as variables.';
        }

        $message = $imported === []
            ? 'No keys imported.'
            : 'Imported '.count($imported).' keys as {{vault.KEY}} references.';

        if ($skipped === []) {
            return $message;
        }

        $shownNames = array_map(fn (string $key): string => e($key), array_slice($skipped, 0, 10));
        $moreCount = count($skipped) - count($shownNames);
        $names = implode(', ', $shownNames).($moreCount > 0 ? " and {$moreCount} more" : '');

        return $message.' '.(count($skipped) === 1
            ? "Skipped 1 key that is not a valid variable name: {$names}."
            : 'Skipped '.count($skipped)." keys that are not valid variable names: {$names}.");
    }

    /**
     * The `default` source, or null when there is none or its token does not allow the environment of the resource.
     */
    private function availableLink(Model $resource): ?SecretManagerLink
    {
        $link = $resource->secretManagerLink()->with('integrationToken')->first();

        return $link?->isAvailable() ? $link : null;
    }

    private function browsedKeysCacheKey(Request $request, SecretManagerLink $link): string
    {
        return 'env-section:secret-manager-keys:'.$request->user()->id.':'.$link->id.':'.$link->integration_token_id;
    }

    private function manager(): ResourceSecretManager
    {
        return app(ResourceSecretManager::class);
    }
}
