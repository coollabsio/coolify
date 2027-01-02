<?php

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use App\Models\Service;
use App\Services\SecretManagers\ResourceSecretManager;
use App\Support\RemoteSecretReferences;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use OpenApi\Attributes as OA;
use Throwable;

#[OA\Schema(
    schema: 'SecretManagerSource',
    description: 'A secret manager source of an application, service, or database. A resource can have several named sources: variables reference the `default` source as {{vault.KEY}} and other sources as {{vault.<name>.KEY}}. Routes start with the resource type (`applications`, `services`, `databases`), so tokens limited to some resources can use them.',
    type: 'object',
    properties: [
        new OA\Property(property: 'name', type: 'string', description: 'Name of the source that the other fields describe.'),
        new OA\Property(property: 'linked', type: 'boolean'),
        new OA\Property(property: 'available', type: 'boolean', description: 'False when no source is linked, or when its token does not allow the environment of the resource. The token, provider, and settings are then null, and deployments that use the source fail.'),
        new OA\Property(property: 'integration_token_uuid', type: 'string', nullable: true),
        new OA\Property(property: 'provider', type: 'string', nullable: true, enum: ['doppler', 'infisical', 'vault', null]),
        new OA\Property(property: 'settings', type: 'object', nullable: true, description: 'Doppler: project, config. Infisical: project_id, environment, secret_path. Vault: mount, path.'),
        new OA\Property(property: 'available_tokens', type: 'array', items: new OA\Items(type: 'object', properties: [
            new OA\Property(property: 'uuid', type: 'string'),
            new OA\Property(property: 'name', type: 'string'),
            new OA\Property(property: 'provider', type: 'string'),
        ])),
        new OA\Property(property: 'sources', type: 'array', description: 'All sources of the resource, sorted by name.', items: new OA\Items(type: 'object', properties: [
            new OA\Property(property: 'name', type: 'string'),
            new OA\Property(property: 'available', type: 'boolean', description: 'False when the token does not allow the environment of the resource.'),
            new OA\Property(property: 'integration_token_uuid', type: 'string', nullable: true),
            new OA\Property(property: 'provider', type: 'string', nullable: true),
            new OA\Property(property: 'settings', type: 'object', nullable: true),
        ])),
    ],
)]
class SecretManagerController extends Controller
{
    public function __construct(private ResourceSecretManager $secretManager) {}

    #[OA\Get(
        summary: 'Get Secret Manager Source',
        description: 'The secret manager source of an application, service, or database, and the secret manager tokens of its team that can be linked. For users who cannot update the resource, `integration_token_uuid` and `settings` are null and `available_tokens` is empty.',
        path: '/{resource_type}/{uuid}/secret-manager',
        operationId: 'get-secret-manager-source',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string')), new OA\Parameter(name: 'name', in: 'query', required: false, description: 'Source name. Default: default.', schema: new OA\Schema(type: 'string', default: 'default'))],
        responses: [
            new OA\Response(response: 200, description: 'Secret manager source.', content: new OA\JsonContent(ref: '#/components/schemas/SecretManagerSource')),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function show(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'view');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }
        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }

        return response()->json($this->sourceData($resource, $name));
    }

    #[OA\Patch(
        summary: 'Set Secret Manager Source',
        description: 'Link a secret manager token of the team to an application, service, or database as a named source (`default` when no name is given), or change the token or settings of that source. References resolve at the next deployment.',
        path: '/{resource_type}/{uuid}/secret-manager',
        operationId: 'set-secret-manager-source',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['integration_token_uuid'],
                properties: [
                    new OA\Property(property: 'name', type: 'string', default: 'default', description: 'Source name: lowercase letters, digits, - and _. Variables reference a named source as {{vault.<name>.KEY}}.'),
                    new OA\Property(property: 'integration_token_uuid', type: 'string'),
                    new OA\Property(property: 'settings', type: 'object', description: 'Doppler service account: project, config. Infisical: project_id, environment, secret_path. Vault: mount, path.'),
                ],
            ),
        ),
        responses: [
            new OA\Response(response: 200, description: 'Secret manager configured.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    #[OA\Patch(
        summary: 'Configure Application Secret Manager',
        description: 'Configure the secret manager source used by an application. Same as Set Secret Manager Source with resource_type applications.',
        path: '/applications/{uuid}/secret-manager',
        operationId: 'configure-application-secret-manager',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['integration_token_uuid'],
                properties: [
                    new OA\Property(property: 'name', type: 'string', default: 'default', description: 'Source name: lowercase letters, digits, - and _. Variables reference a named source as {{vault.<name>.KEY}}.'),
                    new OA\Property(property: 'integration_token_uuid', type: 'string'),
                    new OA\Property(property: 'settings', type: 'object'),
                ],
            ),
        ),
        responses: [
            new OA\Response(response: 200, description: 'Secret manager configured.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function update(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'update');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }

        $body = $request->json()->all();
        $token = is_string($body['integration_token_uuid'] ?? null)
            ? $this->secretManager->findToken($resource, $body['integration_token_uuid'])
            : null;
        if (! $token) {
            return response()->json(['message' => 'Secret manager integration token not found.'], 404);
        }

        $settingsRules = $this->secretManager->settingsRules($token);
        $body = $this->validateBody($body, [
            'name' => ['sometimes', 'string'],
            'integration_token_uuid' => ['required', 'string'],
            'settings' => ['sometimes', 'array'],
        ] + $settingsRules);
        if ($body instanceof JsonResponse) {
            return $body;
        }

        $settingKeys = array_map(fn (string $field): string => Str::after($field, 'settings.'), array_keys($settingsRules));
        $link = $this->secretManager->link($resource, $token, Arr::only($body['settings'] ?? [], $settingKeys), 'api', $name);

        return response()->json([
            'name' => $name,
            'integration_token_uuid' => $token->uuid,
            'provider' => $token->provider,
            'settings' => $link->settings,
        ]);
    }

    #[OA\Delete(
        summary: 'Remove Secret Manager Source',
        description: 'Remove a secret manager source (`default` when no name is given). Existing references to it stay and fail the next deployment until they are removed.',
        path: '/{resource_type}/{uuid}/secret-manager',
        operationId: 'remove-secret-manager-source',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string')), new OA\Parameter(name: 'name', in: 'query', required: false, description: 'Source name. Default: default.', schema: new OA\Schema(type: 'string', default: 'default'))],
        responses: [
            new OA\Response(response: 200, description: 'Source removed.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function destroy(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'update');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }

        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }

        if ($this->sourceLink($resource, $name) === null) {
            return $this->noSourceResponse($name);
        }

        $this->secretManager->unlink($resource, 'api', $name);

        return response()->json(['message' => 'Secret manager source removed. Existing references to it fail the next deployment until they are removed.']);
    }

    #[OA\Get(
        summary: 'List Secret Manager Keys',
        description: 'Key names of the secrets in the linked source. Values are never returned. Requires write access, like the resource page, because the stored secret is sent to the secret manager.',
        path: '/{resource_type}/{uuid}/secret-manager/keys',
        operationId: 'list-secret-manager-keys',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string')), new OA\Parameter(name: 'name', in: 'query', required: false, description: 'Source name. Default: default.', schema: new OA\Schema(type: 'string', default: 'default'))],
        responses: [
            new OA\Response(response: 200, description: 'Key names.', content: new OA\JsonContent(properties: [new OA\Property(property: 'keys', type: 'array', items: new OA\Items(type: 'string'))])),
            new OA\Response(response: 400, description: 'The secret manager did not return the keys.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function keys(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'update');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }

        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }
        $link = $this->sourceLink($resource, $name);
        if ($link === null) {
            return $this->noSourceResponse($name);
        }

        try {
            return response()->json(['keys' => $this->secretManager->keyNames($resource, $link, 'api')]);
        } catch (Throwable $e) {
            return response()->json(['message' => 'Could not fetch keys: '.$e->getMessage()], 400);
        }
    }

    #[OA\Post(
        summary: 'Add Secret Manager Reference',
        description: 'Add a {{vault.KEY}} environment variable ({{vault.<name>.KEY}} for a named source) for one key of the source.',
        path: '/{resource_type}/{uuid}/secret-manager/references',
        operationId: 'add-secret-manager-reference',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(required: ['key'], properties: [new OA\Property(property: 'key', type: 'string'), new OA\Property(property: 'name', type: 'string', default: 'default', description: 'Source name: lowercase letters, digits, - and _. Variables reference a named source as {{vault.<name>.KEY}}.')])),
        responses: [
            new OA\Response(response: 201, description: 'Variable added.'),
            new OA\Response(response: 400, description: 'The secret manager did not return the keys.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, description: 'Not a key of the source, not a valid variable name, or the variable exists.'),
        ],
    )]
    public function addReference(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'update');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }

        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }
        $link = $this->sourceLink($resource, $name);
        if ($link === null) {
            return $this->noSourceResponse($name);
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        $body = $this->validateBody($request->json()->all(), ['key' => ['required', 'string', 'max:255'], 'name' => ['sometimes', 'string']]);
        if ($body instanceof JsonResponse) {
            return $body;
        }

        try {
            $keys = array_map('strval', array_keys($link->fetchSecrets()));
        } catch (Throwable $e) {
            return response()->json(['message' => 'Could not fetch keys: '.$e->getMessage()], 400);
        }

        try {
            if (! in_array($body['key'], $keys, true)) {
                throw ValidationException::withMessages(['key' => "{$body['key']} is not a key of the secret manager source."]);
            }
            $reference = $this->secretManager->addReference($resource, $body['key'], 'api', $name);
        } catch (ValidationException $e) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $e->errors()], 422);
        }

        return response()->json(['key' => $body['key'], 'value' => $reference], 201);
    }

    #[OA\Post(
        summary: 'Import Secret Manager References',
        description: 'Add a {{vault.KEY}} environment variable ({{vault.<name>.KEY}} for a named source) for every key of the source that has no variable yet. Keys that are not valid variable names are skipped.',
        path: '/{resource_type}/{uuid}/secret-manager/import',
        operationId: 'import-secret-manager-references',
        security: [['bearerAuth' => []]],
        tags: ['Secret Managers'],
        parameters: [new OA\Parameter(name: 'resource_type', in: 'path', required: true, description: 'Resource type.', schema: new OA\Schema(type: 'string', enum: ['applications', 'services', 'databases'])), new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Resource UUID.', schema: new OA\Schema(type: 'string'))],
        requestBody: new OA\RequestBody(required: false, content: new OA\JsonContent(properties: [new OA\Property(property: 'name', type: 'string', default: 'default', description: 'Source name: lowercase letters, digits, - and _. Variables reference a named source as {{vault.<name>.KEY}}.')])),
        responses: [
            new OA\Response(response: 200, description: 'Import result.', content: new OA\JsonContent(properties: [
                new OA\Property(property: 'imported', type: 'array', items: new OA\Items(type: 'string')),
                new OA\Property(property: 'skipped', type: 'array', items: new OA\Items(type: 'string')),
            ])),
            new OA\Response(response: 400, description: 'The secret manager did not return the keys.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'No write access to the resource.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function import(Request $request): JsonResponse
    {
        $resource = $this->findResource($request, 'update');
        if ($resource instanceof JsonResponse) {
            return $resource;
        }

        $name = $this->sourceName($request);
        if ($name instanceof JsonResponse) {
            return $name;
        }
        $link = $this->sourceLink($resource, $name);
        if ($link === null) {
            return $this->noSourceResponse($name);
        }

        try {
            return response()->json($this->secretManager->importAll($resource, $link, 'api'));
        } catch (Throwable $e) {
            return response()->json(['message' => 'Could not fetch keys: '.$e->getMessage()], 400);
        }
    }

    /**
     * The resource of the token team, authorized for the ability. Errors are returned as a response.
     */
    private function findResource(Request $request, string $ability): Model|JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $uuid = (string) $request->route('uuid');
        [$resource, $name] = match ($request->route('resource_type')) {
            'applications' => [Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $uuid)->first(), 'Application'],
            'services' => [Service::whereRelation('environment.project.team', 'id', $teamId)->where('uuid', $uuid)->first(), 'Service'],
            default => [queryDatabaseByUuidWithinTeam($uuid, (string) $teamId), 'Database'],
        };
        if ($resource === null) {
            return response()->json(['message' => "{$name} not found."], 404);
        }

        $this->authorize($ability, $resource);

        return $resource;
    }

    /**
     * The source name from the `name` query parameter or body field, `default` without one.
     */
    private function sourceName(Request $request): string|JsonResponse
    {
        $name = $request->input('name', RemoteSecretReferences::DEFAULT_SOURCE);
        if (! RemoteSecretReferences::isValidSourceName($name)) {
            return response()->json(['message' => 'Validation failed.', 'errors' => [
                'name' => ['Use a source name of lowercase letters, digits, - and _ (up to 63 characters), starting with a letter or digit.'],
            ]], 422);
        }

        return $name;
    }

    private function sourceLink(Model $resource, string $name): ?SecretManagerLink
    {
        return $resource->secretManagerLinkNamed($name)->with('integrationToken')->first();
    }

    private function noSourceResponse(string $name): JsonResponse
    {
        return response()->json(['message' => $name === RemoteSecretReferences::DEFAULT_SOURCE
            ? 'The resource has no secret manager source.'
            : "The resource has no secret manager source named \"{$name}\"."], 404);
    }

    /**
     * Users who cannot update the resource see the providers, but not the tokens and settings, as in the UI.
     *
     * @return array<string, mixed>
     */
    private function sourceData(Model $resource, string $name): array
    {
        $canUpdate = Gate::allows('update', $resource);
        $links = $resource->secretManagerLinks()->with('integrationToken')->get()->sortBy(fn (SecretManagerLink $link) => $link->sourceName())->values();
        $link = $links->first(fn (SecretManagerLink $link) => $link->sourceName() === $name);

        return [
            'name' => $name,
            'linked' => $link !== null,
            ...$this->linkData($link, $canUpdate),
            'available_tokens' => $canUpdate
                ? $this->secretManager->availableTokens($resource)
                    ->map(fn (IntegrationToken $token): array => ['uuid' => $token->uuid, 'name' => $token->name, 'provider' => $token->provider])
                    ->all()
                : [],
            'sources' => $links->map(fn (SecretManagerLink $link): array => [
                'name' => $link->sourceName(),
                ...$this->linkData($link, $canUpdate),
            ])->all(),
        ];
    }

    /**
     * The details of a source whose token does not allow the environment stay hidden, as on the resource page.
     *
     * @return array{available: bool, integration_token_uuid: ?string, provider: ?string, settings: ?array<string, mixed>}
     */
    private function linkData(?SecretManagerLink $link, bool $canUpdate): array
    {
        $available = (bool) $link?->isAvailable();

        return [
            'available' => $available,
            'integration_token_uuid' => $available && $canUpdate ? $link->integrationToken->uuid : null,
            'provider' => $available ? $link->integrationToken->provider : null,
            'settings' => $available && $canUpdate ? $link->settings : null,
        ];
    }

    /**
     * @param  array<string, mixed>  $body
     * @param  array<string, array<int, string>>  $rules
     * @return array<string, mixed>|JsonResponse
     */
    private function validateBody(array $body, array $rules): array|JsonResponse
    {
        $validator = customApiValidator($body, $rules);
        $allowed = array_unique(array_map(fn (string $field): string => explode('.', $field)[0], array_keys($rules)));
        $extraFields = array_diff(array_keys($body), $allowed);
        if ($validator->fails() || $extraFields !== []) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
        }

        return $validator->validated();
    }
}
