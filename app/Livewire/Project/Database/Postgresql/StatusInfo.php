<?php

namespace App\Livewire\Project\Database\Postgresql;

use App\Models\StandalonePostgresql;
use App\Support\DatabaseGeneralSettings;
use App\Traits\HasDatabaseStatusInfo;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class StatusInfo extends Component
{
    use AuthorizesRequests;
    use HasDatabaseStatusInfo;

    public StandalonePostgresql $database;

    protected function databaseLabel(): string
    {
        return 'Postgres';
    }

    protected function sslModeOptions(): array
    {
        return DatabaseGeneralSettings::sslModeOptions($this->database);
    }

    protected function sslModeHelper(): string
    {
        return DatabaseGeneralSettings::sslModeHelper($this->database);
    }

    protected function afterRefresh(): void
    {
        $this->sslMode = $this->database->ssl_mode;
    }

    protected function applyExtraSslAttributes(): void
    {
        $this->database->ssl_mode = $this->sslMode;
    }

    public function updatedSslMode(): void
    {
        $this->instantSaveSSL();
    }
}
