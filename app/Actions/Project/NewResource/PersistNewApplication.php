<?php

namespace App\Actions\Project\NewResource;

use App\Models\Application;
use App\Models\Server;
use App\Services\Dns\ResourceDnsRecords;
use Closure;
use Illuminate\Support\Facades\Validator;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves a new Git application of the "New resource" page: the application, its static setting, a generated domain on
 * the server, the automatic DNS records, and the imported variables of a scanned env file. The Livewire forms
 * (Livewire\Project\New\*Repository*) and their Svelte version (Web\Project\ResourceCreateController) use this action
 * after they validated the input and authorized the user.
 */
class PersistNewApplication
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $attributes
     * @param  Closure(Application): string|null  $nameAfterSave  The name that needs the UUID of the saved application.
     * @param  array<string, mixed>  $environmentVariables  The variables of the scanned env file that the user imported.
     */
    public function handle(array $attributes, Server $server, bool $isStatic, ?Closure $nameAfterSave = null, array $environmentVariables = []): Application
    {
        $application = new Application($attributes);
        $application->save();
        $application->settings->is_static = $isStatic;
        $application->settings->save();

        $application->fqdn = generateUrl(server: $server, random: $application->uuid);
        if ($nameAfterSave) {
            $application->name = $nameAfterSave($application);
        }
        $application->save();
        app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);

        if ($environmentVariables !== []) {
            self::importEnvironmentVariables($application, $environmentVariables);
        }

        return $application;
    }

    /**
     * @param  array<string, mixed>  $variables
     */
    public static function importEnvironmentVariables(Application $application, array $variables): void
    {
        Validator::make(['variables' => $variables], [
            'variables' => ['array'],
            'variables.*' => ['nullable', 'string'],
        ])->validate();
        $application->getConnection()->transaction(function () use ($application, $variables): void {
            foreach ($variables as $key => $value) {
                if (! preg_match('/^[A-Z_][A-Z0-9_]*$/i', (string) $key)) {
                    continue;
                }
                // The created hook of the application can already have added a default for this key.
                $application->environment_variables()->updateOrCreate(['key' => $key], [
                    'value' => $value,
                    'resourceable_type' => $application->getMorphClass(),
                    'resourceable_id' => $application->id,
                    'is_preview' => false,
                ]);
            }
        });
    }
}
