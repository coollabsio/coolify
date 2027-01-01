<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Sentinel\RotateFluxCertificateAuthority;
use App\Actions\Sentinel\RunFluxTrustStep;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Support\FluxTrustPage;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Cluster trust" instance settings (Livewire\Settings\FluxTrust): the rotation of
 * the instance-wide Flux CA. Only instance admins see or change it. Each step answers JSON for ModalConfirmation.svelte.
 */
class FluxTrustController extends Controller
{
    use ToastsHandledErrors;

    public function show(): Response
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('update', instanceSettings());

        return Inertia::render('Settings/FluxTrust', [
            'title' => 'Cluster Trust | Coolify',
            // The page reloads only this prop (after a step, and every 5 s while a rotation runs).
            'trust' => fn (): array => FluxTrustPage::data(RotateFluxCertificateAuthority::make()->status()),
            'stepUrls' => collect(RunFluxTrustStep::STEPS)
                ->mapWithKeys(fn (string $step): array => [$step => route('settings.node-trust.step', ['step' => $step], absolute: false)])
                ->all(),
        ]);
    }

    public function step(Request $request, string $step): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('update', instanceSettings());

        try {
            $toast = ['type' => 'success', 'title' => 'Success', 'description' => RunFluxTrustStep::run($step, $request->user())];
        } catch (\Throwable $e) {
            $toast = ['type' => 'error', 'title' => 'Error', 'description' => $this->handledErrorMessage($e)];
        }

        return response()->json(['toast' => $toast]);
    }
}
