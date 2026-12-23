<?php

namespace App\Console\Commands;

use App\Console\ApiPilotCommand;
use App\Models\AuditEvent;
use Illuminate\Support\Facades\Log;

class LogAuthFailure extends ApiPilotCommand
{
    protected $signature = 'api:log-auth-failure';

    protected function processReport(array $report): int
    {
        if (! is_int($report['audit_id'] ?? null) || $report['audit_id'] < 1) {
            return self::INVALID;
        }

        $event = AuditEvent::query()
            ->where('source', 'api')
            ->where('resource_type', 'auth')
            ->where('level', 'warning')
            ->whereIn('event', ['api.auth.unauthenticated', 'api.auth.ability_denied', 'api.auth.token_exceeds_access', 'api.auth.policy_denied', 'api.auth.scope_denied'])
            ->find($report['audit_id']);

        if (! $event) {
            return self::INVALID;
        }

        // Go already wrote this event. Only mirror the optional channel in auditLog().
        Log::channel('audit')->warning($event->event, AuditEvent::redactContext([
            'event' => $event->event,
            'ip' => $event->ip_address,
            'ua' => (string) $event->user_agent,
            'user_id' => $event->actor_id,
            'user_email' => $event->actor_email,
            'team_id' => $event->team_id,
            'token_id' => $event->actor_token_id,
            'token_name' => $event->actor_token_name,
            'method' => $report['method'] ?? 'GET',
            'path' => ltrim($report['path'], '/'),
        ] + ($event->metadata ?? [])));

        return self::SUCCESS;
    }
}
