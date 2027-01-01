<?php

namespace App\Support;

/**
 * The view data of the "Cluster trust" page: livewire/settings/flux-trust.blade.php (Livewire\Settings\FluxTrust) and
 * its Svelte version (Web\Settings\FluxTrustController).
 */
final class FluxTrustPage
{
    /**
     * @param  array{bundle_version: int, rotation: array<string, mixed>|null, next_step: string|null, nodes: list<array<string, mixed>>, blocking: int}  $status  RotateFluxCertificateAuthority::status()
     * @return array{bundleVersion: int, inProgress: bool, rotationStatus: string|null, statusLabel: string, statusType: string, nextStep: string|null, nextStepLabel: string|null, nextStepActions: list<string>, blocking: int, pending: int, acknowledged: int, lastError: string|null, forced: bool, guide: array{title: string, text: string, type: string}|null, nodes: list<array<string, mixed>>}
     */
    public static function data(array $status): array
    {
        $rotation = data_get($status, 'rotation');
        $rotationStatus = data_get($rotation, 'status');
        $inProgress = (bool) data_get($rotation, 'in_progress', false);
        $nextStep = data_get($status, 'next_step');
        $blocking = (int) data_get($status, 'blocking', 0);
        $nodes = data_get($status, 'nodes', []);

        return [
            'bundleVersion' => (int) data_get($status, 'bundle_version'),
            'inProgress' => $inProgress,
            'rotationStatus' => $rotationStatus,
            'statusLabel' => match ($rotationStatus) {
                'distributing' => 'Distributing dual-CA bundle',
                'switched' => 'Switched to new CA',
                'retiring' => 'Retiring old CA',
                'completed' => 'Completed',
                'cancelling' => 'Cancelling',
                'cancelled' => 'Cancelled',
                default => 'No rotation',
            },
            'statusType' => match ($rotationStatus) {
                'completed' => 'success',
                'cancelled', null => 'neutral',
                default => 'warning',
            },
            'nextStep' => $nextStep,
            'nextStepLabel' => match ($nextStep) {
                'switch' => 'Switch to new CA',
                'retire' => 'Start retirement',
                'complete' => 'Retire old CA',
                'finish_cancel' => 'Finish cancel',
                default => null,
            },
            'nextStepActions' => match ($nextStep) {
                'switch' => [
                    'Coolify issues a new Flux certificate signed by the new CA.',
                    'Flux restarts and every Sentinel reconnects with the dual-CA bundle.',
                    'If Flux does not serve the new certificate, the previous certificate is restored.',
                ],
                'retire' => ['Cluster servers receive a trust bundle with the new CA only.'],
                'complete' => ['The old CA is retired and its private key is erased.'],
                'finish_cancel' => ['The cancelled rotation is closed.'],
                default => [],
            },
            'blocking' => $blocking,
            'pending' => collect($nodes)->where('acknowledged', false)->count(),
            'acknowledged' => collect($nodes)->where('acknowledged', true)->count(),
            'lastError' => data_get($rotation, 'last_error') ?: null,
            'forced' => (bool) (data_get($rotation, 'switch_forced') || data_get($rotation, 'completion_forced')),
            'guide' => $inProgress ? self::guide($nextStep, $blocking) : null,
            'nodes' => $nodes,
        ];
    }

    /**
     * What the admin must do now, so the buttons do not need to be guessed.
     *
     * @return array{title: string, text: string, type: string}|null
     */
    private static function guide(?string $nextStep, int $blocking): ?array
    {
        $servers = "{$blocking} cluster ".($blocking === 1 ? 'server has' : 'servers have');
        $guide = match (true) {
            $nextStep === 'switch' && $blocking === 0 => ['Step 1 of 3: Ready to switch', 'Every cluster server trusts the old and the new CA. Click Switch to new CA to move Flux to the new certificate.', 'success'],
            $nextStep === 'switch' => ['Step 1 of 3: Waiting for servers', "{$servers} not acknowledged the trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server. Force the switch only if you accept that the server loses its connection.", 'warning'],
            $nextStep === 'retire' => ['Step 2 of 3: Remove the old CA from servers', 'Flux uses the new certificate now. Click Start retirement to send the cluster servers a trust bundle with the new CA only.', 'info'],
            $nextStep === 'complete' && $blocking === 0 => ['Step 3 of 3: Ready to finish', 'Every cluster server trusts only the new CA. Click Retire old CA to erase the old CA and finish the rotation.', 'success'],
            $nextStep === 'complete' => ['Step 3 of 3: Waiting for servers', "{$servers} not acknowledged the new trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server.", 'warning'],
            $nextStep === 'finish_cancel' && $blocking === 0 => ['Ready to finish the cancel', 'Every cluster server trusts only the old CA again. Click Finish cancel to close the rotation.', 'success'],
            $nextStep === 'finish_cancel' => ['Cancelling: waiting for servers', "{$servers} not acknowledged the old trust bundle yet. Wait, click Retry delivery, or run Repair trust on the server.", 'warning'],
            default => null,
        };

        return $guide === null ? null : ['title' => $guide[0], 'text' => $guide[1], 'type' => $guide[2]];
    }
}
