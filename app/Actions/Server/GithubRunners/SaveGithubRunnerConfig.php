<?php

namespace App\Actions\Server\GithubRunners;

use App\Enums\GithubRunnerDockerMode;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\Server;
use App\Rules\DockerImageFormat;
use App\Services\GithubRunner\GithubRunnerApi;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the GitHub Actions runner settings of a server (the "GitHub Runners" page: Livewire\Server\GithubRunners and
 * Web\Server\ServerGithubRunnersController). The caller authorizes `update` on the server and on the GitHub App,
 * validates the fields with rules(), parses the labels with parseLabels(), and checks Sysbox.
 */
class SaveGithubRunnerConfig
{
    use AsAction;

    /** Labels that GitHub or Coolify already set, so they cannot select Coolify runners alone. */
    public const RESERVED_LABELS = ['self-hosted', 'linux', 'x64', 'arm64', 'arm', 'windows', 'macos'];

    public const NEEDS_BUILD_ROLE_MESSAGE = 'GitHub Actions runners need a server with the Builds only or Deployments and builds role.';

    /** Field name => default of the form (the Livewire properties). */
    public const DEFAULTS = [
        'githubAppId' => null,
        'labels' => 'coolify',
        'maxRunners' => 2,
        'dockerMode' => 'none',
        'runnerImage' => null,
        'cpuLimit' => null,
        'memoryLimit' => null,
        'capacityWaitTimeout' => 60,
        'idleTimeout' => 10,
        'jobTimeout' => 360,
        'isDedicated' => false,
        'allowPullRequests' => false,
    ];

    /**
     * @param  array<string, mixed>  $values  the validated fields (DEFAULTS keys)
     * @param  list<string>  $labels  parseLabels() of the labels field
     * @param  (\Closure(string): mixed)|null  $onWarning  Gets each warning before the save (then it is not returned), so it
     *                                                     also shows when the save fails.
     * @return list<string> warnings to show (the runner group)
     */
    public function handle(Server $server, GithubApp $githubApp, array $values, array $labels, ?\Closure $onWarning = null): array
    {
        if (! $server->canBuildApplications()) {
            throw new \RuntimeException(self::NEEDS_BUILD_ROLE_MESSAGE);
        }

        $warnings = [];
        if ($server->githubRunnerConfig()->first()?->is_enabled ?? true) {
            $warnings = self::prepareRunnerGroup($githubApp);
        }
        if ($onWarning !== null) {
            array_map($onWarning, $warnings);
            $warnings = [];
        }

        $config = GithubRunnerConfig::firstOrNew(['server_id' => $server->id]);
        $config->fill([
            'github_app_id' => $githubApp->id,
            'labels' => $labels,
            'max_runners' => $values['maxRunners'],
            'docker_mode' => $values['dockerMode'],
            'runner_image' => filled($values['runnerImage']) ? trim($values['runnerImage']) : null,
            'cpu_limit' => filled($values['cpuLimit']) ? $values['cpuLimit'] : null,
            'memory_limit' => filled($values['memoryLimit']) ? strtolower($values['memoryLimit']) : null,
            'capacity_wait_timeout' => $values['capacityWaitTimeout'],
            'idle_timeout' => $values['idleTimeout'],
            'job_timeout' => $values['jobTimeout'],
            'is_dedicated' => $values['isDedicated'],
            'allow_pull_requests' => $values['allowPullRequests'],
        ]);
        $changedFields = auditChangedFields($config);
        $config->save();
        self::auditConfigSaved($server, $config, $githubApp, $changedFields);

        return $warnings;
    }

    /**
     * Organization GitHub Apps of the server's team. System-wide Apps of other teams are not allowed.
     */
    public static function githubApps(Server $server): Collection
    {
        return GithubApp::query()
            ->where('team_id', $server->team_id)
            ->whereNotNull('app_id')
            ->whereNotNull('installation_id')
            ->whereNotNull('organization')
            ->where('organization', '!=', '')
            ->orderBy('name')
            ->get();
    }

    /**
     * @return array<string, mixed>
     */
    public static function rules(Server $server): array
    {
        return [
            'githubAppId' => ['required', 'integer', Rule::in(self::githubApps($server)->pluck('id')->all())],
            'labels' => ['required', 'string', 'max:1000'],
            'maxRunners' => ['required', 'integer', 'min:1', 'max:32'],
            'dockerMode' => ['required', Rule::enum(GithubRunnerDockerMode::class)],
            'runnerImage' => ['nullable', 'string', 'max:255', new DockerImageFormat],
            'cpuLimit' => ['nullable', 'string', 'regex:/\A\d+(\.\d+)?\z/'],
            'memoryLimit' => ['nullable', 'string', 'regex:/\A\d+[bkmg]?\z/i'],
            'capacityWaitTimeout' => ['required', 'integer', 'min:1', 'max:1440'],
            'idleTimeout' => ['required', 'integer', 'min:1', 'max:1440'],
            'jobTimeout' => ['required', 'integer', 'min:1', 'max:7200'],
            'isDedicated' => ['required', 'boolean'],
            'allowPullRequests' => ['required', 'boolean'],
        ];
    }

    /**
     * The form of a server: the saved configuration, or the defaults with the first ready App.
     *
     * @return array<string, mixed>
     */
    public static function values(Server $server): array
    {
        $config = $server->githubRunnerConfig()->first();
        if (! $config) {
            $apps = self::githubApps($server);

            return [...self::DEFAULTS, 'githubAppId' => ($apps->first(fn (GithubApp $app) => $app->missingRunnerRequirements() === []) ?? $apps->first())?->id];
        }

        return [
            'githubAppId' => $config->github_app_id,
            'labels' => implode(', ', $config->labels ?? []),
            'maxRunners' => $config->max_runners,
            'dockerMode' => $config->docker_mode->value,
            'runnerImage' => $config->runner_image,
            'cpuLimit' => $config->cpu_limit,
            'memoryLimit' => $config->memory_limit,
            'capacityWaitTimeout' => $config->capacity_wait_timeout,
            'idleTimeout' => $config->idle_timeout,
            'jobTimeout' => $config->job_timeout,
            'isDedicated' => $config->is_dedicated,
            'allowPullRequests' => $config->allow_pull_requests,
        ];
    }

    /**
     * @return list<string>
     *
     * @throws ValidationException
     */
    public static function parseLabels(string $labels): array
    {
        $parsed = collect(explode(',', $labels))
            ->map(fn (string $label) => strtolower(trim($label)))
            ->filter()
            ->unique()
            ->values();

        foreach ($parsed as $label) {
            if (! preg_match('/\A[a-z0-9][a-z0-9._-]{0,99}\z/', $label)) {
                throw ValidationException::withMessages(['labels' => "The label \"{$label}\" can only contain letters, numbers, dots, dashes, and underscores."]);
            }
        }

        $custom = $parsed->reject(fn (string $label) => in_array($label, self::RESERVED_LABELS, true))->values();
        if ($custom->isEmpty()) {
            throw ValidationException::withMessages(['labels' => 'Add at least one custom label, for example "coolify". Coolify only takes jobs that ask for a custom label.']);
        }

        return $custom->all();
    }

    /**
     * Creates the runner group when the App can run workflow jobs. An App that is not ready is saved anyway:
     * the page lists what it misses, and the runner group is created when the first job is provisioned.
     *
     * @return list<string> warnings
     */
    public static function prepareRunnerGroup(GithubApp $githubApp): array
    {
        if ($githubApp->missingRunnerRequirements() !== []) {
            return ['The GitHub App is not ready for runners. Coolify cannot take workflow jobs until you update its permissions on GitHub.'];
        }

        $group = (new GithubRunnerApi($githubApp))->ensureRunnerGroup();
        if ($group['is_default']) {
            return ['Runners use the Default runner group of the organization. Check which repositories can use that group on GitHub.'];
        }

        return [];
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    public static function auditContext(Server $server, array $context = []): array
    {
        return array_merge([
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ], $context);
    }

    /**
     * Record a created configuration with its set fields, or the changed field names of an updated one.
     *
     * @param  array<int, string>  $changedFields  Fields changed by the save, captured before it.
     */
    private static function auditConfigSaved(Server $server, GithubRunnerConfig $config, GithubApp $githubApp, array $changedFields): void
    {
        if ($config->wasRecentlyCreated) {
            $changedFields = array_values(array_diff(array_keys($config->getAttributes()), ['id', 'uuid', 'server_id', 'created_at', 'updated_at']));
        }

        if ($changedFields === []) {
            return;
        }

        auditLog($config->wasRecentlyCreated ? 'ui.server.github_runners.created' : 'ui.server.github_runners.updated', self::auditContext($server, [
            'github_app_uuid' => $githubApp->uuid,
            'github_app_name' => $githubApp->name,
            'changed_fields' => $changedFields,
        ]));
    }
}
