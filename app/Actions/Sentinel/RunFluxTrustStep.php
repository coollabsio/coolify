<?php

namespace App\Actions\Sentinel;

use App\Jobs\DistributeFluxTrustBundleJob;
use App\Models\User;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The buttons of the "Cluster trust" page (Livewire\Settings\FluxTrust and Web\Settings\FluxTrustController). Returns
 * the text of the success toast. The caller authorizes `update` on the instance settings and handles a failed step.
 */
class RunFluxTrustStep
{
    use AsAction;

    public const STEPS = ['start', 'continue', 'force-continue', 'cancel', 'retry-distribution'];

    /**
     * @param  value-of<self::STEPS>  $step
     */
    public function handle(string $step, User $user): string
    {
        $rotation = RotateFluxCertificateAuthority::make();
        match ($step) {
            'start' => $rotation->start($user),
            'continue' => $rotation->advance(),
            'force-continue' => $rotation->advance(force: true),
            'cancel' => $rotation->cancel(),
            'retry-distribution' => DistributeFluxTrustBundleJob::dispatch(),
        };

        return match ($step) {
            'start' => 'Flux CA rotation started. Cluster servers are receiving the dual-CA trust bundle.',
            'continue' => 'Flux CA rotation advanced.',
            'force-continue' => 'Flux CA rotation advanced. Repair trust on cluster servers that had not acknowledged the bundle.',
            'cancel' => 'Flux CA rotation cancelled. Cluster servers are receiving a bundle with the old CA only.',
            'retry-distribution' => 'Trust bundle delivery queued for connected cluster servers.',
        };
    }
}
