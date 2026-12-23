<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Proxy\DeleteTraefikAcmeBackup;
use App\Actions\Proxy\DeleteTraefikCertificate;
use App\Actions\Proxy\GetTraefikCertificates;
use App\Actions\Proxy\ListTraefikAcmeBackups;
use App\Actions\Proxy\RenewTraefikCertificateAsP384;
use App\Actions\Proxy\RestoreTraefikAcmeBackup;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
use App\Jobs\RestartProxyJob;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the TLS certificates page of a server (Livewire\Server\Proxy\CertificatesShow with
 * Livewire\Server\Proxy\Certificates). The certificates of acme.json are read over SSH after the page loads (`load`).
 * Each action answers JSON with its toasts and, like the Livewire properties, the lists after the action.
 */
class ServerProxyCertificatesController extends Controller
{
    use AnswersWithToasts;

    public function show(Request $request, string $server_uuid): Response
    {
        // Livewire CertificatesShow::mount().
        $server = $this->server($server_uuid);
        $this->authorize('view', $server);
        $parameters = ['server_uuid' => $server->uuid];

        return Inertia::render('Server/Proxy/Certificates', [
            'title' => 'TLS Certificates | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'isTraefik' => $server->proxyType() === ProxyTypes::TRAEFIK->value,
            'pending' => $server->hasPendingProxyConfiguration(),
            // livewire/server/proxy/certificates.blade.php: the "Request P-384 certificates" callout.
            'requestsP384' => $server->proxyRequestsP384Certificates(),
            'canUpdate' => Gate::allows('update', $server),
            'canManageProxy' => Gate::allows('manageProxy', $server),
            'keepBackups' => ListTraefikAcmeBackups::KEEP,
            'urls' => [
                'load' => route('server.proxy.certificates.load', $parameters, absolute: false),
                'delete' => route('server.proxy.certificates.delete', $parameters, absolute: false),
                'deleteUnused' => route('server.proxy.certificates.delete-unused', $parameters, absolute: false),
                'restoreBackup' => route('server.proxy.certificates.backups.restore', $parameters, absolute: false),
                'deleteBackup' => route('server.proxy.certificates.backups.delete', $parameters, absolute: false),
                'renew' => route('server.proxy.certificates.renew', $parameters, absolute: false),
                'proxy' => route('server.proxy', $parameters, absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Certificates::loadTraefikCertificates() (x-init and Refresh).
     */
    public function load(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $toasts = [];
        $certificates = [];
        try {
            $this->authorize('view', $server);
            $certificates = GetTraefikCertificates::run($server);
        } catch (\Throwable $e) {
            $toasts[] = ['error', null, e($e->getMessage())];
        }

        return $this->answer($server, $toasts, $certificates);
    }

    /**
     * Livewire Certificates::deleteTraefikCertificate().
     */
    public function delete(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $request->validate(['certificateId' => ['required', 'string']]);
            $this->deleted($server, DeleteTraefikCertificate::run($server, [(string) $request->input('certificateId')]));
            $certificates = GetTraefikCertificates::run($server);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->answer($server, [['success', null, 'TLS certificate deleted. Restart Traefik to remove it from the running proxy.']], $certificates);
    }

    /**
     * Livewire Certificates::deleteUnusedTraefikCertificates(): the certificates that no route and no resource uses.
     */
    public function deleteUnused(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $unusedIds = collect(GetTraefikCertificates::run($server))
                ->where('in_use', false)
                ->pluck('id')
                ->all();
            if ($unusedIds === []) {
                return $this->answer($server, [['info', null, 'No unused TLS certificates found.']], GetTraefikCertificates::run($server), withBackups: false);
            }

            $deleted = DeleteTraefikCertificate::run($server, $unusedIds);
            $this->deleted($server, $deleted);
            $certificates = GetTraefikCertificates::run($server);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->answer($server, [['success', null, count($deleted).' unused TLS certificates deleted. Restart Traefik to remove them from the running proxy.']], $certificates);
    }

    /**
     * Livewire Certificates::renewAsP384() ("Renew as P-384", confirmed in the dialog).
     */
    public function renew(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('manageProxy', $server);
        try {
            $request->validate(['certificateId' => ['required', 'string']]);
            $message = RenewTraefikCertificateAsP384::run($server, (string) $request->input('certificateId'));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([$message === null ? ['error', null, RenewTraefikCertificateAsP384::CANNOT_RENEW] : ['success', null, e($message)]]);
    }

    /**
     * Livewire Certificates::restoreTraefikAcmeBackup(): with the checkbox `restartProxyAfterAcmeRestore`, the proxy
     * restarts.
     */
    public function restoreBackup(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('manageProxy', $server);
            $request->validate(['backupName' => ['required', 'string'], 'selectedActions' => ['nullable', 'array'], 'selectedActions.*' => ['string']]);
            $backupName = (string) $request->input('backupName');
            RestoreTraefikAcmeBackup::run($server, $backupName);
            auditLog('ui.proxy.acme_backup_restored', [...$this->auditContext($server), 'backup' => $backupName]);

            // A running Traefik keeps its certificates in memory and can write them back to acme.json.
            if (in_array('restartProxyAfterAcmeRestore', (array) $request->input('selectedActions', []), true)) {
                RestartProxyJob::dispatch($server);
                auditLog('ui.proxy.restarted', $this->auditContext($server));

                return $this->reloaded($server, ['success', null, 'acme.json restored. The proxy is restarting to load the restored certificates.']);
            }
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->reloaded($server, ['success', null, 'acme.json restored. Restart the proxy to load the restored certificates.']);
    }

    /**
     * Livewire Certificates::deleteTraefikAcmeBackup().
     */
    public function deleteBackup(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('manageProxy', $server);
            $request->validate(['backupName' => ['required', 'string']]);
            $backupName = (string) $request->input('backupName');
            DeleteTraefikAcmeBackup::run($server, $backupName);
            auditLog('ui.proxy.acme_backup_deleted', [...$this->auditContext($server), 'backup' => $backupName]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->answer($server, [['success', null, 'acme.json backup deleted.']], null);
    }

    private function server(string $uuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }

    /**
     * After a restore, Livewire reloads the certificates (loadTraefikCertificates()): a read error is a toast too.
     *
     * @param  array{0: string, 1: string|null, 2: string}  $toast
     */
    private function reloaded(Server $server, array $toast): JsonResponse
    {
        $toasts = [];
        $certificates = [];
        try {
            $certificates = GetTraefikCertificates::run($server);
        } catch (\Throwable $e) {
            $toasts[] = ['error', null, e($e->getMessage())];
        }
        $toasts[] = $toast;

        return $this->answer($server, $toasts, $certificates);
    }

    /**
     * Livewire Certificates::certificatesDeleted(): one audit entry per certificate.
     *
     * @param  array<int, array{main_domain: string, resolver: string}>  $certificates
     */
    private function deleted(Server $server, array $certificates): void
    {
        foreach ($certificates as $certificate) {
            auditLog('ui.proxy.certificate_deleted', [
                ...$this->auditContext($server),
                'domain' => $certificate['main_domain'],
                'resolver' => $certificate['resolver'],
            ]);
        }
    }

    /**
     * The JSON answer: the toasts, the certificates (null: unchanged), and the acme.json backups of a user who
     * manages the proxy (Livewire loadTraefikAcmeBackups(); a read error is a toast).
     *
     * @param  list<array{0: string, 1: string|null, 2: string}>  $toasts
     * @param  array<int, array<string, mixed>>|null  $certificates
     */
    private function answer(Server $server, array $toasts, ?array $certificates, bool $withBackups = true): JsonResponse
    {
        $data = [];
        if ($certificates !== null) {
            // Livewire canRenewAsP384(): the "Renew as P-384" action of a row.
            $data['certificates'] = collect($certificates)
                ->map(fn (array $certificate): array => [...$certificate, 'canRenewAsP384' => RenewTraefikCertificateAsP384::canRenew($server, $certificate)])
                ->values()->all();
        }
        if ($withBackups) {
            $backups = [];
            try {
                if (Gate::allows('manageProxy', $server)) {
                    $backups = ListTraefikAcmeBackups::run($server);
                }
            } catch (\Throwable $e) {
                $toasts[] = ['error', null, e($e->getMessage())];
            }
            $data['backups'] = collect($backups)->map(fn (array $backup): array => [...$backup, 'sizeLabel' => formatBytes($backup['size'])])->values()->all();
        }

        return $this->toasts($toasts, $data);
    }

    /**
     * @return array{team_id: int, server_uuid: string, server_name: string}
     */
    private function auditContext(Server $server): array
    {
        return [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ];
    }
}
