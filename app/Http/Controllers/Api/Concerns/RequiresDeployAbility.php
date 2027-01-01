<?php

namespace App\Http\Controllers\Api\Concerns;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

/**
 * The `write` permission changes what runs on a server, and the `deploy` permission makes it run. A
 * change that Coolify runs on a server without a deployment needs both, so it needs a token with the
 * deploy permission (or root).
 */
trait RequiresDeployAbility
{
    /**
     * @param  string  $reason  One sentence that tells why the change needs the deploy permission.
     */
    private function deployAbilityForbiddenResponse(Request $request, string $reason): ?JsonResponse
    {
        if ($this->hasDeployAbility($request)) {
            return null;
        }

        return response()->json([
            'message' => "Missing required permissions: deploy. {$reason}",
        ], 403);
    }

    private function hasDeployAbility(Request $request): bool
    {
        return $request->user()->tokenCan('deploy') || $request->user()->tokenCan('root');
    }

    /**
     * What an update of a database does with its public proxy. A new port or timeout of a public database restarts it.
     *
     * @param  array<string, mixed>  $input
     * @return 'start'|'stop'|null
     */
    private function publicProxyChange(array $input, Model $database): ?string
    {
        $wasPublic = (bool) $database->is_public;
        $public = array_key_exists('is_public', $input) ? (bool) $input['is_public'] : $wasPublic;
        if ($public !== $wasPublic) {
            return $public ? 'start' : 'stop';
        }

        $number = fn (mixed $value): ?int => blank($value) ? null : (int) $value;
        foreach (['public_port', 'public_port_timeout'] as $field) {
            if ($public && array_key_exists($field, $input) && $number($input[$field]) !== $number($database->{$field})) {
                return 'start';
            }
        }

        return null;
    }

    /** @param  'start'|'stop'|null  $change  The result of publicProxyChange(). */
    private function publicProxyForbiddenResponse(Request $request, ?string $change, Model $database): ?JsonResponse
    {
        if ($change === null) {
            return null;
        }
        $restarts = $change === 'start' && $database->is_public;

        return $this->deployAbilityForbiddenResponse($request, $restarts
            ? 'Changing the public port or timeout of a public database restarts its proxy on the server, so it needs a token with the deploy permission.'
            : 'Making a database public or private starts or stops its proxy on the server, so it needs a token with the deploy permission.');
    }
}
