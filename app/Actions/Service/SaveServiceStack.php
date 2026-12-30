<?php

namespace App\Actions\Service;

use App\Models\Service;
use App\Services\Dns\ResourceDnsRecords;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Service\StackForm::submit() and its Svelte endpoint (Sections\ServiceConfigurationSection::save()):
 * saves the name, description, Compose file, network setting, and template fields of a service, parses the Compose
 * file, and writes the Compose files. The caller authorizes `update`, validates the input, and fills the attributes.
 */
class SaveServiceStack
{
    use AsAction;

    /**
     * @param  Collection<string, array<string, mixed>>  $submittedFields  The editable template fields with their new values (submittedFields()).
     */
    public function handle(Service $service, bool $canManageEnvironment, Collection $submittedFields): void
    {
        $isComposeChanged = $service->isDirty('docker_compose_raw');
        $previousHostnames = app(ResourceDnsRecords::class)->hostnamesByModel($service);

        // Validate for command injection BEFORE any database operations
        validateDockerComposeForInjection($service->docker_compose_raw);

        // Use transaction to ensure atomicity - if parse or the Compose check fails, save is rolled back
        DB::transaction(function () use ($service, $isComposeChanged, $canManageEnvironment, $submittedFields) {
            $service->save();
            if ($canManageEnvironment) {
                $service->saveExtraFields($submittedFields);
            }
            $service->parse();
            if ($isComposeChanged) {
                $service->ensureDockerComposeAccepted();
            }
        });
        // Refresh and write files after a successful commit
        $service->refresh();
        // Before the write over SSH: that fails when the server does not respond, and the domains are saved already.
        app(ResourceDnsRecords::class)->queueDomainChanges($service, $previousHostnames);
        $service->saveComposeConfigs();
    }

    /**
     * The extra (template) fields of the service as the server knows them, keyed by variable name.
     *
     * @return Collection<string, array{serviceName: string, key: string, name: string, value: mixed, isPassword: bool, rules: mixed, customHelper: mixed, sortOrder: mixed, isLocked: bool}>
     */
    public static function fields(Service $service): Collection
    {
        $lockedKeys = self::lockedFieldKeys($service)->map(fn ($key) => (string) $key)->all();
        $fields = collect();
        foreach ($service->extraFields() as $serviceName => $serviceFields) {
            foreach ($serviceFields as $fieldName => $field) {
                $key = (string) data_get($field, 'key');
                $fields->push([
                    'serviceName' => $serviceName,
                    'key' => $key,
                    'name' => $fieldName,
                    'value' => data_get($field, 'value'),
                    'isPassword' => data_get($field, 'isPassword', false),
                    'rules' => data_get($field, 'rules', 'nullable'),
                    'customHelper' => data_get($field, 'customHelper', false),
                    'sortOrder' => data_get($field, 'sortOrder'),
                    'isLocked' => in_array($key, $lockedKeys, true),
                ]);
            }
        }

        return $fields->groupBy('serviceName')
            ->flatMap(fn (Collection $group) => $group->sortBy(
                fn (array $field) => $field['sortOrder'] ?? ($field['isPassword'] ? 1 : 0)
            ))
            ->keyBy('key');
    }

    /**
     * Keys of the extra fields that are locked (shown once), directly or through a referenced variable.
     */
    private static function lockedFieldKeys(Service $service): Collection
    {
        $referencingLockedKeys = collect($service->extraFields())
            ->flatMap(fn ($fields) => collect($fields))
            ->filter(fn ($field) => data_get($field, 'isLocked'))
            ->pluck('key');

        return $service->environment_variables()->where('is_shown_once', true)->pluck('key')
            ->merge($referencingLockedKeys);
    }
}
