<?php

namespace App\Support;

use App\Actions\Node\RenameNodeWorkloadDnsName;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\RegistryCredential;
use App\Models\User;
use App\Services\DockerImageParser;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;

/**
 * The General page of a cluster application and of a cluster database, for both UIs: Livewire
 * Project\ClusterApplication\Show and Sections\{ClusterGeneralSection,ClusterDatabaseGeneralSection} (Svelte).
 *
 * The value arrays have the names of the form fields (the Livewire properties). A save throws a ValidationException
 * with the same names, and answers the text of the success toast. The caller authorizes `update` on the workload.
 */
final class ClusterGeneral
{
    /** The fields of configuration(). */
    public const CONFIGURATION_FIELDS = [
        'registryCredentialUuid', 'dockerRegistryImageName', 'dockerRegistryImageTag', 'baseDirectory', 'dockerfileLocation',
        'publishDirectory', 'watchPaths', 'dockerfile', 'buildPack', 'imageName', 'imageTag', 'startCommand',
    ];

    /** The fields of UpdateNodeWorkloadSettings whose form field has another name. */
    private const FORM_FIELDS = [
        'image_name' => 'imageName', 'image_tag' => 'imageTag', 'start_command' => 'startCommand',
        'registry_credential_uuid' => 'registryCredentialUuid', 'build_pack' => 'buildPack',
        'base_directory' => 'baseDirectory', 'dockerfile_location' => 'dockerfileLocation', 'publish_directory' => 'publishDirectory',
        'docker_registry_image_name' => 'dockerRegistryImageName', 'docker_registry_image_tag' => 'dockerRegistryImageTag',
        'image' => 'databaseImage', 'watch_paths' => 'watchPaths',
    ];

    public static function internalHostname(NodeWorkload $workload): ?string
    {
        return $workload->internal_dns_name ? $workload->internal_dns_name.RenameNodeWorkloadDnsName::SUFFIX : null;
    }

    /**
     * The `Build & deploy` and `Container` form. A Dockerfile and a start command can contain secrets, so they are empty
     * for a user without the Read secrets level.
     *
     * @return array{registryCredentialUuid: string, dockerRegistryImageName: string, dockerRegistryImageTag: string, baseDirectory: string, dockerfileLocation: string, publishDirectory: string, watchPaths: string, dockerfile: string, buildPack: string, imageName: string, imageTag: string, startCommand: string}
     */
    public static function configuration(NodeWorkload $workload, ?User $user): array
    {
        $canViewSecrets = $user?->can('viewSensitive', $workload) === true;
        $revision = $workload->revisions()->latest('id')->first();
        $image = (new DockerImageParser)->parse($revision?->image ?? '');

        return [
            'registryCredentialUuid' => (string) $workload->registryCredential()->value('uuid'),
            'dockerRegistryImageName' => (string) $workload->docker_registry_image_name,
            'dockerRegistryImageTag' => (string) $workload->docker_registry_image_tag,
            // Saved relative to the repository root; shown from the root with a leading slash, like v4.
            'baseDirectory' => '/'.ltrim((string) $workload->base_directory, '/'),
            'dockerfileLocation' => (string) $workload->dockerfile_location,
            'publishDirectory' => (string) $workload->publish_directory,
            'watchPaths' => (string) $workload->watch_paths,
            'dockerfile' => $canViewSecrets ? (string) $workload->dockerfile : '',
            'buildPack' => (string) $workload->source_type?->value,
            'imageName' => $image->getFullImageNameWithoutTag(),
            'imageTag' => $image->getTag(),
            'startCommand' => $canViewSecrets
                ? collect($revision?->configuration['command'] ?? [])
                    ->map(fn (string $argument): string => preg_match('/[\s"]/', $argument) === 1 ? '"'.str_replace('"', '""', $argument).'"' : $argument)
                    ->implode(' ')
                : '',
        ];
    }

    /**
     * Saves the image of an image application, or the source of an application that Coolify builds. The next deploy or
     * build uses it; the start command goes into a new revision.
     *
     * @param  array<string, mixed>  $values  By CONFIGURATION_FIELDS.
     */
    public static function saveConfiguration(NodeWorkload $workload, array $values, User $user): string
    {
        $text = fn (string $field): string => (string) ($values[$field] ?? '');

        return self::withFormFields(function () use ($workload, $text, $user): string {
            if (! $workload->buildsFromSource()) {
                UpdateNodeWorkloadSettings::make()->image($workload, $text('imageName'), $text('imageTag'), $text('startCommand'), $text('registryCredentialUuid'), $user);

                return 'Configuration saved. Redeploy to apply it.';
            }
            UpdateNodeWorkloadSettings::make()->source($workload, [
                // The Git Source page edits the branch.
                'git_branch' => $workload->git_branch,
                'build_pack' => $text('buildPack'),
                'dockerfile' => $text('dockerfile'),
                'base_directory' => $text('baseDirectory'),
                'dockerfile_location' => $text('dockerfileLocation'),
                'publish_directory' => $text('publishDirectory'),
                'start_command' => $text('startCommand'),
                'docker_registry_image_name' => $text('dockerRegistryImageName'),
                'docker_registry_image_tag' => $text('dockerRegistryImageTag'),
                'registry_credential_uuid' => $text('registryCredentialUuid'),
            ], $user);
            // Saved with the source, like the v4 General page.
            if ($workload->canHavePreviews()) {
                UpdateNodeWorkloadSettings::make()->watchPaths($workload, $text('watchPaths'));
            }

            return 'Configuration saved. Deploy to build the new source.';
        });
    }

    /**
     * A user without `useTeamCredentials` sees only the credential that the application uses now, like
     * ClusterGitSource::sourceOptions().
     *
     * @return list<array{value: string, label: string, description: string}>
     */
    public static function registryCredentialOptions(NodeWorkload $workload): array
    {
        return RegistryCredential::query()
            ->where('team_id', $workload->team_id)
            ->when(! Gate::allows('useTeamCredentials', $workload), fn ($query) => $query->whereKey($workload->registry_credential_id ?? -1))
            ->orderBy('name')
            ->get()
            ->map(fn (RegistryCredential $credential): array => [
                'value' => $credential->uuid,
                'label' => $credential->name,
                'description' => $credential->registry.' · '.$credential->username,
            ])
            ->prepend(['value' => '', 'label' => 'None', 'description' => 'Public image, or a registry without a login'])
            ->values()
            ->all();
    }

    /**
     * The image and the credential variables of a database. A user without the Read secrets level gets no credentials, and
     * a locked variable (shown once) is empty.
     *
     * @return array{image: string, credentials: array<string, string>, locked: list<string>}
     */
    public static function database(NodeWorkload $workload, ?User $user): array
    {
        $variables = self::credentialVariables($workload);
        $locked = $variables->filter(fn ($variable): bool => (bool) $variable->is_shown_once)->keys()->values()->all();

        return [
            'image' => (string) $workload->revisions()->latest('id')->value('image'),
            'credentials' => $user?->can('viewSensitive', $workload)
                ? collect($workload->database_type->credentials())
                    ->mapWithKeys(fn (array $credential): array => [$credential['key'] => in_array($credential['key'], $locked, true) ? '' : (string) $variables->get($credential['key'])?->value])
                    ->all()
                : [],
            'locked' => $locked,
        ];
    }

    /** Whether the database may have created its data directory with the saved credentials, like v4 `started_at`. */
    public static function wasDeployed(NodeWorkload $workload): bool
    {
        return $workload->operations()->where('command_type', 'workload.deploy.v1')->exists();
    }

    /** The internal connection URL of a database, or null when the user cannot see the credentials or one is locked. */
    public static function databaseUrl(NodeWorkload $workload, ?User $user): ?string
    {
        $type = $workload->database_type;
        $internalHostname = self::internalHostname($workload);
        if ($type === null || $internalHostname === null || ! $user?->can('viewSensitive', $workload)) {
            return null;
        }
        $variables = self::credentialVariables($workload);
        if ($variables->contains(fn ($variable): bool => (bool) $variable->is_shown_once)) {
            return null;
        }

        return $type->connectionUrl($variables->map(fn ($variable): string => (string) $variable->value)->all(), $internalHostname, $workload->usesDatabaseSsl(), $workload->databaseSslMode());
    }

    /**
     * Saves the details, the image, and the credentials that are not locked. Credentials are environment variables, so the
     * container gets new values at the next deployment.
     *
     * @param  array<string, mixed>  $credentials  By variable name.
     */
    public static function saveDatabase(NodeWorkload $workload, string $name, ?string $description, string $image, array $credentials): string
    {
        $type = $workload->database_type;
        abort_if($type === null, 404);
        $locked = self::credentialVariables($workload)->filter(fn ($variable): bool => (bool) $variable->is_shown_once)->keys();
        $changes = collect($type->credentials())
            ->reject(fn (array $credential): bool => $locked->contains($credential['key']))
            ->mapWithKeys(fn (array $credential): array => [$credential['key'] => $credentials[$credential['key']] ?? null])
            ->all();

        return self::withFormFields(function () use ($workload, $name, $description, $image, $changes): string {
            UpdateNodeWorkloadSettings::make()->database($workload, $name, $description, $image, $changes);

            return 'Database updated. Redeploy the database to apply the changes.';
        });
    }

    /** Changes the internal DNS name in the mesh. A new network revision applies it without a redeploy. */
    public static function saveInternalDnsName(NodeWorkload $workload, string $dnsName, User $user): string
    {
        return RenameNodeWorkloadDnsName::run($workload, $dnsName, $user, 'internalDnsName')
            ? 'Internal DNS name updated. Update the applications that use the old name.'
            : 'The internal DNS name did not change.';
    }

    /**
     * Whether every server of the clusters of the workload has a Sentinel with the capability.
     */
    public static function everyNodeSupports(NodeWorkload $workload, string $capability): bool
    {
        $nodes = NodeCluster::query()->whereKey($workload->clusterIds())->with('nodes')->get()->flatMap->nodes;

        return $nodes->isNotEmpty() && $nodes->every(fn ($node): bool => $node->supportsCapability($capability) === true);
    }

    private static function credentialVariables(NodeWorkload $workload): Collection
    {
        return $workload->environment_variables()
            ->whereIn('key', array_column($workload->database_type->credentials(), 'key'))
            ->get()
            ->keyBy('key')
            ->toBase();
    }

    /**
     * @param  callable(): string  $save
     *
     * @throws ValidationException With the names of the form fields.
     */
    private static function withFormFields(callable $save): string
    {
        try {
            return $save();
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())->mapWithKeys(fn (array $messages, string $key): array => [
                str_starts_with($key, 'credentials.') ? 'databaseCredentials.'.substr($key, 12) : (self::FORM_FIELDS[$key] ?? $key) => $messages,
            ])->all());
        }
    }
}
