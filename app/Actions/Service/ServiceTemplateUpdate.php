<?php

namespace App\Actions\Service;

use App\Models\Service;
use App\Models\ServiceTemplateRevision;
use App\Services\ComposeDiff;
use App\Services\TemplateUpdateChecker;
use Carbon\CarbonImmutable;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;

/**
 * The Template page of a one-click service: Livewire Project\Service\TemplateUpdate and its Svelte section
 * (Sections\ServiceTemplateSection). Compares the compose of the service with the latest version of its template,
 * merges the selected changes, and saves a new compose while it keeps the previous one in the revision history.
 * The callers authorize `update` before they save.
 */
class ServiceTemplateUpdate
{
    /**
     * The template entry of the service in the template catalog, or null for a service without a known template.
     *
     * @return array<string, mixed>|null
     */
    public static function template(Service $service): ?array
    {
        $entry = get_service_templates()[$service->service_type] ?? null;

        return $entry === null ? null : (array) $entry;
    }

    public static function latestCompose(Service $service): ?string
    {
        $compose = data_get(self::template($service), 'compose');
        if (! is_string($compose)) {
            return null;
        }

        $decoded = base64_decode($compose, true);

        return $decoded === false ? null : $decoded;
    }

    public static function latestUpdatedAt(Service $service): ?string
    {
        $raw = data_get(self::template($service), 'template_last_updated_at');
        if (! is_string($raw) || $raw === '') {
            return null;
        }

        try {
            return CarbonImmutable::parse($raw)->format('M j, Y');
        } catch (\Throwable) {
            return null;
        }
    }

    /**
     * @return array<int, array{index: int, lines: array<int, array{type: string, text: string}>}>
     */
    public static function hunks(Service $service): array
    {
        $latest = self::latestCompose($service);
        if ($latest === null) {
            return [];
        }

        return ComposeDiff::hunks((string) $service->docker_compose_raw, $latest);
    }

    /**
     * The current compose with the accepted hunks of the latest template applied.
     *
     * @param  array<int, int>  $accepted  hunk indexes
     */
    public static function merged(Service $service, array $accepted): string
    {
        $latest = self::latestCompose($service);
        if ($latest === null) {
            return (string) $service->docker_compose_raw;
        }

        return ComposeDiff::apply((string) $service->docker_compose_raw, $latest, array_map('intval', $accepted));
    }

    /**
     * The first content of the inline editor: the merge of the selected hunks, or the latest template (the current
     * compose when there is no template) when no hunk is selected.
     *
     * @param  array<int, int>  $accepted  hunk indexes
     */
    public static function editorSeed(Service $service, array $accepted): string
    {
        if ($accepted !== []) {
            return self::merged($service, $accepted);
        }

        $latest = (string) self::latestCompose($service);

        return $latest !== '' ? $latest : (string) $service->docker_compose_raw;
    }

    /**
     * True when the template catalog moved past the version that the user reviewed: hunk indexes and editor content
     * belong to the reviewed version, so nothing is applied.
     */
    public static function templateChanged(Service $service, ?string $reviewedHash): bool
    {
        return TemplateUpdateChecker::currentHash($service->service_type) !== $reviewedHash;
    }

    /** @return Collection<int, ServiceTemplateRevision> */
    public static function revisions(Service $service): Collection
    {
        return $service->templateRevisions()->limit(ServiceTemplateRevision::KEEP)->get();
    }

    /**
     * Saves the compose and keeps the previous one in the revision history. A restored revision becomes the current
     * compose, so it leaves the history. Returns the error message of a compose that is not valid (nothing is saved),
     * or null after the save. Other errors are thrown.
     */
    public static function persist(Service $service, string $compose, ?string $newHash, ?ServiceTemplateRevision $restoring = null): ?string
    {
        try {
            validateDockerComposeForInjection($compose);
        } catch (\Throwable $e) {
            return 'The compose is not valid: '.$e->getMessage();
        }

        // parse() materializes any new env vars via firstOrCreate, so values
        // the user has already set are never overwritten.
        DB::transaction(function () use ($service, $compose, $newHash, $restoring): void {
            $service->templateRevisions()->create([
                'docker_compose_raw' => (string) $service->docker_compose_raw,
                'template_reference_hash' => $service->template_reference_hash,
            ]);
            $restoring?->delete();
            $service->templateRevisions()->skip(ServiceTemplateRevision::KEEP)->take(PHP_INT_MAX)->get()->each->delete();

            $service->docker_compose_raw = $compose;
            $service->template_reference_hash = $newHash;
            $service->template_dismissed_hash = null;
            $service->save();
            $service->parse();
        });

        $service->refresh();

        return null;
    }
}
