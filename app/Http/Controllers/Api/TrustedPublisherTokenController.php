<?php

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Services\TrustedPublishers\TrustedPublisherException;
use App\Services\TrustedPublishers\TrustedPublisherTokenExchange;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use OpenApi\Attributes as OA;

class TrustedPublisherTokenController extends Controller
{
    #[OA\Post(
        summary: 'Exchange OIDC token',
        description: 'Exchange an OIDC ID token of a CI provider (for example GitHub Actions or GitLab CI) for a short-lived API token of a matching trusted publisher. No API token is needed.',
        path: '/auth/oidc/token',
        operationId: 'exchange-oidc-token',
        security: [],
        tags: ['Authentication'],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                type: 'object',
                required: ['token'],
                properties: [
                    new OA\Property(property: 'token', type: 'string', maxLength: 16384, description: 'The OIDC ID token (JWT) of the CI job.'),
                    new OA\Property(property: 'publisher', type: 'string', maxLength: 255, nullable: true, description: 'The UUID of the trusted publisher. Set it, so that the publishers of other teams have no effect on the exchange.'),
                ],
            ),
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'A short-lived API token.',
                content: new OA\JsonContent(
                    type: 'object',
                    properties: [
                        new OA\Property(property: 'access_token', type: 'string'),
                        new OA\Property(property: 'token_type', type: 'string', example: 'Bearer'),
                        new OA\Property(property: 'expires_in', type: 'integer', example: 900),
                    ],
                ),
            ),
            new OA\Response(
                response: 401,
                description: 'No trusted publisher accepts the token.',
                content: new OA\JsonContent(
                    type: 'object',
                    properties: [
                        new OA\Property(property: 'message', type: 'string', example: 'No trusted publisher matches this token.'),
                    ],
                ),
            ),
            new OA\Response(response: 403, description: 'The API is disabled or the IP address is not allowed.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
            new OA\Response(response: 429, description: 'Too many requests.'),
        ],
    )]
    public function exchange(Request $request, TrustedPublisherTokenExchange $exchange): JsonResponse
    {
        $validator = Validator::make($request->post(), [
            'token' => 'required|string|max:16384',
            'publisher' => 'nullable|string|max:255',
        ]);
        if ($validator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $validator->errors()], 422);
        }

        try {
            $token = $exchange->exchange($validator->validated()['token'], $validator->validated()['publisher'] ?? null);
        } catch (TrustedPublisherException $e) {
            auditLog('api.trusted_publisher.token_rejected', [
                'reason' => $e->reason,
                'issuer' => $e->issuer === null ? null : Str::limit($e->issuer, 255),
                'detail' => $e->detail,
            ], 'warning');

            return response()->json(['message' => $e->getMessage()], 401);
        }

        return response()->json([
            'access_token' => $token->plainTextToken,
            'token_type' => 'Bearer',
            'expires_in' => $token->accessToken->expires_at->getTimestamp() - now()->getTimestamp(),
        ]);
    }
}
