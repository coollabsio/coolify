<?php

namespace App\Actions\Proxy;

use App\Jobs\RenewTraefikCertificateJob;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Renew as P-384" of a certificate on the TLS certificates page of a server: deletes the certificate and restarts
 * the proxy, so that Traefik requests a P-384 certificate (RenewTraefikCertificateJob). The Livewire page
 * (Livewire\Server\Proxy\Certificates) and its Svelte version (Web\Server\ServerProxyCertificatesController) use this
 * action. The caller authorizes `manageProxy` on the server.
 */
class RenewTraefikCertificateAsP384
{
    use AsAction;

    public const CANNOT_RENEW = 'This certificate cannot be renewed as P-384.';

    /**
     * Starts the renewal and answers the success message, or null when the certificate cannot be renewed as P-384.
     */
    public function handle(Server $server, string $certificateId): ?string
    {
        $certificate = collect(GetTraefikCertificates::run($server))->firstWhere('id', $certificateId);
        if ($certificate === null || ! self::canRenew($server, $certificate)) {
            return null;
        }

        RenewTraefikCertificateJob::dispatch($server, $certificateId);
        auditLog('ui.proxy.certificate_renewed', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'domain' => $certificate['main_domain'],
        ]);

        return "The proxy restarts and requests a P-384 certificate for {$certificate['main_domain']}. Refresh this page in a few minutes.";
    }

    /**
     * A Let's Encrypt certificate in use, not P-384 yet, on a proxy that requests P-384 certificates.
     *
     * @param  array{resolver: string, in_use: ?bool, key_type: ?string}  $certificate
     */
    public static function canRenew(Server $server, array $certificate): bool
    {
        return $server->proxyRequestsP384Certificates() === true
            && $certificate['resolver'] === 'letsencrypt'
            && $certificate['in_use'] !== false
            && $certificate['key_type'] !== 'ECDSA P-384';
    }
}
