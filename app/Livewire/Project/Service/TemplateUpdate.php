<?php

namespace App\Livewire\Project\Service;

use App\Actions\Service\ServiceTemplateUpdate;
use App\Models\Service;
use App\Models\ServiceTemplateRevision;
use App\Services\ProjectConfig\ManagedResources;
use App\Services\TemplateUpdateChecker;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class TemplateUpdate extends Component
{
    use AuthorizesRequests;

    public Service $service;

    /** review | edit */
    public string $mode = 'review';

    /** @var array<int|string, bool> accepted compose hunks, keyed by hunk index */
    public array $acceptedHunks = [];

    /** Editable compose in edit mode; seeded lazily. */
    public ?string $editorContent = null;

    /** Hunk-selection signature the editor was last seeded from; null until first seed. */
    public ?string $editorSeededSignature = null;

    /** Template hash the user is reviewing; actions are rejected once the template moves past it. */
    #[Locked]
    public ?string $reviewedTemplateHash = null;

    public function mount(Service $service): void
    {
        $this->service = $service;
        $this->reviewedTemplateHash = TemplateUpdateChecker::currentHash($service->service_type);
    }

    /** The Compose files can contain secrets, so a user who can only read the service gets none of them. */
    public function getShowsComposeProperty(): bool
    {
        return ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->service);
    }

    public function getTemplateProperty(): ?array
    {
        return ServiceTemplateUpdate::template($this->service);
    }

    public function getLatestComposeProperty(): ?string
    {
        return ServiceTemplateUpdate::latestCompose($this->service);
    }

    public function getLatestUpdatedAtProperty(): ?string
    {
        return ServiceTemplateUpdate::latestUpdatedAt($this->service);
    }

    public function getHunksProperty(): array
    {
        return ServiceTemplateUpdate::hunks($this->service);
    }

    public function getUpdateAvailableProperty(): bool
    {
        return TemplateUpdateChecker::updateAvailable($this->service);
    }

    public function getHasHunksProperty(): bool
    {
        return $this->hunks !== [];
    }

    public function getHasSelectedHunksProperty(): bool
    {
        return count(array_filter($this->acceptedHunks)) > 0;
    }

    public function setMode(string $mode): void
    {
        if ($mode === 'edit') {
            abort_unless($this->showsCompose, 403);
            $signature = $this->selectionSignature();
            // Re-seed the editable (right) side when first entering edit mode, or
            // when the hunk selection changed since the last seed — otherwise a
            // stale single-hunk merge would hide newly selected changes. Manual
            // edits survive as long as the selection is unchanged.
            if ($this->editorContent === null || $signature !== $this->editorSeededSignature) {
                $this->editorContent = ServiceTemplateUpdate::editorSeed($this->service, $this->acceptedIndexes());
                $this->editorSeededSignature = $signature;
            }
            $this->mode = 'edit';

            return;
        }

        $this->mode = 'review';
    }

    private function selectionSignature(): string
    {
        $accepted = array_keys(array_filter($this->acceptedHunks));
        sort($accepted);

        return implode(',', $accepted);
    }

    public function seedFromLatest(): void
    {
        abort_unless($this->showsCompose, 403);
        $this->editorContent = (string) $this->latestCompose;
    }

    public function seedFromCurrent(): void
    {
        abort_unless($this->showsCompose, 403);
        $this->editorContent = (string) $this->service->docker_compose_raw;
    }

    public function apply(): void
    {
        if ($this->templateChangedSinceRender() || $this->latestCompose === null || ! $this->hasSelectedHunks) {
            return;
        }

        $this->persistCompose(ServiceTemplateUpdate::merged($this->service, $this->acceptedIndexes()));
    }

    public function replaceAll(): void
    {
        if ($this->templateChangedSinceRender() || ! $this->hasHunks) {
            return;
        }

        $this->acceptedHunks = collect($this->hunks)
            ->pluck('index')
            ->mapWithKeys(fn ($index): array => [$index => true])
            ->all();
        $this->apply();
    }

    public function applyEditor(): void
    {
        if ($this->templateChangedSinceRender()) {
            return;
        }

        $this->persistCompose((string) $this->editorContent);
    }

    public function dismiss(): void
    {
        try {
            $this->authorize('update', $this->service);
            TemplateUpdateChecker::dismiss($this->service);
            $this->dispatch('success', 'Update dismissed. You will be notified when a newer version ships.');
            $this->dispatch('refreshServices');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * Hunk indexes and editor content belong to the template version that was rendered.
     * If the template catalog refreshed since then, reload the review instead of applying stale changes.
     */
    private function templateChangedSinceRender(): bool
    {
        if (! ServiceTemplateUpdate::templateChanged($this->service, $this->reviewedTemplateHash)) {
            return false;
        }

        $this->reviewedTemplateHash = TemplateUpdateChecker::currentHash($this->service->service_type);
        $this->resetReviewState();
        $this->dispatch('error', 'The template changed while you were reviewing it. Review the latest changes and try again.');

        return true;
    }

    private function resetReviewState(): void
    {
        $this->acceptedHunks = [];
        $this->editorContent = null;
        $this->editorSeededSignature = null;
        $this->mode = 'review';
        unset($this->hunks, $this->hasHunks, $this->hasSelectedHunks, $this->updateAvailable, $this->revisions);
    }

    /** @return array<int, int> */
    private function acceptedIndexes(): array
    {
        return array_map('intval', array_keys(array_filter($this->acceptedHunks)));
    }

    public function restoreRevision(int $revisionId): void
    {
        try {
            $this->authorize('update', $this->service);
            $revision = $this->service->templateRevisions()->findOrFail($revisionId);
        } catch (\Throwable $e) {
            handleError($e, $this);

            return;
        }

        $this->persistCompose(
            $revision->docker_compose_raw,
            $revision->template_reference_hash,
            $revision,
            'Compose restored. Redeploy the service for it to take effect.',
        );
    }

    /** @return Collection<int, ServiceTemplateRevision> */
    public function getRevisionsProperty(): Collection
    {
        return ServiceTemplateUpdate::revisions($this->service);
    }

    /**
     * Save the compose, keeping the previous one in the revision history. A restored
     * revision becomes the current compose, so it leaves the history.
     */
    private function persistCompose(
        string $compose,
        ?string $newHash = null,
        ?ServiceTemplateRevision $restoring = null,
        string $successMessage = 'Template changes applied. Redeploy the service for them to take effect.',
    ): void {
        try {
            $this->authorize('update', $this->service);

            $newHash = $restoring ? $newHash : $this->reviewedTemplateHash;
            $error = ServiceTemplateUpdate::persist($this->service, $compose, $newHash, $restoring);
            if ($error !== null) {
                $this->dispatch('error', $error);

                return;
            }

            $this->resetReviewState();

            $this->dispatch('success', $successMessage);
            $this->dispatch('refreshEnvs');
            $this->dispatch('refreshServices');
        } catch (\Throwable $e) {
            $this->service->refresh();
            handleError($e, $this);
        }
    }

    public function render(): View
    {
        return view('livewire.project.service.template-update');
    }
}
