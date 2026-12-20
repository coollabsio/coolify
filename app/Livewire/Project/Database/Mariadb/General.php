<?php

namespace App\Livewire\Project\Database\Mariadb;

use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabaseProxy;
use App\Models\Server;
use App\Models\StandaloneMariadb;
use App\Rules\DockerImageFormat;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ValidationPatterns;
use Exception;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class General extends Component
{
    use AuthorizesRequests;

    public ?Server $server = null;

    public StandaloneMariadb $database;

    public string $name;

    public ?string $description = null;

    public string $mariadbRootPassword;

    public string $mariadbUser;

    public string $mariadbPassword;

    public string $mariadbDatabase;

    public ?string $mariadbConf = null;

    public string $image;

    public ?string $portsMappings = null;

    public ?bool $isPublic = null;

    public mixed $publicPort = null;

    public mixed $publicPortTimeout = 3600;

    public bool $isLogDrainEnabled = false;

    public ?string $customDockerRunOptions = null;

    public bool $isPasswordHiddenForMember = false;

    protected function rules(): array
    {
        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'mariadbRootPassword' => ValidationPatterns::databasePasswordRules(
                enforcePattern: $this->mariadbRootPassword !== $this->database->mariadb_root_password,
            ),
            'mariadbUser' => ValidationPatterns::databaseIdentifierRules(
                enforcePattern: $this->mariadbUser !== $this->database->mariadb_user,
            ),
            'mariadbPassword' => ValidationPatterns::databasePasswordRules(
                enforcePattern: $this->mariadbPassword !== $this->database->mariadb_password,
            ),
            'mariadbDatabase' => ValidationPatterns::databaseIdentifierRules(
                enforcePattern: $this->mariadbDatabase !== $this->database->mariadb_database,
            ),
            'mariadbConf' => 'nullable',
            'image' => ['required', 'string', 'max:255', new DockerImageFormat],
            'portsMappings' => ValidationPatterns::portMappingRules(),
            'isPublic' => 'nullable|boolean',
            'publicPort' => 'nullable|required_if:isPublic,true|integer|min:1|max:65535',
            'publicPortTimeout' => 'nullable|integer|min:1',
            'isLogDrainEnabled' => 'nullable|boolean',
            'customDockerRunOptions' => 'nullable',
        ];
    }

    protected function messages(): array
    {
        return array_merge(
            ValidationPatterns::combinedMessages(),
            ValidationPatterns::portMappingMessages(),
            [
                'name.required' => 'The Name field is required.',
                ...ValidationPatterns::databasePasswordMessages('mariadbRootPassword', 'Root Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mariadbUser', 'MariaDB User'),
                ...ValidationPatterns::databasePasswordMessages('mariadbPassword', 'MariaDB Password'),
                ...ValidationPatterns::databaseIdentifierMessages('mariadbDatabase', 'MariaDB Database'),
                'image.required' => 'The Docker Image field is required.',
                'publicPort.required_if' => 'The Public Port is required when the database is public.',
                'publicPort.integer' => 'The Public Port must be an integer.',
                'publicPort.min' => 'The Public Port must be at least 1.',
                'publicPort.max' => 'The Public Port must not exceed 65535.',
                'publicPortTimeout.integer' => 'The Public Port Timeout must be an integer.',
                'publicPortTimeout.min' => 'The Public Port Timeout must be at least 1.',
            ]
        );
    }

    protected $validationAttributes = [
        'name' => 'Name',
        'description' => 'Description',
        'mariadbRootPassword' => 'Root Password',
        'mariadbUser' => 'User',
        'mariadbPassword' => 'Password',
        'mariadbDatabase' => 'Database',
        'mariadbConf' => 'MariaDB Configuration',
        'image' => 'Image',
        'portsMappings' => 'Port Mapping',
        'isPublic' => 'Is Public',
        'publicPort' => 'Public Port',
        'publicPortTimeout' => 'Public Port Timeout',
        'customDockerRunOptions' => 'Custom Docker Options',
    ];

    public function mount()
    {
        try {
            $this->authorize('view', $this->database);
            $this->syncData();
            $this->server = data_get($this->database, 'destination.server');
            if (! $this->server) {
                $this->dispatch('error', 'Database destination server is not configured.');

                return;
            }
        } catch (Exception $e) {
            return handleError($e, $this);
        }

        $this->isPasswordHiddenForMember = ! ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->database);
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            $this->database->name = $this->name;
            $this->database->description = $this->description;
            $this->database->mariadb_root_password = $this->mariadbRootPassword;
            $this->database->mariadb_user = $this->mariadbUser;
            $this->database->mariadb_password = $this->mariadbPassword;
            $this->database->mariadb_database = $this->mariadbDatabase;
            $this->database->mariadb_conf = $this->mariadbConf;
            $this->database->image = $this->image;
            $this->database->ports_mappings = $this->portsMappings;
            $this->database->is_public = $this->isPublic;
            $this->database->public_port = $this->publicPort ?: null;
            $this->database->public_port_timeout = $this->publicPortTimeout ?: null;
            $this->database->is_log_drain_enabled = $this->isLogDrainEnabled;
            $this->database->custom_docker_run_options = $this->customDockerRunOptions;
            $this->database->save();
            $this->dispatch('name-changed', uuid: $this->database->uuid, name: $this->database->name);
        } else {
            $canSeeCredentials = ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->database);
            $this->name = $this->database->name;
            $this->description = $this->database->description;
            $this->mariadbRootPassword = $canSeeCredentials ? $this->database->mariadb_root_password : '';
            $this->mariadbUser = $this->database->mariadb_user;
            $this->mariadbPassword = $canSeeCredentials ? $this->database->mariadb_password : '';
            $this->mariadbDatabase = $this->database->mariadb_database;
            $this->mariadbConf = $canSeeCredentials ? $this->database->mariadb_conf : null;
            $this->image = $this->database->image;
            $this->portsMappings = $this->database->ports_mappings;
            $this->isPublic = $this->database->is_public;
            $this->publicPort = $this->database->public_port;
            $this->publicPortTimeout = $this->database->public_port_timeout;
            $this->isLogDrainEnabled = $this->database->is_log_drain_enabled;
            $this->customDockerRunOptions = $canSeeCredentials ? $this->database->custom_docker_run_options : null;
        }
    }

    public function instantSaveAdvanced()
    {
        try {
            $this->authorize('update', $this->database);

            if (! $this->server->isLogDrainEnabled()) {
                $this->isLogDrainEnabled = false;
                $this->dispatch('error', 'Log drain is not enabled on the server. Please enable it first.');

                return;
            }
            $this->syncData(true);
            $this->dispatch('success', 'Database updated.');
            $this->dispatch('success', 'You need to restart the service for the changes to take effect.');
        } catch (Exception $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->database);

            if ($this->portsMappings) {
                $this->portsMappings = str($this->portsMappings)->replace(' ', '')->trim()->toString();
            }
            if (str($this->publicPort)->isEmpty()) {
                $this->publicPort = null;
            }
            $this->syncData(true);
            $this->dispatch('success', 'Database updated.');
            $this->dispatch('databaseUpdated');
        } catch (Exception $e) {
            return handleError($e, $this);
        } finally {
            if (is_null($this->database->config_hash)) {
                $this->database->isConfigurationChanged(true);
            } else {
                $this->dispatch('configurationChanged');
            }
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->database);

            if ($this->isPublic && ! $this->publicPort) {
                $this->dispatch('error', 'Public port is required.');
                $this->isPublic = false;

                return;
            }
            if ($this->isPublic && ! str($this->database->status)->startsWith('running')) {
                $this->dispatch('error', 'Database must be started to be publicly accessible.');
                $this->isPublic = false;

                return;
            }
            $this->syncData(true);
            if ($this->isPublic) {
                StartDatabaseProxy::run($this->database);
                if (! $this->database->is_public) {
                    $this->isPublic = false;
                    $this->dispatch('error', "Public port {$this->publicPort} is already in use on the server.");

                    return;
                }
                $this->dispatch('success', 'Database is now publicly accessible.');
            } else {
                StopDatabaseProxy::run($this->database);
                $this->dispatch('success', 'Database is no longer publicly accessible.');
            }
            $this->dispatch('databaseUpdated');
        } catch (\Throwable $e) {
            $this->authorize('update', $this->database);
            $this->isPublic = ! $this->isPublic;
            $this->syncData(true);

            return handleError($e, $this);
        }
    }

    public function refresh(): void
    {
        $this->database->refresh();
        $this->syncData();
    }

    public function render()
    {
        return view('livewire.project.database.mariadb.general');
    }
}
