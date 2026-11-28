<?php

namespace App\Actions\Node;

use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\SslCertificate;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the SSL settings of a cluster database (decision 0034) and issues its certificate. The
 * database gets the change at its next deploy, like the other settings of the General page. The
 * caller authorizes `update` on the database.
 */
class UpdateNodeDatabaseSsl
{
    use AsAction;

    public const MAX_HOST_NAMES = 32;

    /**
     * @param  array{enable_ssl?: mixed, ssl_mode?: mixed, ssl_host_names?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(NodeWorkload $workload, array $input): NodeWorkload
    {
        if (! $workload->isDatabase() || ! $workload->database_type->supportsSsl()) {
            throw ValidationException::withMessages(['enable_ssl' => 'SSL is not available for this database type yet.']);
        }
        $modes = array_keys($workload->database_type->sslModes());
        $validated = Validator::make($input, [
            'enable_ssl' => ['sometimes', 'boolean'],
            'ssl_mode' => $modes === [] ? ['sometimes', 'nullable', 'prohibited'] : ['sometimes', 'nullable', 'string', Rule::in($modes)],
            'ssl_host_names' => ['sometimes', 'nullable', 'string', 'max:4096'],
        ], [
            'ssl_mode.prohibited' => 'This database type has no SSL mode.',
        ])->validate();

        if (array_key_exists('ssl_host_names', $validated)) {
            $validated['ssl_host_names'] = self::normalizedHostNames((string) $validated['ssl_host_names']);
        }
        if (array_key_exists('enable_ssl', $validated)) {
            $validated['enable_ssl'] = (bool) $validated['enable_ssl'];
        }
        if (array_key_exists('ssl_mode', $validated) && $validated['ssl_mode'] === null) {
            unset($validated['ssl_mode']);
        }
        $workload->fill($validated);
        if ($modes !== [] && blank($workload->ssl_mode)) {
            $workload->ssl_mode = $workload->database_type->defaultSslMode();
        }
        $workload->save();
        if ($workload->usesDatabaseSsl()) {
            EnsureNodeDatabaseSslCertificate::run($workload);
        }

        return $workload->refresh();
    }

    /**
     * Each name is a DNS name or an IP address, separated by commas, spaces, or new lines.
     *
     * @throws ValidationException
     */
    public static function normalizedHostNames(string $value): ?string
    {
        $names = collect(preg_split('/[\s,]+/', strtolower(trim($value))) ?: [])->filter()->unique()->values();
        if ($names->count() > self::MAX_HOST_NAMES) {
            throw ValidationException::withMessages(['ssl_host_names' => 'Add at most '.self::MAX_HOST_NAMES.' SSL host names.']);
        }
        $invalid = $names->reject(fn (string $name): bool => filter_var($name, FILTER_VALIDATE_IP) !== false
            || preg_match('/\A(?=.{1,253}\z)(\*\.)?[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\z/', $name) === 1);
        if ($invalid->isNotEmpty()) {
            throw ValidationException::withMessages(['ssl_host_names' => 'Each SSL host name must be a DNS name or an IP address: '.$invalid->implode(', ').' is not.']);
        }

        return $names->isEmpty() ? null : $names->implode(',');
    }

    /**
     * Makes a new CA for the cluster and new certificates for each database of the cluster that has
     * SSL. The databases get them at their next deploy. The caller authorizes `update` on the cluster.
     *
     * @return int The number of new database certificates.
     */
    public static function regenerateClusterCa(NodeCluster $cluster): int
    {
        EnsureNodeDatabaseSslCertificate::clusterCa($cluster, regenerate: true);

        return app(AccessResolver::class)->withoutVisibilityScope(fn (): int => NodeWorkload::query()
            ->whereKey(SslCertificate::query()->where('node_cluster_id', $cluster->id)->where('resource_type', NodeWorkload::class)->pluck('resource_id'))
            ->where('enable_ssl', true)
            ->get()
            ->filter(fn (NodeWorkload $workload): bool => EnsureNodeDatabaseSslCertificate::run($workload, force: true) !== null)
            ->count());
    }
}
