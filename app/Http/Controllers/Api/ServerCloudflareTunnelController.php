<?php

namespace App\Http\Controllers\Api;

use App\Actions\Server\DisableCloudflareTunnel;
use App\Http\Controllers\Api\Concerns\RequiresDeployAbility;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Services\CloudflareTunnelService;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use OpenApi\Attributes as OA;

class ServerCloudflareTunnelController extends Controller
{
    use RequiresDeployAbility;

    private const DISABLE_NEEDS_DEPLOY = 'Disabling the tunnel removes the cloudflared container from the server, so it needs a token with the deploy permission.';

    private const ALLOWED_FIELDS = [
        'is_cloudflare_tunnel',
    ];

    private function findServerForTeam(int $teamId, string $uuid): ?Server
    {
        return Server::whereTeamId($teamId)->whereUuid($uuid)->first();
    }

    private function transform(Server $server): array
    {
        return [
            'is_cloudflare_tunnel' => (bool) $server->settings->is_cloudflare_tunnel,
            'ip' => $server->ip,
            'ip_previous' => $server->ip_previous,
        ];
    }

    #[OA\Get(
        summary: 'Get Cloudflare Tunnel settings',
        description: 'Get Cloudflare Tunnel settings for a server owned by the authenticated team.',
        path: '/servers/{uuid}/cloudflare-tunnel',
        operationId: 'get-server-cloudflare-tunnel',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Cloudflare Tunnel settings.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'is_cloudflare_tunnel', type: 'boolean'),
                        new OA\Property(property: 'ip', type: 'string'),
                        new OA\Property(property: 'ip_previous', type: 'string', nullable: true),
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
        summary: 'Update Cloudflare Tunnel settings',
        description: 'Update Cloudflare Tunnel settings for a server. Setting is_cloudflare_tunnel to false removes the cloudflared container, managed DNS records, and the tunnel, and restores ip_previous when available. Neither this endpoint nor the enable action configures cloudflared on the server; set up the tunnel separately. Setting it to false needs a token with the deploy permission. `warnings` lists the parts that Coolify could not remove. If SSH failed, repeat the request to retry connector removal.',
        path: '/servers/{uuid}/cloudflare-tunnel',
        operationId: 'update-server-cloudflare-tunnel',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                properties: [
                    new OA\Property(property: 'is_cloudflare_tunnel', type: 'boolean'),
                ],
                type: 'object',
            ),
        ),
        responses: [
            new OA\Response(response: 200, description: 'Updated Cloudflare Tunnel settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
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

        if ($server->isLocalhost()) {
            return response()->json(['message' => 'Cloudflare Tunnel cannot be configured on the localhost server.'], 422);
        }

        $validator = customApiValidator($request->all(), [
            'is_cloudflare_tunnel' => 'required|boolean',
        ]);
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

        if (! $request->boolean('is_cloudflare_tunnel')) {
            $result = $this->disableTunnel($request, $server);

            return $result instanceof JsonResponse
                ? $result
                : response()->json([...$this->transform($server->refresh()), 'warnings' => $result]);
        }

        try {
            $server->assertNotTransferredAway();
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }
        $server->settings->is_cloudflare_tunnel = true;
        $server->settings->save();

        auditLog('api.server.cloudflare_tunnel.updated', [
            'team_id' => $teamId,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'is_cloudflare_tunnel' => true,
        ]);

        return response()->json($this->transform($server->refresh()));
    }

    #[OA\Post(
        summary: 'Enable Cloudflare Tunnel (manual)',
        description: 'Mark Cloudflare Tunnel as enabled for a server (matches the UI manual enable). Does not configure cloudflared on the server; set up the tunnel separately.',
        path: '/servers/{uuid}/cloudflare-tunnel/enable',
        operationId: 'enable-server-cloudflare-tunnel',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Cloudflare Tunnel enabled.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function enable(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $server = $this->findServerForTeam($teamId, $request->route('uuid'));
        if (! $server) {
            return response()->json(['message' => 'Server not found.'], 404);
        }

        $this->authorize('update', $server);

        if ($server->isLocalhost()) {
            return response()->json(['message' => 'Cloudflare Tunnel cannot be configured on the localhost server.'], 422);
        }

        try {
            $server->assertNotTransferredAway();
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        $server->settings->is_cloudflare_tunnel = true;
        $server->settings->save();

        auditLog('api.server.cloudflare_tunnel.enabled', [
            'team_id' => $teamId,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);

        return response()->json([
            'message' => 'Cloudflare Tunnel enabled.',
            ...$this->transform($server->refresh()),
        ]);
    }

    #[OA\Post(
        summary: 'Disable Cloudflare Tunnel',
        description: 'Disable Cloudflare Tunnel: remove the cloudflared container, managed DNS records, and the tunnel, clear the tunnel ID, and restore ip_previous when available. Needs a token with the deploy permission. `warnings` lists the parts that Coolify could not remove. If SSH failed, repeat the request to retry connector removal.',
        path: '/servers/{uuid}/cloudflare-tunnel/disable',
        operationId: 'disable-server-cloudflare-tunnel',
        security: [['bearerAuth' => []]],
        tags: ['Servers'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Server UUID', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Cloudflare Tunnel disabled.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function disable(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $server = $this->findServerForTeam($teamId, $request->route('uuid'));
        if (! $server) {
            return response()->json(['message' => 'Server not found.'], 404);
        }

        $this->authorize('update', $server);

        if ($server->isLocalhost()) {
            return response()->json(['message' => 'Cloudflare Tunnel cannot be configured on the localhost server.'], 422);
        }

        $previousIp = $server->ip;
        $warnings = $this->disableTunnel($request, $server);
        if ($warnings instanceof JsonResponse) {
            return $warnings;
        }
        $server->refresh();

        return response()->json([
            'message' => $server->ip === $previousIp
                ? 'Cloudflare Tunnel disabled.'
                : 'Cloudflare Tunnel disabled. Server IP restored to its previous IP address.',
            ...$this->transform($server),
            'warnings' => $warnings,
        ]);
    }

    /**
     * Disables the tunnel like the UI. Does nothing when the server has no tunnel, so a client can repeat the request.
     *
     * @return JsonResponse|list<string> the error response, or the warnings about parts that stay
     */
    private function disableTunnel(Request $request, Server $server): JsonResponse|array
    {
        if (! $server->settings->is_cloudflare_tunnel
            && blank($server->settings->cloudflare_tunnel_id)
            && ! $server->settings->cloudflare_connector_cleanup_pending) {
            return [];
        }
        if ($forbidden = $this->deployAbilityForbiddenResponse($request, self::DISABLE_NEEDS_DEPLOY)) {
            return $forbidden;
        }

        try {
            $toasts = DisableCloudflareTunnel::make()->handle(
                $server,
                app(CloudflareTunnelService::class),
                auditEvent: 'api.server.cloudflare_tunnel.disabled',
            );
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        // The messages are HTML for the UI.
        return collect($toasts)
            ->filter(fn (array $toast): bool => $toast[0] === 'warning')
            ->map(fn (array $toast): string => htmlToPlainText($toast[1]))
            ->values()
            ->all();
    }
}
