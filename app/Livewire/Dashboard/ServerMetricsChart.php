<?php

namespace App\Livewire\Dashboard;

use App\Actions\Server\LoadDashboardMetrics;
use App\Models\Server;
use Illuminate\Contracts\View\View;
use Livewire\Attributes\Isolate;
use Livewire\Component;

/**
 * Each chart sends its own request, so one slow server does not delay the charts of the other servers.
 */
#[Isolate]
class ServerMetricsChart extends Component
{
    public Server $server;

    public function loadData(): void
    {
        $metrics = LoadDashboardMetrics::run($this->server);
        if ($metrics !== null) {
            $this->dispatch("dashboard-server-metrics-{$this->server->uuid}", $metrics);
        }
    }

    public function render(): View
    {
        return view('livewire.dashboard.server-metrics-chart');
    }
}
