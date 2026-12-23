<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\RegenerateServerCaCertificate;
use App\Actions\Server\SaveServerCaCertificate;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the server "CA Certificate" page (Livewire\Server\CaCertificate\Show).
 */
class ServerCaCertificateController extends Controller
{
    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire mount() sends the user to the server list when the server is not found.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }

        $caCertificate = $server->sslCertificates()->where('is_ca_certificate', true)->first();
        $validUntil = $caCertificate?->valid_until;
        $urlParameters = ['server_uuid' => $server->uuid];

        return Inertia::render('Server/CaCertificate', [
            'title' => Str::limit($server->name, 10).' > CA Certificate | Coolify',
            ...ServerLayout::props($server, $request),
            'certificate' => [
                // The public CA certificate (PEM). Its private key never leaves the server side.
                'content' => $caCertificate ? (string) $caCertificate->ssl_certificate : '',
                'validity' => $validUntil ? [
                    'status' => now()->gt($validUntil) ? 'Expired' : (now()->addDays(30)->gt($validUntil) ? 'Expiring soon' : 'Valid'),
                    'type' => now()->gt($validUntil) || now()->addDays(30)->gt($validUntil) ? 'error' : 'success',
                ] : null,
            ],
            'canView' => Gate::allows('view', $server),
            'canUpdate' => Gate::allows('update', $server),
            'urls' => [
                'save' => route('server.ca-certificate.save', $urlParameters, absolute: false),
                'regenerate' => route('server.ca-certificate.regenerate', $urlParameters, absolute: false),
            ],
        ]);
    }

    /**
     * Livewire saveCaCertificate(). Both stacks check the password of the confirmation.
     * Answers in the contract of components/ui/ModalConfirmation.svelte; an error is a toast, as handleError() sends it.
     */
    public function save(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('manageCaCertificate', $server);
        ensurePasswordConfirmation($request->input('password'));
        $request->validate(['certificateContent' => ['nullable', 'string']]);

        try {
            SaveServerCaCertificate::run($server, $request->input('certificateContent'));
        } catch (\Throwable $e) {
            return $this->toast('error', 'Error', e($e->getMessage()));
        }

        return $this->toast('success', 'Success', 'CA Certificate saved successfully.');
    }

    /**
     * Livewire regenerateCaCertificate().
     */
    public function regenerate(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('manageCaCertificate', $server);
        ensurePasswordConfirmation($request->input('password'));

        try {
            RegenerateServerCaCertificate::run($server);
        } catch (\Throwable $e) {
            return $this->toast('error', 'Error', e($e->getMessage()));
        }

        return $this->toast('success', 'Success', 'CA Certificate regenerated successfully.');
    }

    private function toast(string $type, string $title, string $description): JsonResponse
    {
        return response()->json(['toast' => ['type' => $type, 'title' => $title, 'description' => $description]]);
    }
}
