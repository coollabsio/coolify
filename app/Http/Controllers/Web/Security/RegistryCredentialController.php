<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\RegistryCredential\DeleteRegistryCredential;
use App\Actions\RegistryCredential\SaveRegistryCredential;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
use App\Models\RegistryCredential;
use App\Services\DockerRegistryLogins;
use App\Support\SecurityLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the registry credential list (Livewire\Security\RegistryCredentials) and its create
 * and edit dialogs (Livewire\Security\RegistryCredentialForm). The password is never sent to the browser. The forms
 * post JSON and get `errors` (422, the first error of each field) or `toasts`.
 */
class RegistryCredentialController extends Controller
{
    use AnswersWithToasts;

    public function index(): Response
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('viewAny', RegistryCredential::class);

        return Inertia::render('Security/RegistryCredentials', [
            'title' => 'Registry Credentials | Coolify',
            ...SecurityLayout::props(),
            'credentials' => fn (): array => RegistryCredential::ownedByCurrentTeam()->withCount('workloads')->orderBy('name')->get()
                ->map(fn (RegistryCredential $credential): array => [
                    'uuid' => $credential->uuid,
                    'name' => $credential->name,
                    'registry' => $credential->registry,
                    'username' => $credential->username,
                    'workloadsCount' => (int) $credential->workloads_count,
                    'updateUrl' => Gate::allows('update', $credential)
                        ? route('security.registry-credentials.update', ['registry_credential_uuid' => $credential->uuid], absolute: false)
                        : null,
                    'deleteUrl' => Gate::allows('delete', $credential)
                        ? route('security.registry-credentials.destroy', ['registry_credential_uuid' => $credential->uuid], absolute: false)
                        : null,
                ])
                ->all(),
            'defaultRegistry' => DockerRegistryLogins::DOCKER_HUB,
            'storeUrl' => Gate::allows('create', RegistryCredential::class)
                ? route('security.registry-credentials.store', absolute: false)
                : null,
        ]);
    }

    public function store(Request $request): JsonResponse
    {
        $this->authorize('create', RegistryCredential::class);

        return $this->save($request, null);
    }

    public function update(Request $request, string $registry_credential_uuid): JsonResponse
    {
        $credential = $this->credential($registry_credential_uuid);
        $this->authorize('update', $credential);

        return $this->save($request, $credential);
    }

    /**
     * Livewire RegistryCredentials::delete() (components/ui/ModalConfirmation.svelte contract): a credential in use is
     * an error toast.
     */
    public function destroy(string $registry_credential_uuid): JsonResponse
    {
        $credential = $this->credential($registry_credential_uuid);
        $this->authorize('delete', $credential);

        $blocker = DeleteRegistryCredential::run($credential);

        return response()->json(['toast' => $blocker !== null
            ? ['type' => 'error', 'title' => 'Error', 'description' => e($blocker)]
            : ['type' => 'success', 'title' => 'Success', 'description' => 'Registry credential deleted.'],
        ]);
    }

    /**
     * Livewire RegistryCredentialForm::save(). `registry` is the normalized host, which the form shows after each save.
     */
    private function save(Request $request, ?RegistryCredential $credential): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $registry = $request->input('registry');
        $registry = DockerRegistryLogins::normalizeRegistry(is_string($registry) ? $registry : '');

        try {
            SaveRegistryCredential::run((int) currentTeam()->id, $credential, [...$request->only(['name', 'username', 'password']), 'registry' => $registry]);
        } catch (ValidationException $e) {
            return response()->json([
                'errors' => collect($e->errors())->map(fn (array $messages): string => $messages[0])->all(),
                'registry' => $registry,
            ], 422);
        }

        return $this->toasts([['success', null, 'Registry credential saved.']], ['registry' => $registry]);
    }

    private function credential(string $uuid): RegistryCredential
    {
        return RegistryCredential::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }
}
