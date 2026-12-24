<?php

namespace App\Support;

use App\Actions\Node\UpdateNodeWorkloadRuntimeOptions;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Validation\ValidationException;
use Throwable;

/**
 * The `Container options` card of the General page of a cluster application (decision 0032), for both UIs: Livewire
 * Project\ClusterApplication\RuntimeOptions and Sections\ClusterGeneralSection (Svelte).
 */
final class ClusterRuntimeOptions
{
    /** The fields of UpdateNodeWorkloadRuntimeOptions and their form fields. */
    public const FIELDS = [
        'custom_docker_run_options' => 'customDockerRunOptions',
        'custom_labels' => 'customLabels',
        'is_gpu_enabled' => 'gpuEnabled',
        'gpu_count' => 'gpuCount',
        'gpu_device_ids' => 'gpuDeviceIds',
        'pre_deployment_command' => 'preDeploymentCommand',
        'post_deployment_command' => 'postDeploymentCommand',
        'deployment_command_timeout' => 'deploymentCommandTimeout',
    ];

    public const SAVED = 'Container settings saved. Redeploy to apply the Docker options, labels, and GPU.';

    /**
     * The form values. Options, labels, and commands can contain secrets, so they are empty for a user without the Read
     * secrets level.
     *
     * @return array{customDockerRunOptions: string, customLabels: string, gpuEnabled: bool, gpuCount: string, gpuDeviceIds: string, preDeploymentCommand: string, postDeploymentCommand: string, deploymentCommandTimeout: int}
     */
    public static function values(NodeWorkload $workload, ?User $user): array
    {
        $sensitive = $user?->can('viewSensitive', $workload) === true;

        return [
            'customDockerRunOptions' => $sensitive ? (string) $workload->custom_docker_run_options : '',
            'customLabels' => $sensitive ? (string) $workload->custom_labels : '',
            'gpuEnabled' => (bool) $workload->is_gpu_enabled,
            'gpuCount' => (string) $workload->gpu_count,
            'gpuDeviceIds' => (string) $workload->gpu_device_ids,
            'preDeploymentCommand' => $sensitive ? (string) $workload->pre_deployment_command : '',
            'postDeploymentCommand' => $sensitive ? (string) $workload->post_deployment_command : '',
            'deploymentCommandTimeout' => (int) ($workload->deployment_command_timeout ?: 300),
        ];
    }

    /**
     * @return array{supported: bool, proxyLabels: bool}
     */
    public static function viewData(NodeWorkload $workload): array
    {
        try {
            $proxyLabels = (bool) NodeRuntimeOptions::parseLabels($workload->custom_labels)['proxy_labels'];
        } catch (Throwable) {
            $proxyLabels = false;
        }

        return [
            'supported' => ClusterGeneral::everyNodeSupports($workload, 'workload.runtime_options.v2'),
            'proxyLabels' => $proxyLabels,
        ];
    }

    /**
     * @param  array<string, mixed>  $values  The fields of values().
     *
     * @throws ValidationException With the names of the form fields.
     */
    public static function save(NodeWorkload $workload, array $values, User $user): NodeWorkload
    {
        $input = array_map(fn (string $field): mixed => $values[$field] ?? null, self::FIELDS);
        try {
            return UpdateNodeWorkloadRuntimeOptions::run($workload, $input, $user);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $key): array => [self::FIELDS[$key] ?? 'customDockerRunOptions' => $messages])
                ->all());
        }
    }
}
