<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Service\ServiceTemplateUpdate;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Service;
use App\Models\ServiceTemplateRevision;
use App\Services\ProjectConfig\ManagedResources;
use App\Services\TemplateUpdateChecker;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;

/**
 * The Template section of a one-click service (`project.service.template`, Livewire Project\Service\TemplateUpdate):
 * components/resource/sections/ServiceTemplate.svelte. The logic is in App\Actions\Service\ServiceTemplateUpdate,
 * which the Livewire component calls too. The browser keeps the review state (selected hunks, mode, editor content)
 * and sends the template hash that it reviewed (Livewire $reviewedTemplateHash) with each change.
 * The dismiss endpoint also serves the template update banner of the service pages (ResourceLayout::props()).
 */
class ServiceTemplateSection extends Controller implements ResourceSection, SectionRoutes
{
    private const TEMPLATE_CHANGED = 'The template changed while you were reviewing it. Review the latest changes and try again.';

    public static function routeNames(): array
    {
        return ['project.service.template'];
    }

    public static function component(): string
    {
        return 'ServiceTemplate';
    }

    /**
     * @param  Service  $resource
     */
    public static function props(Model $resource, Request $request): array
    {
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.service.template.{$name}", $parameters, absolute: false);
        $hasTemplate = ServiceTemplateUpdate::template($resource) !== null;
        // The Compose files can contain secrets, so a user who can only read the service gets none of them.
        $showsCompose = ManagedResources::canUpdateIgnoringFile($request->user(), $resource);

        return [
            'canUpdate' => Gate::allows('update', $resource),
            'hasTemplate' => $hasTemplate,
            'updateAvailable' => TemplateUpdateChecker::updateAvailable($resource),
            'latestUpdatedAt' => ServiceTemplateUpdate::latestUpdatedAt($resource),
            'reviewedHash' => TemplateUpdateChecker::currentHash($resource->service_type),
            'composeHidden' => ! $showsCompose,
            'currentCompose' => $showsCompose ? (string) $resource->docker_compose_raw : '',
            'latestCompose' => $showsCompose ? (string) ServiceTemplateUpdate::latestCompose($resource) : '',
            'hunks' => $hasTemplate && $showsCompose ? ServiceTemplateUpdate::hunks($resource) : [],
            'keep' => ServiceTemplateRevision::KEEP,
            'revisions' => $hasTemplate && $showsCompose ? ServiceTemplateUpdate::revisions($resource)->map(fn (ServiceTemplateRevision $revision): array => [
                'id' => $revision->id,
                'createdAt' => (string) $revision->created_at,
                'createdAtHuman' => $revision->created_at->diffForHumans(),
                'compose' => (string) $revision->docker_compose_raw,
            ])->values()->all() : [],
            'urls' => [
                'dismiss' => $url('dismiss'),
                'seed' => $url('seed'),
                'apply' => $url('apply'),
                'replaceAll' => $url('replace-all'),
                'applyEditor' => $url('apply-editor'),
                'restore' => $url('restore'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'service') {
            return;
        }
        Route::post('/template/dismiss', [self::class, 'dismiss'])->name('project.service.template.dismiss');
        Route::post('/template/seed', [self::class, 'seed'])->name('project.service.template.seed');
        Route::post('/template/apply', [self::class, 'apply'])->name('project.service.template.apply');
        Route::post('/template/replace-all', [self::class, 'replaceAll'])->name('project.service.template.replace-all');
        Route::post('/template/apply-editor', [self::class, 'applyEditor'])->name('project.service.template.apply-editor');
        Route::post('/template/restore', [self::class, 'restore'])->name('project.service.template.restore');
    }

    /**
     * Livewire TemplateUpdate::dismiss() and TemplateUpdateBanner::dismiss().
     */
    public function dismiss(Request $request): JsonResponse
    {
        $service = $this->service($request);
        $this->authorize('update', $service);
        TemplateUpdateChecker::dismiss($service);

        return SectionResponse::success('Update dismissed. You will be notified when a newer version ships.');
    }

    /**
     * Livewire TemplateUpdate::setMode('edit'): the first editor content for the selected hunks. Nothing is saved.
     */
    public function seed(Request $request): JsonResponse
    {
        $service = $this->service($request);
        abort_unless(ManagedResources::canUpdateIgnoringFile($request->user(), $service), 403);
        $data = $request->validate(['accepted' => ['array'], 'accepted.*' => ['integer', 'min:0']]);

        return response()->json(['content' => ServiceTemplateUpdate::editorSeed($service, array_values($data['accepted'] ?? []))]);
    }

    /**
     * Livewire TemplateUpdate::apply(): applies the selected hunks.
     */
    public function apply(Request $request): JsonResponse
    {
        $service = $this->service($request);
        $this->authorize('update', $service);
        $data = $request->validate([
            'reviewedHash' => ['nullable', 'string', 'max:255'],
            'accepted' => ['array'],
            'accepted.*' => ['integer', 'min:0'],
        ]);
        if (ServiceTemplateUpdate::templateChanged($service, $data['reviewedHash'] ?? null)) {
            return SectionResponse::toasts([['error', 'Error', self::TEMPLATE_CHANGED]], ['reset' => true]);
        }
        $accepted = array_values($data['accepted'] ?? []);
        if ($accepted === [] || ServiceTemplateUpdate::latestCompose($service) === null) {
            return SectionResponse::toasts([]);
        }

        return $this->persist($service, ServiceTemplateUpdate::merged($service, $accepted), $data['reviewedHash'] ?? null);
    }

    /**
     * Livewire TemplateUpdate::replaceAll(): applies every hunk.
     */
    public function replaceAll(Request $request): JsonResponse
    {
        $service = $this->service($request);
        $this->authorize('update', $service);
        $data = $request->validate(['reviewedHash' => ['nullable', 'string', 'max:255']]);
        if (ServiceTemplateUpdate::templateChanged($service, $data['reviewedHash'] ?? null)) {
            return SectionResponse::toasts([['error', 'Error', self::TEMPLATE_CHANGED]], ['reset' => true]);
        }
        $hunks = ServiceTemplateUpdate::hunks($service);
        if ($hunks === []) {
            return SectionResponse::toasts([]);
        }

        return $this->persist($service, ServiceTemplateUpdate::merged($service, array_column($hunks, 'index')), $data['reviewedHash'] ?? null);
    }

    /**
     * Livewire TemplateUpdate::applyEditor(): saves the compose of the inline editor.
     */
    public function applyEditor(Request $request): JsonResponse
    {
        $service = $this->service($request);
        $this->authorize('update', $service);
        $data = $request->validate([
            'reviewedHash' => ['nullable', 'string', 'max:255'],
            'content' => ['nullable', 'string'],
        ]);
        if (ServiceTemplateUpdate::templateChanged($service, $data['reviewedHash'] ?? null)) {
            return SectionResponse::toasts([['error', 'Error', self::TEMPLATE_CHANGED]], ['reset' => true]);
        }

        return $this->persist($service, (string) ($data['content'] ?? ''), $data['reviewedHash'] ?? null);
    }

    /**
     * Livewire TemplateUpdate::restoreRevision(): a revision of this service only (an error otherwise).
     */
    public function restore(Request $request): JsonResponse
    {
        $service = $this->service($request);
        $this->authorize('update', $service);
        $data = $request->validate(['revisionId' => ['required', 'integer']]);
        $revision = $service->templateRevisions()->find($data['revisionId']);
        if ($revision === null) {
            return SectionResponse::error('The revision was not found.');
        }

        return $this->persist(
            $service,
            $revision->docker_compose_raw,
            $revision->template_reference_hash,
            $revision,
            'Compose restored. Redeploy the service for it to take effect.',
        );
    }

    private function service(Request $request): Service
    {
        /** @var Service */
        return ConfigurationResource::fromRequest($request)->resource;
    }

    private function persist(
        Service $service,
        string $compose,
        ?string $newHash,
        ?ServiceTemplateRevision $restoring = null,
        string $successMessage = 'Template changes applied. Redeploy the service for them to take effect.',
    ): JsonResponse {
        try {
            $error = ServiceTemplateUpdate::persist($service, $compose, $newHash, $restoring);
        } catch (\Throwable $e) {
            $service->refresh();

            return SectionResponse::error(ServiceConfigurationSection::errorMessage($e));
        }
        if ($error !== null) {
            return SectionResponse::error(e($error));
        }

        return SectionResponse::toasts([['success', 'Success', $successMessage]], ['reset' => true]);
    }
}
