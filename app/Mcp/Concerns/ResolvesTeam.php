<?php

namespace App\Mcp\Concerns;

use App\Enums\AccessLevel;
use App\Http\Middleware\EnsureTokenBelongsToCurrentTeamMember;
use App\Models\AuditEvent;
use App\Models\Server;
use App\Services\Access\AccessResolver;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Str;
use Laravel\Mcp\Request;
use Laravel\Mcp\Response;

trait ResolvesTeam
{
    protected function ensureAbility(Request $request, string $ability = 'read', ?string $tool = null): ?Response
    {
        $user = $request->user();
        if (! $user) {
            $this->auditMcpTool($request, $tool, 'denied', ['reason' => 'unauthenticated']);

            return Response::error('Unauthenticated.');
        }

        $token = $user->currentAccessToken();
        if (! $token || $token->team_id === null) {
            $this->auditMcpTool($request, $tool, 'denied', ['reason' => 'invalid_token']);

            return Response::error('Invalid token.');
        }

        // Same check as api.token.team, for tools that run without the HTTP middleware.
        if (! EnsureTokenBelongsToCurrentTeamMember::tokenWithinCreatorAccess($user, $token, (int) $token->team_id)) {
            $this->auditMcpTool($request, $tool, 'denied', [
                'reason' => 'token_exceeds_access',
                'required_ability' => $ability,
            ]);

            return Response::error(EnsureTokenBelongsToCurrentTeamMember::EXCEEDS_ACCESS_MESSAGE);
        }

        if ($token->can('root') || $token->can($ability)) {
            return null;
        }

        $this->auditMcpTool($request, $tool, 'denied', [
            'reason' => 'missing_ability',
            'required_ability' => $ability,
        ]);

        return Response::error("Missing required permissions: {$ability}");
    }

    /**
     * Destructive tools must call this so agents cannot cause damage or downtime without an explicit confirm=true.
     */
    protected function ensureConfirmed(Request $request, string $action): ?Response
    {
        if (filter_var($request->get('confirm'), FILTER_VALIDATE_BOOLEAN)) {
            return null;
        }

        return $this->mcpError($request, "{$action} requires confirm=true.");
    }

    /**
     * Same rule as the `useTeamCredentials` gate, for the team of the token: tools that use a team credential,
     * such as the installation token of a GitHub app, need write access on the whole team.
     */
    protected function ensureTeamCredentials(Request $request, int $teamId, ?string $tool = null): ?Response
    {
        if (app(AccessResolver::class)->allowsTeamWide($request->user(), AccessLevel::Write, $teamId)) {
            return null;
        }

        $this->auditMcpTool($request, $tool, 'denied', ['reason' => 'team_credentials']);

        return Response::error('You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.');
    }

    /**
     * Same rule as the REST API (ApiSensitiveData): a root or read:sensitive token of a team admin or owner.
     */
    protected function canReadSensitiveData(Request $request): bool
    {
        $user = $request->user();
        $token = $user?->currentAccessToken();
        if (! $token || ! ($token->can('root') || $token->can('read:sensitive'))) {
            return false;
        }

        return $token->team_id !== null && $user->isAdminOfTeam((int) $token->team_id);
    }

    protected function resolveTeamId(Request $request): ?int
    {
        $user = $request->user();
        $token = $user?->currentAccessToken();
        $teamId = $token?->team_id;

        if (! $user || is_null($teamId) || ! $user->teams()->where('teams.id', $teamId)->exists()) {
            return null;
        }

        return (int) $teamId;
    }

    /**
     * Servers of the team. A token or member limited to some projects, environments, or resources sees only
     * the servers of its token server grants.
     *
     * @return Builder<Server>
     */
    protected function visibleServers(Request $request, int $teamId): Builder
    {
        $scopedServerUuids = app(AccessResolver::class)->scopedServerUuids($request->user(), $teamId);

        return Server::whereTeamId($teamId)
            ->when($scopedServerUuids !== null, fn (Builder $query) => $query->whereIn('uuid', $scopedServerUuids));
    }

    protected function mcpSuccess(Request $request, Response $response, array $context = []): Response
    {
        $this->auditMcpTool($request, $this->name ?? null, 'success', $context);

        return $response;
    }

    protected function mcpError(Request $request, string $message, array $context = []): Response
    {
        $this->auditMcpTool($request, $this->name ?? null, 'error', $context + ['reason' => $message]);

        return Response::error($message);
    }

    protected function auditMcpTool(Request $request, ?string $tool, string $outcome, array $context = []): void
    {
        auditLog('mcp.tool.called', [
            'tool' => $tool ?: 'unknown',
            'team_id' => $this->resolveTeamId($request),
            'outcome' => $outcome,
            // The context repeats tool arguments of the client. Redact it first, so a cut cannot hide a credential.
            ...$this->limitMcpAuditContext(AuditEvent::redactContext($context)),
        ]);
    }

    /**
     * Shortens each value to 255 characters (1000 for the reason, which can quote a validation error), so the
     * arguments of one tool call cannot fill the audit log and the audit events. A list or object is stored as
     * JSON text, after redaction.
     *
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    private function limitMcpAuditContext(array $context): array
    {
        $limited = [];
        foreach ($context as $key => $value) {
            if (is_array($value) || is_object($value)) {
                $value = (string) json_encode($value, JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE);
            }
            $limited[$key] = is_string($value) ? Str::limit($value, $key === 'reason' ? 1000 : 255, '') : $value;
        }

        return $limited;
    }
}
