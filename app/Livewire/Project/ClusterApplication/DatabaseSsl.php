<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\EnsureNodeDatabaseSslCertificate;
use App\Actions\Node\UpdateNodeDatabaseSsl;
use App\Models\NodeWorkload;
use App\Models\SslCertificate;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Symfony\Component\HttpFoundation\StreamedResponse;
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
        abort_unless($workload->isDatabase() && $workload->database_type->supportsSsl(), 404);
        $this->workload = $workload;
        $this->loadSettings();
    }

    public function instantSaveSSL(): void
    {
        $this->save(['enable_ssl' => $this->enableSsl, ...($this->workload->database_type->sslModes() === [] ? [] : ['ssl_mode' => $this->sslMode])]);
    }

    public function saveSslHostNames(): void
    {
        $this->save(['ssl_host_names' => $this->sslHostNames]);
    }

    public function regenerateSslCertificate(): void
    {
        $this->authorize('update', $this->workload);
        try {
            if (! $this->workload->usesDatabaseSsl()) {
                $this->dispatch('error', 'SSL is off for this database.');

                return;
            }
            EnsureNodeDatabaseSslCertificate::run($this->workload, force: true);
            $this->loadSettings();
            $this->dispatch('success', 'SSL certificates regenerated. Redeploy the database to apply changes.');
            $this->dispatch('databaseSslUpdated');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function regenerateCaCertificate(): void
    {
        $cluster = $this->workload->cluster();
        abort_if($cluster === null, 404);
        $this->authorize('update', $cluster);
        try {
            $count = UpdateNodeDatabaseSsl::regenerateClusterCa($cluster);
            $this->loadSettings();
            $this->dispatch('success', "The CA certificate of the cluster is new, and {$count} database certificates of the cluster are new. Redeploy each database with SSL to apply the change.");
            $this->dispatch('databaseSslUpdated');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** The CA certificate is public, so `view` on the database is sufficient. */
    public function downloadCaCertificate(): ?StreamedResponse
    {
        $this->authorize('view', $this->workload);
        $ca = $this->caCertificate();
        if ($ca === null) {
            $this->dispatch('error', 'The cluster has no CA certificate yet. Enable SSL to create it.');

            return null;
        }
        $pem = $ca->ssl_certificate;

        return response()->streamDownload(function () use ($pem): void {
            echo $pem;
        }, 'coolify-ca.crt', ['Content-Type' => 'application/x-x509-ca-cert']);
    }

    /** @param array<string, mixed> $input */
    private function save(array $input): void
    {
        $this->authorize('update', $this->workload);
        try {
            $this->resetErrorBag();
            $this->workload = UpdateNodeDatabaseSsl::run($this->workload, $input);
            $this->loadSettings();
            $this->dispatch('success', 'SSL configuration updated. Redeploy the database to apply changes.');
            $this->dispatch('databaseSslUpdated');
        } catch (ValidationException $exception) {
            $this->loadSettings();
            foreach ($exception->errors() as $key => $messages) {
                $this->addError(match ($key) {
                    'ssl_mode' => 'sslMode',
                    'ssl_host_names' => 'sslHostNames',
                    default => 'enableSsl',
                }, $messages[0]);
            }
        } catch (Throwable $exception) {
            $this->loadSettings();
            handleError($exception, $this);
        }
    }

    private function loadSettings(): void
    {
        $this->enableSsl = $this->workload->enable_ssl === true;
        $this->sslMode = $this->workload->databaseSslMode();
        $this->sslHostNames = implode(', ', $this->workload->sslHostNames());
        $this->caCertificatePem = (string) $this->caCertificate()?->ssl_certificate;
    }

    private function caCertificate(): ?SslCertificate
    {
        $cluster = $this->workload->cluster();

        return $cluster === null ? null : SslCertificate::query()
            ->where('node_cluster_id', $cluster->id)
            ->where('is_ca_certificate', true)
            ->first();
    }

    public function render(): View
    {
        $certificate = $this->workload->sslCertificate();
        $ca = $this->caCertificate();
        $cluster = $this->workload->cluster();

        return view('livewire.project.cluster-application.database-ssl', [
            'databaseType' => $this->workload->database_type,
            'certificateValidUntil' => $this->workload->usesDatabaseSsl() ? $certificate?->valid_until : null,
            'certificateNames' => $this->workload->usesDatabaseSsl() ? ($certificate?->subject_alternative_names ?? []) : [],
            'caCertificate' => $ca !== null,
            'caValidUntil' => $ca?->valid_until,
            'canRegenerateCa' => $cluster !== null && (auth()->user()?->can('update', $cluster) ?? false),
        ]);
    }
}
