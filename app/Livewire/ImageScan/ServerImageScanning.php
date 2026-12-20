<?php

namespace App\Livewire\ImageScan;

use App\Actions\ImageScan\SetServerImageScanning;
use App\Jobs\PrepareImageScannerJob;
use App\Models\Server;
use App\Services\ImageScan\ImageScanningRefused;
use App\Services\ImageScan\ServerScannerSettings;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class ServerImageScanning extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public Server $server;

    public string $scannerMemoryMb = '';

    public string $scannerSyftTimeout = '';

    public string $scannerGrypeTimeout = '';

    public string $scannerCpus = '';

    public string $rescanDays = '';

    public function getListeners()
    {
        return $this->teamChannelListeners([
            'ImageScanUpdated' => 'scanUpdated',
        ]);
    }

    public function mount(string $server_uuid)
    {
        $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('viewSecurity', $this->server);
        $this->fillScannerLimits();
    }

    private function scannerSettings(): ServerScannerSettings
    {
        return new ServerScannerSettings($this->server);
    }

    private function fillScannerLimits(): void
    {
        foreach ($this->scannerSettings()->limitValues() as $property => $value) {
            $this->{$property} = $value;
        }
    }

    public function updatedScannerMemoryMb()
    {
        return $this->saveScannerLimit('scannerMemoryMb');
    }

    public function updatedScannerSyftTimeout()
    {
        return $this->saveScannerLimit('scannerSyftTimeout');
    }

    public function updatedScannerGrypeTimeout()
    {
        return $this->saveScannerLimit('scannerGrypeTimeout');
    }

    public function updatedScannerCpus()
    {
        return $this->saveScannerLimit('scannerCpus');
    }

    public function updatedRescanDays()
    {
        return $this->saveScannerLimit('rescanDays');
    }

    private function saveScannerLimit(string $property)
    {
        $settings = $this->scannerSettings();
        $this->authorize('update', $this->server);

        $validation = $settings->limitValidation($property);
        $this->validate($validation['rules'], $validation['messages']);

        try {
            $this->dispatch('success', $settings->saveLimit($property, $this->{$property}));
        } catch (\Throwable $e) {
            $this->server->settings->refresh();
            $this->fillScannerLimits();

            return handleError($e, $this);
        }
    }

    public function scanUpdated(array $event = []): void
    {
        $resourceUuid = data_get($event, 'resourceUuid');
        if ($resourceUuid !== $this->server->uuid || data_get($event, 'scanUuid') !== PrepareImageScannerJob::SCAN_UUID) {
            $this->skipRender();
        }
    }

    public function enable()
    {
        $this->authorize('update', $this->server);

        try {
            SetServerImageScanning::run($this->server, true);
            $this->auditImageScanning('image_scanning_enabled');
            $this->dispatch('success', 'Image scanning turned on. Coolify is getting the scanner.');
        } catch (ImageScanningRefused $e) {
            $this->dispatch('error', message: $e->getMessage());
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function prepareScanner()
    {
        $this->authorize('update', $this->server);

        try {
            SetServerImageScanning::ensureManagedHere($this->server);
            if (! $this->server->settings->refresh()->is_image_scan_enabled) {
                $this->dispatch('error', message: 'Turn on image scanning first.');

                return;
            }

            SetServerImageScanning::prepareScanner($this->server);
            $this->dispatch('success', 'Coolify is getting the scanner.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function disable()
    {
        $this->authorize('update', $this->server);

        try {
            SetServerImageScanning::run($this->server, false);
            $this->auditImageScanning('image_scanning_disabled');
            $this->dispatch('success', 'Image scanning turned off.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function deleteScannerData()
    {
        $this->authorize('update', $this->server);

        try {
            $refusal = $this->scannerSettings()->deleteScannerData();
            if ($refusal !== null) {
                $this->dispatch('error', message: $refusal);

                return;
            }
            $this->dispatch('success', 'Scanner data deleted.');
        } catch (\Throwable $e) {
            return handleError($e, $this, 'Could not delete the scanner data.');
        }
    }

    private function auditImageScanning(string $action): void
    {
        $this->scannerSettings()->audit($action);
    }

    public function render()
    {
        return view('livewire.image-scan.server-image-scanning', $this->scannerSettings()->viewData());
    }
}
