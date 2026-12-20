<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\IntegrationToken\CreateIntegrationToken;
use App\Actions\IntegrationToken\DeleteIntegrationToken;
use App\Actions\IntegrationToken\UpdateIntegrationToken;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\Concerns\AnswersWithSecurityPage;
use App\Models\IntegrationToken;
use App\Services\Dns\DnsRecordManager;
use App\Services\IntegrationTokenValidator;
use App\Support\SecurityLayout;
use Carbon\Carbon;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the integration token list (Livewire\Security\IntegrationTokens with its "New
 * token" form Livewire\Security\IntegrationTokenForm and the edit dialog Livewire\Security\IntegrationTokenEditor of
 * each token). The secret of a token is never sent to the browser; its settings (base URL, client ID, namespace,
 * timeout) are, as in the Livewire editor.
 */
class IntegrationTokenController extends Controller
{
    use AnswersWithSecurityPage;

    /**
     * The settings keys of `metadata` that the forms edit.
     */
    private const METADATA_FIELDS = ['base_url', 'client_id', 'namespace', 'timeout'];

    /**
     * @param  array<string, string>  $errors  the field errors of the form that was sent
     */
    public function index(array $errors = []): Response
    {
        $this->authorize('viewAny', IntegrationToken::class);

        $canCreate = Gate::allows('create', IntegrationToken::class);
        $props = [
            'title' => 'Integration Tokens | Coolify',
            ...SecurityLayout::props(),
            'tokens' => IntegrationToken::ownedByCurrentTeam()->withCount('dnsZones')->latest()->get()
                ->map(fn (IntegrationToken $token): array => $this->tokenData($token))
                ->values()
                ->all(),
            'create' => $canCreate ? [
                // CreatesInMountedTeam: the form creates the token only in the team that it was opened for.
                'teamId' => currentTeam()?->id,
                'url' => route('security.integration-tokens.store', absolute: false),
            ] : null,
            'cloudflareTemplateUrls' => [
                'dns' => IntegrationToken::cloudflareTokenTemplateUrl(['dns']),
                'tunnel' => IntegrationToken::cloudflareTokenTemplateUrl(['dns', 'tunnel']),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/IntegrationTokens', $props);
    }

    /**
     * Livewire IntegrationTokenForm::addToken(): field errors show below their fields, a rejected token is an error
     * toast, and an added token closes the dialog (`integrationTokenAdded` flash).
     */
    public function store(Request $request, IntegrationTokenValidator $validator): Response
    {
        $this->authorize('create', IntegrationToken::class);
        $this->keepPageUrl($request, 'security.integration-tokens');

        $provider = $request->input('provider');
        $input = [
            'provider' => $provider,
            'name' => $request->input('name'),
            'token' => $request->input('token'),
            'capabilities' => $request->input('capabilities'),
            'metadata' => $this->metadataInput($request),
            'automaticDns' => $request->boolean('automaticDns'),
            'proxiedDns' => $request->boolean('proxiedDns'),
        ];
        $rules = CreateIntegrationToken::rules(is_string($provider) ? $provider : '') + [
            'automaticDns' => ['boolean'],
            'proxiedDns' => ['boolean'],
        ];
        $validation = Validator::make($input, $rules, CreateIntegrationToken::messages());
        if ($validation->fails()) {
            return $this->index($this->firstErrors($validation->errors()->messages()));
        }
        $validated = $validation->validated();

        try {
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }
            $integrationToken = CreateIntegrationToken::run(
                $teamId,
                $validated['provider'],
                $validated['name'],
                $validated['token'],
                $validated['capabilities'],
                data_get($validated, 'metadata', []),
                $validated['automaticDns'],
                $validated['proxiedDns'],
            );

            auditLog('ui.integration_token.created', [
                'team_id' => $teamId,
                'integration_token_uuid' => $integrationToken->uuid,
                'integration_token_name' => $integrationToken->name,
                'provider' => $integrationToken->provider,
            ]);
        } catch (ConnectionException) {
            $this->flashToast('error', e($validator->connectionErrorMessage($validated['provider'])));

            return $this->index();
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        Inertia::flash('integrationTokenAdded', true);
        $this->flashToast('success', 'Integration token added successfully.');

        return $this->index();
    }

    /**
     * Livewire IntegrationTokenEditor::save(). A setting change without a new secret is an error below the secret
     * field, as in Livewire (`newToken`).
     */
    public function update(Request $request, string $token_uuid, IntegrationTokenValidator $validator): Response
    {
        $token = $this->token($token_uuid);
        $this->authorize('update', $token);
        $this->keepPageUrl($request, 'security.integration-tokens');

        $input = [
            'name' => $request->input('name'),
            'token' => $request->input('newToken'),
            'capabilities' => $request->input('capabilities'),
            'metadata' => $this->metadataInput($request),
            'automaticDns' => $request->boolean('automaticDns'),
            'proxiedDns' => $request->boolean('proxiedDns'),
        ];
        $rules = UpdateIntegrationToken::rules($token->provider);
        unset($rules['name']);
        $rules = ['name' => ['required', 'string', 'max:255']] + $rules + [
            'automaticDns' => ['boolean'],
            'proxiedDns' => ['boolean'],
        ];
        $validation = Validator::make($input, $rules, UpdateIntegrationToken::messages(), ['token' => 'new token']);
        if ($validation->fails()) {
            return $this->index($this->editorErrors($validation->errors()->messages()));
        }
        $validated = $validation->validated();

        try {
            UpdateIntegrationToken::run(
                $token,
                $validated['name'],
                $validated['token'] ?? null,
                $validated['capabilities'],
                data_get($validated, 'metadata', []),
                $validated['automaticDns'],
                $validated['proxiedDns'],
                'ui',
            );
        } catch (ValidationException $e) {
            return $this->index(['newToken' => (string) $e->validator->errors()->first('token')]);
        } catch (ConnectionException) {
            $this->flashToast('error', e($validator->connectionErrorMessage($token->provider)));

            return $this->index();
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        Inertia::flash('integrationTokenSaved', $token->uuid);
        $this->flashToast('success', 'Integration token updated successfully.');

        return $this->index();
    }

    /**
     * Livewire IntegrationTokenEditor::refreshZones().
     */
    public function refreshZones(Request $request, string $token_uuid, DnsRecordManager $dnsRecords): Response
    {
        $token = $this->token($token_uuid);
        $this->authorize('update', $token);
        $this->keepPageUrl($request, 'security.integration-tokens');

        try {
            $dnsRecords->syncZones($token);
            $zoneCount = $token->refresh()->dnsZones()->count();
            $this->flashToast('success', e("{$token->providerName()} zones refreshed. {$zoneCount} accessible zones found."));
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));
        }

        return $this->index();
    }

    /**
     * Livewire IntegrationTokenEditor::delete() (components/ui/ModalConfirmation.svelte contract): a token in use is an
     * error toast; after the delete the edit dialog closes and the list reloads.
     */
    public function destroy(string $token_uuid): JsonResponse
    {
        $token = $this->token($token_uuid);
        $this->authorize('delete', $token);

        if ($blocker = DeleteIntegrationToken::run($token, $token->team_id)) {
            return response()->json(['deleted' => false, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($blocker)]]);
        }

        return response()->json(['deleted' => true, 'toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Integration token deleted successfully.']]);
    }

    /**
     * Livewire IntegrationTokenEditor::mount(): 404 for a token of another team, 403 without `view`.
     */
    private function token(string $uuid): IntegrationToken
    {
        $token = IntegrationToken::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_if($token === null, 404);
        $this->authorize('view', $token);

        return $token;
    }

    /**
     * @return array<string, mixed>
     */
    private function tokenData(IntegrationToken $token): array
    {
        $zones = $token->dnsZones()
            ->select(['id', 'integration_token_id', 'name', 'account_name'])
            ->withCount('managedRecords')
            ->orderBy('name')
            ->get()
            ->map(fn ($zone): array => [
                'id' => $zone->id,
                'name' => $zone->name,
                'accountName' => $zone->account_name,
                'managedRecordsCount' => $zone->managed_records_count,
            ])
            ->all();
        $zonesSyncedAt = data_get($token->metadata, 'zones_synced_at');

        return [
            'uuid' => $token->uuid,
            'name' => $token->name,
            'provider' => $token->provider,
            'providerName' => $token->providerName(),
            'isDnsProvider' => $token->isDnsProvider(),
            'capabilities' => $token->capabilities ?? [],
            'metadata' => (object) collect($token->metadata ?? [])->only(self::METADATA_FIELDS)->all(),
            'automaticDns' => $token->automaticDnsEnabled(),
            'proxiedDns' => $token->proxiedDnsEnabled(),
            'dnsZonesCount' => (int) ($token->dns_zones_count ?? count($zones)),
            'zones' => $zones,
            'zonesSyncedAgo' => $zonesSyncedAt ? Carbon::parse($zonesSyncedAt)->diffForHumans() : null,
            'canUpdate' => Gate::allows('update', $token),
            'urls' => [
                'update' => route('security.integration-tokens.update', ['token_uuid' => $token->uuid], absolute: false),
                'zones' => route('security.integration-tokens.zones', ['token_uuid' => $token->uuid], absolute: false),
                'delete' => route('security.integration-tokens.destroy', ['token_uuid' => $token->uuid], absolute: false),
            ],
        ];
    }

    /**
     * The settings fields of the form as text, like the Livewire `metadata` array (wire:model on metadata.*).
     *
     * @return array<string, string>
     */
    private function metadataInput(Request $request): array
    {
        $metadata = $request->input('metadata');
        if (! is_array($metadata)) {
            return [];
        }

        return collect($metadata)
            ->only(self::METADATA_FIELDS)
            ->filter(fn ($value): bool => is_scalar($value))
            ->map(fn ($value): string => (string) $value)
            ->all();
    }

    /**
     * Livewire IntegrationTokenEditor names the secret field `newToken`.
     *
     * @param  array<string, array<int, string>>  $messages
     * @return array<string, string>
     */
    private function editorErrors(array $messages): array
    {
        return collect($this->firstErrors($messages))
            ->mapWithKeys(fn (string $message, string $field): array => [$field === 'token' ? 'newToken' : $field => $message])
            ->all();
    }
}
