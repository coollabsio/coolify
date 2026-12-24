<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Models\NodeWorkload;
use App\Support\ClusterDatabaseSsl;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Symfony\Component\HttpFoundation\StreamedResponse;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The v4 SSL configuration of a cluster database on its General page (decision 0034): SSL on or
 * off, the SSL mode, the SSL host names, the certificate, and the CA of the cluster. A change
 * applies at the next deploy of the database.
 */
class DatabaseSsl extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public bool $enableSsl = false;

    public ?string $sslMode = null;

    public string $sslHostNames = '';

    /** The public CA certificate of the cluster, shown read-only. */
    public string $caCertificatePem = '';

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        abort_unless($workload->isDatabase(), 404);
        $this->workload = $workload;
        $this->loadSettings();
    }

    public function instantSaveSSL(): void
    {
        $this->save(fn (): NodeWorkload => ClusterDatabaseSsl::saveMode($this->workload, $this->enableSsl, $this->sslMode));
    }

    public function saveSslHostNames(): void
    {
        $this->save(fn (): NodeWorkload => ClusterDatabaseSsl::save($this->workload, ['ssl_host_names' => $this->sslHostNames]));
    }

    public function regenerateSslCertificate(): void
    {
        $this->authorize('update', $this->workload);
        $this->regenerate(fn (): string => ClusterDatabaseSsl::regenerate($this->workload));
    }

    public function regenerateCaCertificate(): void
    {
        $this->regenerate(fn (): string => ClusterDatabaseSsl::regenerateCa($this->workload, auth()->user()));
    }

    /** @param  callable(): string  $regenerate  Answers the text of the success toast. */
    private function regenerate(callable $regenerate): void
    {
        try {
            $message = $regenerate();
            $this->loadSettings();
            $this->dispatch('success', $message);
            $this->dispatch('databaseSslUpdated');
        } catch (AuthorizationException|HttpExceptionInterface $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** The CA certificate is public, so `view` on the database is sufficient. */
    public function downloadCaCertificate(): ?StreamedResponse
    {
        $this->authorize('view', $this->workload);
        $ca = ClusterDatabaseSsl::caCertificate($this->workload);
        if ($ca === null) {
            $this->dispatch('error', 'The cluster has no CA certificate yet. Enable SSL to create it.');

            return null;
        }
        $pem = $ca->ssl_certificate;

        return response()->streamDownload(function () use ($pem): void {
            echo $pem;
        }, 'coolify-ca.crt', ['Content-Type' => 'application/x-x509-ca-cert']);
    }

    /** @param  callable(): NodeWorkload  $save */
    private function save(callable $save): void
    {
        $this->authorize('update', $this->workload);
        try {
            $this->resetErrorBag();
            $this->workload = $save();
            $this->loadSettings();
            $this->dispatch('success', ClusterDatabaseSsl::SAVED);
            $this->dispatch('databaseSslUpdated');
        } catch (ValidationException $exception) {
            $this->loadSettings();
            throw $exception;
        } catch (Throwable $exception) {
            $this->loadSettings();
            handleError($exception, $this);
        }
    }

    private function loadSettings(): void
    {
        $this->fill(ClusterDatabaseSsl::values($this->workload));
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.database-ssl', [
            'databaseType' => $this->workload->database_type,
            ...ClusterDatabaseSsl::viewData($this->workload, auth()->user()),
        ]);
    }
}
