<?php

namespace App\Livewire\ImageScan;

use App\Models\Application;
use App\Models\Team;
use App\Services\ImageScan\ScanSettingsScope;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Model;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * Scan rules of one level (instance, team, server or application), saved on change, and the ignores of that level.
 * A null value inherits from the level above. Databases and services have no rules of their own: their scope lists
 * only their ignores (a service with the ignores of its applications and databases). The scope is reloaded and
 * authorized on every request (ScanSettingsScope, shared with Web\ImageScan\ScanSettingsController).
 */
class ScanSettings extends Component
{
    #[Locked]
    public string $scopeType;

    /** Server, application, database, or service uuid, or the team id for the team scope (teams have no uuid). */
    #[Locked]
    public ?string $scopeUuid = null;

    /** Renders the rules without their own card, for a page that puts them inside another card. */
    #[Locked]
    public bool $embedded = false;

    public ?string $gateMode = '';

    public ?string $onScanError = '';

    public ?string $countMedium = '';

    public ?string $appScanEnabled = '1';

    public ?string $buildsByTeam = '';

    public ?string $scanNewServers = '0';

    public function mount(string $scopeType, ?string $scopeUuid = null): void
    {
        $this->scopeType = $scopeType;
        $this->scopeUuid = $scopeUuid;
        $settings = $this->settings();

        $scope = $settings->load();
        if ($settings->isIgnoreOnly()) {
            return;
        }

        $values = $settings->values($scope);
        $this->gateMode = $values['gateMode'];
        $this->onScanError = $values['onScanError'];
        $this->countMedium = $values['countMedium'];
        if ($scope instanceof Application) {
            $this->appScanEnabled = $values['appScanEnabled'];
            $this->buildsByTeam = $values['buildsByTeam'];
        }
        if ($scope instanceof Team) {
            $this->scanNewServers = $values['scanNewServers'];
        }
    }

    public function updatedGateMode(): void
    {
        $this->saveRule('gate_mode', 'gateMode');
    }

    public function updatedOnScanError(): void
    {
        $this->saveRule('on_scan_error', 'onScanError');
    }

    public function updatedCountMedium(): void
    {
        $this->saveRule('count_medium', 'countMedium');
    }

    public function updatedAppScanEnabled(): void
    {
        $settings = $this->settings();
        $application = $settings->load();
        abort_unless($application instanceof Application, 404);
        $settings->authorizeEdit($application);
        $this->validate(['appScanEnabled' => ['required', 'in:1,0']]);

        $settings->saveAppScanEnabled($application, (string) $this->appScanEnabled);
        $this->dispatch('success', 'Saved.');
    }

    public function updatedBuildsByTeam(): void
    {
        $settings = $this->settings();
        $application = $settings->load();
        abort_unless($application instanceof Application, 404);
        $settings->authorizeEdit($application);
        $this->validate(['buildsByTeam' => ['nullable', 'in:1,0']]);

        $settings->saveBuildsByTeam($application, $this->buildsByTeam);
        $this->dispatch('success', 'Saved.');
    }

    public function updatedScanNewServers(): void
    {
        $settings = $this->settings();
        $team = $settings->load();
        abort_unless($team instanceof Team, 404);
        $settings->authorizeEdit($team);
        $this->validate(['scanNewServers' => ['required', 'in:1,0']]);

        $settings->saveScanNewServers($team, (string) $this->scanNewServers);
        $this->dispatch('success', 'Saved.');
    }

    /**
     * Removes an ignore of this level. On a resource page only the ignores of that resource (for a service: of its
     * applications and databases); team-wide ignores are removed on the team settings.
     */
    public function removeIgnore(string $uuid): void
    {
        $settings = $this->settings();
        $settings->removeIgnore($settings->load(), $uuid);
        $this->dispatch('success', 'Removed.');
    }

    private function saveRule(string $column, string $property): void
    {
        $settings = $this->settings();
        abort_if($settings->isIgnoreOnly(), 404);
        $scope = $settings->load();
        $settings->authorizeEdit($scope);

        $this->validate([$property => $settings->ruleValidation($column, $scope)]);

        $refusal = $settings->saveRule($scope, $column, $this->{$property});
        if ($refusal !== null) {
            $this->{$property} = $refusal['value'];
            $this->dispatch('error', $refusal['error']);

            return;
        }
        $this->dispatch('success', 'Saved.');
    }

    private function settings(): ScanSettingsScope
    {
        return new ScanSettingsScope($this->scopeType, $this->scopeUuid);
    }

    public function render(): View
    {
        $settings = $this->settings();
        /** @var Model|null $scope */
        $scope = $settings->load();

        return view('livewire.image-scan.scan-settings', $settings->viewData($scope));
    }
}
