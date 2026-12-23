<?php

namespace App\Actions\Server\NewServer;

use App\Actions\Boarding\FinishBoarding;
use App\Enums\ProxyTypes;
use App\Models\CloudInitScript;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Http\Client\RequestException;

/**
 * Steps that every create-server action (manual and cloud provider) shares.
 */
trait PreparesNewServer
{
    /**
     * A stopped Traefik proxy, and the "Scan images for vulnerabilities" choice of the form.
     */
    protected function prepareProxyAndImageScanning(Server $server, bool $scanImages): void
    {
        $server->proxy->set('status', 'exited');
        $server->proxy->set('type', ProxyTypes::TRAEFIK->value);
        $server->save();
        $this->applyImageScanning($server, $scanImages);
    }

    /**
     * A cloud server that a team creates during its onboarding ends the onboarding, so the server page opens.
     * Call it after the server is saved.
     */
    protected function finishBoarding(int $teamId): void
    {
        $team = Team::find($teamId);
        if ($team?->show_boarding) {
            FinishBoarding::run($team);
        }
    }

    /**
     * Livewire\Server\New\Concerns\SetsImageScanning::applyImageScanning().
     */
    protected function applyImageScanning(Server $server, bool $scanImages): void
    {
        if (! $scanImages) {
            return;
        }

        $settings = $server->settings;
        $settings->is_image_scan_enabled = true;
        $settings->saveQuietly();
    }

    /**
     * "Save this script for later". The caller authorizes `create` on CloudInitScript first.
     *
     * @param  array{save_cloud_init_script?: bool, cloud_init_script?: ?string, cloud_init_script_name?: ?string}  $input
     */
    protected function saveCloudInitScript(array $input, int $teamId): void
    {
        if (! self::savesCloudInitScript($input)) {
            return;
        }

        $cloudInitScript = CloudInitScript::create([
            'team_id' => $teamId,
            'name' => $input['cloud_init_script_name'],
            'script' => $input['cloud_init_script'],
        ]);

        auditLog('ui.cloud_init_script.created', [
            'team_id' => $teamId,
            'cloud_init_script_id' => $cloudInitScript->id,
            'cloud_init_script_name' => $cloudInitScript->name,
        ]);
    }

    /**
     * Whether the form asks to save its cloud-init script: then the caller must authorize `create` on CloudInitScript.
     *
     * @param  array{save_cloud_init_script?: bool, cloud_init_script?: ?string, cloud_init_script_name?: ?string}  $input
     */
    public static function savesCloudInitScript(array $input): bool
    {
        return ($input['save_cloud_init_script'] ?? false)
            && ! empty($input['cloud_init_script'] ?? null)
            && ! empty($input['cloud_init_script_name'] ?? null);
    }

    /**
     * The message of "Unable to load <provider>": the error of the provider API answer, with a "<provider> API error: " prefix.
     */
    protected static function providerApiErrorMessage(string $providerName, \Throwable $e, string $jsonMessageKey): string
    {
        $details = $e->getMessage();

        if ($e instanceof RequestException && $e->response) {
            $details = data_get($e->response->json(), $jsonMessageKey) ?: $e->response->body() ?: $details;
        }

        $prefix = "{$providerName} API error: ";

        return str_starts_with($details, $prefix) ? $details : $prefix.$details;
    }
}
