<?php

namespace App\Http\Controllers\Api;

use App\Actions\Server\StartLogDrain;
use App\Actions\Server\StopLogDrain;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Rules\ValidFluentBitConfig;
use App\Rules\ValidHostname;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;
use OpenApi\Attributes as OA;

class ServerLogDrainsController extends Controller
{
    private const ALLOWED_FIELDS = [
        'is_logdrain_newrelic_enabled',
        'logdrain_newrelic_license_key',
        'logdrain_newrelic_base_uri',
        'is_logdrain_axiom_enabled',
        'logdrain_axiom_dataset_name',
        'logdrain_axiom_api_key',
        'logdrain_axiom_domain',
        'is_logdrain_custom_enabled',
        'logdrain_custom_config',
        'logdrain_custom_config_parser',
        'is_logdrain_cloudwatch_enabled',
        'logdrain_cloudwatch_region',
        'logdrain_cloudwatch_group',
        'logdrain_cloudwatch_stream_prefix',
    ];

    /** The fields that each log drain uses, by the field that enables it. */
    private const DRAIN_FIELDS = [
        'is_logdrain_newrelic_enabled' => ['logdrain_newrelic_license_key', 'logdrain_newrelic_base_uri'],
        'is_logdrain_axiom_enabled' => ['logdrain_axiom_dataset_name', 'logdrain_axiom_api_key', 'logdrain_axiom_domain'],
        'is_logdrain_custom_enabled' => ['logdrain_custom_config', 'logdrain_custom_config_parser'],
        'is_logdrain_cloudwatch_enabled' => ['logdrain_cloudwatch_region', 'logdrain_cloudwatch_group', 'logdrain_cloudwatch_stream_prefix'],
    ];

    /**
     * @return array<string, mixed>
     */
    private function rules(): array
    {
        return [
            'is_logdrain_newrelic_enabled' => 'boolean',
            'logdrain_newrelic_license_key' => ['nullable', 'string', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logdrain_newrelic_base_uri' => 'nullable|url',
            'is_logdrain_axiom_enabled' => 'boolean',
            'logdrain_axiom_dataset_name' => ['nullable', 'string', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logdrain_axiom_api_key' => ['nullable', 'string', 'regex:/^[a-zA-Z0-9_\-\.]+$/'],
            'logdrain_axiom_domain' => ['nullable', 'string', new ValidHostname],
            'is_logdrain_custom_enabled' => 'boolean',
            'logdrain_custom_config' => ['nullable', 'string', new ValidFluentBitConfig],
            'logdrain_custom_config_parser' => ['nullable', 'string', new ValidFluentBitConfig(parsersOnly: true)],
            'is_logdrain_cloudwatch_enabled' => 'boolean',
            'logdrain_cloudwatch_region' => ['nullable', 'string', 'max:64', 'regex:/^[a-z]{2}(-[a-z]+)+-\d+$/'],
            'logdrain_cloudwatch_group' => ['nullable', 'string', 'regex:/^[\.\-_\/#A-Za-z0-9]{1,512}$/'],
            'logdrain_cloudwatch_stream_prefix' => ['nullable', 'string', 'max:256', 'regex:/^[A-Za-z0-9_\-\.\/#]*$/'],
        ];
    }

    private function findServerForTeam(int $teamId, string $uuid): ?Server
    {
        return Server::whereTeamId($teamId)->whereUuid($uuid)->first();
    }

    private function canReadSensitive(): bool
    {
        return request()->attributes->get('can_read_sensitive', false) === true;
    }

    private function transform(Server $server): array
    {
        $settings = $server->settings;
        $payload = [
            'is_logdrain_newrelic_enabled' => (bool) $settings->is_logdrain_newrelic_enabled,
            'logdrain_newrelic_base_uri' => $settings->logdrain_newrelic_base_uri,
            'is_logdrain_axiom_enabled' => (bool) $settings->is_logdrain_axiom_enabled,
            'logdrain_axiom_dataset_name' => $settings->logdrain_axiom_dataset_name,
            'logdrain_axiom_domain' => $settings->logdrain_axiom_domain,
            'is_logdrain_custom_enabled' => (bool) $settings->is_logdrain_custom_enabled,
            'is_logdrain_cloudwatch_enabled' => (bool) $settings->is_logdrain_cloudwatch_enabled,
            'logdrain_cloudwatch_region' => $settings->logdrain_cloudwatch_region,
            'logdrain_cloudwatch_group' => $settings->logdrain_cloudwatch_group,
            'logdrain_cloudwatch_stream_prefix' => $settings->logdrain_cloudwatch_stream_prefix,
        ];

        if ($this->canReadSensitive()) {
            $payload['logdrain_newrelic_license_key'] = $settings->logdrain_newrelic_license_key;
            $payload['logdrain_axiom_api_key'] = $settings->logdrain_axiom_api_key;
            $payload['logdrain_custom_config'] = $settings->logdrain_custom_config;
            $payload['logdrain_custom_config_parser'] = $settings->logdrain_custom_config_parser;
        }

        return $payload;
    }

    #[OA\Get(
        summary: 'Get log drain settings',
        description: 'Get log drain settings for a server owned by the authenticated team. Sensitive fields require the read:sensitive or root token ability.',
        path: '/servers/{uuid}/log-drains',
        operationId: 'get-server-log-drains',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Log drain settings.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'is_logdrain_newrelic_enabled', type: 'boolean'),
                        new OA\Property(property: 'logdrain_newrelic_license_key', type: 'string', description: 'Only present with read:sensitive.'),
                        new OA\Property(property: 'logdrain_newrelic_base_uri', type: 'string', nullable: true),
                        new OA\Property(property: 'is_logdrain_axiom_enabled', type: 'boolean'),
                        new OA\Property(property: 'logdrain_axiom_dataset_name', type: 'string', nullable: true),
                        new OA\Property(property: 'logdrain_axiom_domain', type: 'string', nullable: true),
                        new OA\Property(property: 'logdrain_axiom_api_key', type: 'string', description: 'Only present with read:sensitive.'),
                        new OA\Property(property: 'is_logdrain_custom_enabled', type: 'boolean'),
                        new OA\Property(property: 'logdrain_custom_config', type: 'string', description: 'Only present with read:sensitive.'),
                        new OA\Property(property: 'logdrain_custom_config_parser', type: 'string', description: 'Only present with read:sensitive.'),
                        new OA\Property(property: 'is_logdrain_cloudwatch_enabled', type: 'boolean'),
                        new OA\Property(property: 'logdrain_cloudwatch_region', type: 'string', nullable: true),
                        new OA\Property(property: 'logdrain_cloudwatch_group', type: 'string', nullable: true),
                        new OA\Property(property: 'logdrain_cloudwatch_stream_prefix', type: 'string', nullable: true, description: 'Prepended to the container name to form the log stream name.'),
                    ],
                    type: 'object',
                ),
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ],
    )]
    public function show(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $server = $this->findServerForTeam($teamId, $request->route('uuid'));
        if (! $server) {
            return response()->json(['message' => 'Server not found.'], 404);
        }

        $this->authorize('view', $server);

        return response()->json($this->transform($server));
    }

    #[OA\Patch(
        summary: 'Update log drain settings',
        description: 'Update New Relic, Axiom, or custom log drain settings for a server owned by the authenticated team. Needs a token with the write and deploy permissions. Custom configs cannot use the lua, wasm, exec, exec_wasi, or file plugins, @INCLUDE, or plugins_file, and the parser file can only contain [PARSER] and [MULTILINE_PARSER] sections.',
        path: '/servers/{uuid}/log-drains',
        operationId: 'update-server-log-drains',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                properties: [
                    new OA\Property(property: 'is_logdrain_newrelic_enabled', type: 'boolean'),
                    new OA\Property(property: 'logdrain_newrelic_license_key', type: 'string'),
                    new OA\Property(property: 'logdrain_newrelic_base_uri', type: 'string'),
                    new OA\Property(property: 'is_logdrain_axiom_enabled', type: 'boolean'),
                    new OA\Property(property: 'logdrain_axiom_dataset_name', type: 'string'),
                    new OA\Property(property: 'logdrain_axiom_domain', type: 'string', description: 'Base domain of the Axiom edge deployment. Default: us-east-1.aws.edge.axiom.co. Use eu-central-1.aws.edge.axiom.co for EU datasets.'),
                    new OA\Property(property: 'logdrain_axiom_api_key', type: 'string'),
                    new OA\Property(property: 'is_logdrain_custom_enabled', type: 'boolean'),
                    new OA\Property(property: 'logdrain_custom_config', type: 'string'),
                    new OA\Property(property: 'logdrain_custom_config_parser', type: 'string'),
                    new OA\Property(property: 'is_logdrain_cloudwatch_enabled', type: 'boolean'),
                    new OA\Property(property: 'logdrain_cloudwatch_region', type: 'string', nullable: true),
                    new OA\Property(property: 'logdrain_cloudwatch_group', type: 'string', nullable: true),
                    new OA\Property(property: 'logdrain_cloudwatch_stream_prefix', type: 'string', nullable: true, description: 'Prepended to the container name to form the log stream name.'),
                ],
                type: 'object',
            ),
        ),
        responses: [
            new OA\Response(response: 200, description: 'Updated log drain settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function update(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $server = $this->findServerForTeam($teamId, $request->route('uuid'));
        if (! $server) {
            return response()->json(['message' => 'Server not found.'], 404);
        }

        $this->authorize('update', $server);

        $validator = customApiValidator($request->all(), $this->rules());

        $extraFields = array_diff(array_keys($request->all()), self::ALLOWED_FIELDS);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $settings = $server->settings;

        foreach (self::ALLOWED_FIELDS as $field) {
            if ($request->has($field)) {
                $settings->{$field} = $request->input($field);
            }
        }

        // Conditional required fields when enabling a drain type (matches Livewire).
        if ($settings->is_logdrain_newrelic_enabled) {
            $errors = [];
            if (blank($settings->logdrain_newrelic_license_key)) {
                $errors['logdrain_newrelic_license_key'] = ['The New Relic license key is required when New Relic log drain is enabled.'];
            }
            if (blank($settings->logdrain_newrelic_base_uri)) {
                $errors['logdrain_newrelic_base_uri'] = ['The New Relic base URI is required when New Relic log drain is enabled.'];
            }
            if ($errors !== []) {
                return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
            }
        }
        if ($settings->is_logdrain_axiom_enabled) {
            $errors = [];
            if (blank($settings->logdrain_axiom_dataset_name)) {
                $errors['logdrain_axiom_dataset_name'] = ['The Axiom dataset name is required when Axiom log drain is enabled.'];
            }
            if (blank($settings->logdrain_axiom_api_key)) {
                $errors['logdrain_axiom_api_key'] = ['The Axiom API key is required when Axiom log drain is enabled.'];
            }
            if ($errors !== []) {
                return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
            }
        }
        if ($settings->is_logdrain_custom_enabled && blank($settings->logdrain_custom_config)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    'logdrain_custom_config' => ['The custom log drain config is required when custom log drain is enabled.'],
                ],
            ], 422);
        }

        if ($settings->is_logdrain_cloudwatch_enabled) {
            if ($settings->is_logdrain_newrelic_enabled || $settings->is_logdrain_axiom_enabled || $settings->is_logdrain_custom_enabled) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'is_logdrain_cloudwatch_enabled' => ['Amazon CloudWatch Logs cannot be enabled together with another log drain.'],
                    ],
                ], 422);
            }
            $errors = [];
            if (blank($settings->logdrain_cloudwatch_region)) {
                $errors['logdrain_cloudwatch_region'] = ['The CloudWatch region is required when Amazon CloudWatch Logs is enabled.'];
            }
            if (blank($settings->logdrain_cloudwatch_group)) {
                $errors['logdrain_cloudwatch_group'] = ['The CloudWatch log group is required when Amazon CloudWatch Logs is enabled.'];
            }
            if ($errors !== []) {
                return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
            }
        }

        // The request can enable a log drain without its other fields, so check the stored values that the drain uses.
        $enabledDrainFields = collect(self::DRAIN_FIELDS)
            ->filter(fn (array $fields, string $enabledField): bool => (bool) $settings->{$enabledField})
            ->flatten()
            ->all();
        $storedValidator = customApiValidator($settings->only($enabledDrainFields), Arr::only($this->rules(), $enabledDrainFields));
        if ($storedValidator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $storedValidator->errors()], 422);
        }

        $settings->save();
        $server->refresh();

        // Match Livewire instantSave: start or stop the drain service after settings change.
        if ($server->isFunctional()) {
            if ($server->isLogDrainEnabled()) {
                StartLogDrain::dispatch($server);
            } else {
                StopLogDrain::dispatch($server);
            }
        }

        auditLog('api.server.log_drains.updated', [
            'team_id' => $teamId,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'changed_fields' => array_values(array_intersect(self::ALLOWED_FIELDS, array_keys($request->all()))),
        ]);

        return response()->json($this->transform($server));
    }
}
