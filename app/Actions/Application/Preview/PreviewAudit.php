<?php

namespace App\Actions\Application\Preview;

use App\Models\Application;

/**
 * The audit log entries of preview deployments (ui.application.preview_*), shared by the preview actions.
 */
final class PreviewAudit
{
    /**
     * @param  array<int, string>  $changedFields
     */
    public static function record(Application $application, string $event, int $pullRequestId, array $changedFields = []): void
    {
        auditLog($event, array_filter([
            'team_id' => $application->team()?->id,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'pull_request_id' => $pullRequestId,
            'changed_fields' => $changedFields,
        ], fn ($value): bool => $value !== []));
    }
}
