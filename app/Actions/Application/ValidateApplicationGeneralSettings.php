<?php

namespace App\Actions\Application;

use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\StaticImageTypes;
use App\Models\Application;
use App\Rules\ValidDockerBuildOptions;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use App\Rules\ValidIpAllowlist;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The validation of the General form of an application (Livewire Project\Application\General and the Svelte section
 * Sections\ApplicationGeneralSection). The keys are the form fields (the Livewire property names).
 */
class ValidateApplicationGeneralSettings
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $data
     * @return array<string, mixed> The validated data.
     */
    public function handle(?Application $application, array $data): array
    {
        return Validator::make($data, self::rules($application, $data), self::messages(), self::attributes())->validate();
    }

    /**
     * @param  array<string, mixed>  $data  The current form values: some rules only apply to changed values.
     * @return array<string, mixed>
     */
    public static function rules(?Application $application, array $data): array
    {
        // The credential fields are shown after basic authentication is turned on, so they can be empty in that one save.
        $credentialRule = ($data['isHttpBasicAuthEnabled'] ?? false) && $application?->getOriginal('is_http_basic_auth_enabled')
            ? 'required|string|nullable'
            : 'string|nullable';

        return [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'fqdn' => isset($application) && ($data['fqdn'] ?? null) === $application->fqdn
                ? ['nullable']
                : ValidationPatterns::applicationDomainRules(),
            'parsedServiceDomains.*.domain' => ValidationPatterns::applicationDomainRules(),
            'gitRepository' => isset($application) && ($data['gitRepository'] ?? null) === $application->getOriginal('git_repository')
                ? ['required']
                : ['required', 'string', new ValidGitRepositoryUrl(allowRepositoryPath: true)],
            'gitBranch' => ['required', 'string', new ValidGitBranch],
            'gitCommitSha' => ['nullable', 'string', 'regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/'],
            'installCommand' => self::changedCommandRules($application, $data['installCommand'] ?? null, 'install_command'),
            'buildCommand' => self::changedCommandRules($application, $data['buildCommand'] ?? null, 'build_command'),
            'startCommand' => self::changedCommandRules($application, $data['startCommand'] ?? null, 'start_command'),
            'buildPack' => 'required',
            'staticImage' => ['required', Rule::enum(StaticImageTypes::class)],
            'baseDirectory' => array_merge(['required'], array_slice(ValidationPatterns::directoryPathRules(), 1)),
            'publishDirectory' => ValidationPatterns::directoryPathRules(),
            'portsExposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
            'portsMappings' => ValidationPatterns::portMappingRules(),
            'customNetworkAliases' => 'nullable',
            'dockerfile' => 'nullable',
            'dockerRegistryImageName' => ValidationPatterns::dockerImageNameRules(),
            'dockerRegistryImageTag' => ValidationPatterns::dockerImageTagRules(),
            'dockerfileLocation' => ValidationPatterns::filePathRules(),
            'dockerComposeLocation' => ValidationPatterns::filePathRules(),
            'dockerCompose' => 'nullable',
            'dockerComposeRaw' => 'nullable',
            'dockerfileTargetBuild' => ValidationPatterns::dockerTargetRules(),
            'dockerComposeCustomStartCommand' => ValidationPatterns::shellSafeCommandRules(),
            'dockerComposeCustomBuildCommand' => ValidationPatterns::shellSafeCommandRules(),
            'customLabels' => 'nullable',
            'customDockerRunOptions' => ValidationPatterns::shellSafeCommandRules(2000),
            'customDockerBuildOptions' => ['nullable', 'string', new ValidDockerBuildOptions],
            'preDeploymentCommand' => 'nullable',
            'preDeploymentCommandContainer' => ['nullable', ...ValidationPatterns::containerNameRules()],
            'postDeploymentCommand' => 'nullable',
            'postDeploymentCommandContainer' => ['nullable', ...ValidationPatterns::containerNameRules()],
            'customNginxConfiguration' => 'nullable',
            'isStatic' => 'boolean|required',
            'isSpa' => 'boolean|required',
            'isBuildServerEnabled' => 'boolean|required',
            'isContainerLabelEscapeEnabled' => 'boolean|required',
            'isContainerLabelReadonlyEnabled' => 'boolean|required',
            'isPreserveRepositoryEnabled' => 'boolean|required',
            'isHttpBasicAuthEnabled' => 'boolean|required',
            'httpBasicAuthUsername' => $credentialRule,
            // bcrypt ignores everything after 72 bytes. Labels for Traefik always use bcrypt and are also generated on
            // Caddy servers when "Labels for all supported proxies" is selected, so that the proxy can be switched easily.
            'httpBasicAuthPassword' => $credentialRule.'|max:72',
            'httpBasicAuthHashAlgorithm' => ['required', Rule::enum(HttpBasicAuthHashAlgorithm::class)],
            'httpBasicAuthBcryptCost' => 'required|integer|min:4|max:14',
            'httpBasicAuthArgon2idMemoryCost' => 'required|integer|min:8192|max:262144',
            'httpBasicAuthArgon2idTimeCost' => 'required|integer|min:1|max:12',
            'ipAllowlist' => ['nullable', 'string', new ValidIpAllowlist],
            'watchPaths' => 'nullable',
            'redirect' => 'string|required',
        ];
    }

    /**
     * Commands saved before they were validated stay valid until they change. The deployment escapes them as one
     * argument, and the fields are hidden for build packs other than Nixpacks and Railpack, so a user cannot fix them.
     */
    private static function changedCommandRules(?Application $application, mixed $value, string $column): array
    {
        if (isset($application) && (string) $value === (string) $application->getOriginal($column)) {
            return ['nullable'];
        }

        return ValidationPatterns::shellSafeCommandRules();
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge(
            ValidationPatterns::combinedMessages(),
            [
                ...ValidationPatterns::filePathMessages('dockerfileLocation', 'Dockerfile'),
                ...ValidationPatterns::filePathMessages('dockerComposeLocation', 'Docker Compose'),
                'baseDirectory.regex' => 'The base directory must be a valid path starting with / and containing only safe characters.',
                'publishDirectory.regex' => 'The publish directory must be a valid path starting with / and containing only safe characters.',
                'dockerfileTargetBuild.regex' => 'The Dockerfile target build must contain only alphanumeric characters, dots, hyphens, and underscores.',
                'dockerComposeCustomStartCommand.regex' => 'The Docker Compose start command contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'dockerComposeCustomBuildCommand.regex' => 'The Docker Compose build command contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'customDockerRunOptions.regex' => 'The custom Docker run options contain invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'installCommand.regex' => 'The install command contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'buildCommand.regex' => 'The build command contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'startCommand.regex' => 'The start command contains invalid characters. Allowed: alphanumerics, && / || chaining, balanced quotes, globs (*, ?), !, and safe path/arg chars. Blocked: bare &, bare |, ;, $, backtick, (, ), <, >, \\, newlines.',
                'preDeploymentCommandContainer.regex' => 'The pre-deployment command container name must contain only alphanumeric characters, dots, hyphens, and underscores.',
                'postDeploymentCommandContainer.regex' => 'The post-deployment command container name must contain only alphanumeric characters, dots, hyphens, and underscores.',
                'name.required' => 'The Name field is required.',
                'gitRepository.required' => 'The Git Repository field is required.',
                'gitBranch.required' => 'The Git Branch field is required.',
                'buildPack.required' => 'The Build Pack field is required.',
                'staticImage.required' => 'The Static Image field is required.',
                'baseDirectory.required' => 'The Base Directory field is required.',
                'portsExposes.regex' => 'Ports exposes must be a comma-separated list of port numbers (e.g. 3000,3001).',
                ...ValidationPatterns::portMappingMessages(),
                'isStatic.required' => 'The Static setting is required.',
                'isStatic.boolean' => 'The Static setting must be true or false.',
                'isSpa.required' => 'The SPA setting is required.',
                'isSpa.boolean' => 'The SPA setting must be true or false.',
                'isBuildServerEnabled.required' => 'The Build Server setting is required.',
                'isBuildServerEnabled.boolean' => 'The Build Server setting must be true or false.',
                'isContainerLabelEscapeEnabled.required' => 'The Container Label Escape setting is required.',
                'isContainerLabelEscapeEnabled.boolean' => 'The Container Label Escape setting must be true or false.',
                'isContainerLabelReadonlyEnabled.required' => 'The Container Label Readonly setting is required.',
                'isContainerLabelReadonlyEnabled.boolean' => 'The Container Label Readonly setting must be true or false.',
                'isPreserveRepositoryEnabled.required' => 'The Preserve Repository setting is required.',
                'isPreserveRepositoryEnabled.boolean' => 'The Preserve Repository setting must be true or false.',
                'isHttpBasicAuthEnabled.required' => 'The HTTP Basic Auth setting is required.',
                'isHttpBasicAuthEnabled.boolean' => 'The HTTP Basic Auth setting must be true or false.',
                'httpBasicAuthUsername.required' => 'The Username field is required for HTTP basic authentication.',
                'httpBasicAuthPassword.required' => 'The Password field is required for HTTP basic authentication.',
                'redirect.required' => 'The Redirect setting is required.',
                'redirect.string' => 'The Redirect setting must be a string.',
            ]
        );
    }

    /**
     * @return array<string, string>
     */
    public static function attributes(): array
    {
        return [
            'name' => 'name',
            'description' => 'description',
            'fqdn' => 'FQDN',
            'gitRepository' => 'Git repository',
            'gitBranch' => 'Git branch',
            'gitCommitSha' => 'Git commit SHA',
            'installCommand' => 'Install command',
            'buildCommand' => 'Build command',
            'startCommand' => 'Start command',
            'buildPack' => 'Build pack',
            'staticImage' => 'Static image',
            'baseDirectory' => 'Base directory',
            'publishDirectory' => 'Publish directory',
            'portsExposes' => 'Ports exposes',
            'portsMappings' => 'Ports mappings',
            'dockerfile' => 'Dockerfile',
            'dockerRegistryImageName' => 'Docker registry image name',
            'dockerRegistryImageTag' => 'Docker registry image tag',
            'dockerfileLocation' => 'Dockerfile location',
            'dockerComposeLocation' => 'Docker compose location',
            'dockerCompose' => 'Docker compose',
            'dockerComposeRaw' => 'Docker compose raw',
            'customLabels' => 'Custom labels',
            'dockerfileTargetBuild' => 'Dockerfile target build',
            'customDockerRunOptions' => 'Custom docker run commands',
            'customDockerBuildOptions' => 'Custom Docker build options',
            'customNetworkAliases' => 'Custom docker network aliases',
            'dockerComposeCustomStartCommand' => 'Docker compose custom start command',
            'dockerComposeCustomBuildCommand' => 'Docker compose custom build command',
            'customNginxConfiguration' => 'Custom Nginx configuration',
            'isStatic' => 'Is static',
            'isSpa' => 'Is SPA',
            'isBuildServerEnabled' => 'Is build server enabled',
            'isContainerLabelEscapeEnabled' => 'Is container label escape enabled',
            'isContainerLabelReadonlyEnabled' => 'Is container label readonly',
            'isPreserveRepositoryEnabled' => 'Is preserve repository enabled',
            'watchPaths' => 'Watch paths',
            'redirect' => 'Redirect',
        ];
    }
}
