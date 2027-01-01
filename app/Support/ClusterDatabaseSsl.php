<?php

namespace App\Support;

use App\Actions\Node\EnsureNodeDatabaseSslCertificate;
use App\Actions\Node\UpdateNodeDatabaseSsl;
use App\Models\NodeWorkload;
use App\Models\SslCertificate;
use App\Models\User;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The `SSL configuration` card of the General page of a cluster database (decision 0034), for both UIs: Livewire
 * Project\ClusterApplication\DatabaseSsl and Sections\ClusterDatabaseGeneralSection (Svelte). A change applies at the
 * next deploy of the database.
 */
final class ClusterDatabaseSsl
{
    public const SAVED = 'SSL configuration updated. Redeploy the database to apply changes.';

    public const REGENERATED = 'SSL certificates regenerated. Redeploy the database to apply changes.';

    /**
     * The form values, and the public CA certificate of the cluster.
     *
     * @return array{enableSsl: bool, sslMode: ?string, sslHostNames: string, caCertificatePem: string}
     */
    public static function values(NodeWorkload $workload): array
    {
        return [
            'enableSsl' => $workload->enable_ssl === true,
            'sslMode' => $workload->databaseSslMode(),
            'sslHostNames' => implode(', ', $workload->sslHostNames()),
            'caCertificatePem' => (string) self::caCertificate($workload)?->ssl_certificate,
        ];
    }

    /**
     * @return array{certificateValidUntil: ?CarbonInterface, certificateNames: list<string>, caCertificate: bool, caValidUntil: ?CarbonInterface, canRegenerateCa: bool}
     */
    public static function viewData(NodeWorkload $workload, ?User $user): array
    {
        $certificate = $workload->usesDatabaseSsl() ? $workload->sslCertificate() : null;
        $ca = self::caCertificate($workload);
        $cluster = $workload->cluster();

        return [
            'certificateValidUntil' => $certificate?->valid_until,
            'certificateNames' => $certificate?->subject_alternative_names ?? [],
            'caCertificate' => $ca !== null,
            'caValidUntil' => $ca?->valid_until,
            'canRegenerateCa' => $cluster !== null && ($user?->can('update', $cluster) ?? false),
        ];
    }

    /**
     * The caller authorizes `update` on the database.
     *
     * @param  array{enable_ssl?: mixed, ssl_mode?: mixed, ssl_host_names?: mixed}  $input
     *
     * @throws ValidationException With the names of the form fields.
     */
    public static function save(NodeWorkload $workload, array $input): NodeWorkload
    {
        try {
            return UpdateNodeDatabaseSsl::run($workload, $input);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())->mapWithKeys(fn (array $messages, string $key): array => [
                match ($key) {
                    'ssl_mode' => 'sslMode',
                    'ssl_host_names' => 'sslHostNames',
                    default => 'enableSsl',
                } => $messages,
            ])->all());
        }
    }

    /** SSL on or off, with the mode of an engine that has modes. */
    public static function saveMode(NodeWorkload $workload, mixed $enabled, mixed $mode): NodeWorkload
    {
        return self::save($workload, ['enable_ssl' => $enabled, ...($workload->database_type->sslModes() === [] ? [] : ['ssl_mode' => $mode])]);
    }

    /** The caller authorizes `update` on the database. */
    public static function regenerate(NodeWorkload $workload): string
    {
        if (! $workload->usesDatabaseSsl()) {
            throw new RuntimeException('SSL is off for this database.');
        }
        EnsureNodeDatabaseSslCertificate::run($workload, force: true);

        return self::REGENERATED;
    }

    /** Makes a new CA for the cluster, which needs `update` on the cluster. */
    public static function regenerateCa(NodeWorkload $workload, User $user): string
    {
        $cluster = $workload->cluster();
        abort_if($cluster === null, 404);
        Gate::forUser($user)->authorize('update', $cluster);
        $count = UpdateNodeDatabaseSsl::regenerateClusterCa($cluster);

        return "The CA certificate of the cluster is new, and {$count} database certificates of the cluster are new. Redeploy each database with SSL to apply the change.";
    }

    public static function caCertificate(NodeWorkload $workload): ?SslCertificate
    {
        $cluster = $workload->cluster();

        return $cluster === null ? null : SslCertificate::query()
            ->where('node_cluster_id', $cluster->id)
            ->where('is_ca_certificate', true)
            ->first();
    }
}
