<?php

namespace App\Console\Commands;

use App\Console\ApiPilotCommand;
use App\Models\AuditEvent;

class EncodeProjectChanges extends ApiPilotCommand
{
    protected $signature = 'api:encode-project-changes';

    // Both old and new values can contain 255 escaped Unicode characters.
    protected const MAX_INPUT = 16384;

    protected function processReport(array $report): int
    {
        $changes = $report['changes'] ?? null;
        if (($report['method'] ?? null) !== 'PATCH' || ! is_string($report['project_name'] ?? null)
            || ! is_array($changes) || ! $changes || array_diff(array_keys($changes), ['name', 'description'])) {
            return self::INVALID;
        }

        foreach ($changes as $change) {
            if (! is_array($change) || count($change) !== 2) {
                return self::INVALID;
            }
            foreach (['old', 'new'] as $side) {
                if (! array_key_exists($side, $change) || ($change[$side] !== null && ! is_string($change[$side]))) {
                    return self::INVALID;
                }
            }
        }

        // Use the same redaction and encrypted cast as Auditable. Go owns the database transaction.
        $event = new AuditEvent;
        $event->changes = AuditEvent::redact($changes);
        $this->output->write(json_encode([
            'changes' => $event->getAttributes()['changes'],
            'project_name' => AuditEvent::redact($report['project_name']),
        ], JSON_THROW_ON_ERROR));

        return self::SUCCESS;
    }
}
