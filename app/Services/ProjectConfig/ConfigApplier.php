<?php

namespace App\Services\ProjectConfig;

use App\Enums\ConfigRevisionStatus;
use App\Jobs\ApplyEnvironmentConfigJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentConfigRevision;
use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\ProjectConfig\Adapters\ResourceAdapter;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Throwable;

/**
 * Applies one revision: plans again, then writes every change in one transaction.
 */
class ConfigApplier
{
    /** @var list<array{0: Model, 1: bool}> */
    private array $restarts = [];

    /** @var list<array{0: Model, 1: Model}> resources that changed destination, with the old destination */
    private array $moves = [];

    public function __construct(
        private readonly AdapterRegistry $registry,
        private readonly ConfigPlanner $planner,
        private readonly ConfigRevisions $revisions,
        private readonly HeldDeployments $held,
    ) {}

    public function apply(EnvironmentConfigRevision $revision): void
    {
        if ($revision->link->isSuspended()) {
            return;
        }
        $lock = Cache::lock("project-config:link:{$revision->link_id}", 900);
        if (! $lock->get()) {
            ApplyEnvironmentConfigJob::dispatch($revision)->delay(now()->addSeconds(30));

            return;
        }
        try {
            $next = $this->applyLocked($revision);
        } finally {
            $lock->release();
        }
        if ($next !== null) {
            ApplyEnvironmentConfigJob::dispatch($next);
        }
    }

    /**
     * @return EnvironmentConfigRevision|null A new revision to apply after the lock is released.
     */
    private function applyLocked(EnvironmentConfigRevision $revision): ?EnvironmentConfigRevision
    {
        $newer = EnvironmentConfigRevision::query()
            ->where('link_id', $revision->link_id)
            ->where('id', '>', $revision->id)
            ->whereIn('status', [ConfigRevisionStatus::Applied->value, ConfigRevisionStatus::Applying->value])
            ->exists();
        if ($newer) {
            EnvironmentConfigRevision::query()->whereKey($revision->id)
                ->whereIn('status', [ConfigRevisionStatus::Planned->value, ConfigRevisionStatus::WaitingApproval->value])
                ->update(['status' => ConfigRevisionStatus::Superseded->value]);

            return null;
        }

        $claimed = EnvironmentConfigRevision::query()
            ->whereKey($revision->id)
            ->whereIn('status', [ConfigRevisionStatus::Planned->value, ConfigRevisionStatus::WaitingApproval->value])
            ->update(['status' => ConfigRevisionStatus::Applying->value, 'started_at' => now()]);
        if ($claimed === 0) {
            return null;
        }
        $revision->refresh();
        $link = $revision->link;

        try {
            $this->revisions->supersedeOlder($revision);
            $resolved = $this->revisions->resolve($link, (string) $revision->file_contents);
            $ctx = ApplyContext::for($link);
            $plan = $this->planner->plan($resolved, $ctx);

            if ($plan->hasErrors()) {
                $this->revisions->fail($revision, collect($plan->errors)->map(fn (ConfigError $e) => "{$e->path}: {$e->message}")->implode(' '), [ConfigRevisionStatus::Applying]);

                return null;
            }
            if ($plan->stateHash !== $revision->state_hash) {
                return $this->replan($revision);
            }
            if ($plan->isDestructive() && $revision->approved_at === null) {
                $revision->update(['status' => ConfigRevisionStatus::WaitingApproval, 'started_at' => null]);

                return null;
            }

            $changed = ManagedResources::whileApplying(fn () => DB::transaction(fn () => $this->write($revision, $resolved, $plan, $ctx)));
        } catch (Throwable $e) {
            $this->revisions->fail($revision, userErrorMessage($e), [ConfigRevisionStatus::Applying]);

            return null;
        }

        $applied = EnvironmentConfigRevision::query()->whereKey($revision->id)
            ->where('status', ConfigRevisionStatus::Applying->value)
            ->update(['status' => ConfigRevisionStatus::Applied->value, 'applied_at' => now(), 'error' => null]);
        if ($applied > 0) {
            $link->update(['last_applied_revision_id' => $revision->id]);
            auditLog('system.project_config.applied', [
                'team_id' => $link->teamId(),
                'environment_uuid' => $link->environment->uuid,
                'revision_uuid' => $revision->uuid,
                'commit_sha' => $revision->commit_sha,
                'approved_by' => $revision->approved_by,
                'changes' => count($plan->changes),
            ]);
        }

        $skip = [];
        foreach (array_keys($plan->missingRequired) as $key) {
            $model = $this->registry->for($resolved->resources[$key]['type'])->find($link->environment, $key);
            if ($model !== null) {
                $skip[] = $model->uuid;
            }
        }
        if ($applied === 0) {
            // Released during the apply: its held deploys were failed.
            $skip = [...$skip, ...array_column($revision->held_deployments ?? [], 'application_uuid')];
        }
        // Stop moved resources on their old destination before they deploy or start on the new one.
        foreach ($this->moves as [$model, $oldDestination]) {
            $this->held->stopOnOldDestination($model, $oldDestination);
        }
        $this->held->release($revision->fresh(), $changed, $skip);
        foreach ($this->restarts as [$model, $created]) {
            if (! in_array($model->uuid, $skip, true)) {
                $this->held->restart($model, $created);
            }
        }

        return null;
    }

    /**
     * @return list<Application> applications to deploy
     */
    private function write(EnvironmentConfigRevision $revision, ResolvedEnvironment $resolved, ConfigPlan $plan, ApplyContext $ctx): array
    {
        $environment = $ctx->environment;
        $changedKeys = [];
        $writeKeys = [];

        foreach ($plan->changes as $change) {
            match ($change->kind) {
                ChangeKind::Rename => $this->setKey($this->findAny($environment, (string) $change->from), $change->key),
                ChangeKind::Unmanage => $this->setKey($this->findAny($environment, $change->key), null),
                ChangeKind::Import => $this->setKey($this->importTarget($resolved, $change, $ctx), $change->key),
                ChangeKind::Remove => $this->remove($environment, $change, $revision),
                default => null,
            };
            if ($change->kind === ChangeKind::Create || ($change->kind === ChangeKind::Update && $this->affectsRuntime($change->path))) {
                $changedKeys[$change->key] = true;
            }
            if ($change->kind === ChangeKind::Update) {
                $writeKeys[$change->key] = true;
            }
        }

        $deploy = [];
        $this->restarts = [];
        $this->moves = [];
        foreach ($resolved->resources as $key => $desired) {
            $adapter = $this->registry->for($desired['type']);
            $model = $adapter->find($environment, $key);
            $created = $model === null;
            if ($created) {
                $model = $adapter->create($key, $desired, $ctx);
                $this->queueDnsChanges($model, [], $ctx);
            } elseif (isset($writeKeys[$key])) {
                $oldDestination = $model->destination;
                $previousHostnames = $this->hostnamesByModel($model);
                $adapter->update($model, $desired, $ctx);
                $model->refresh();
                $this->queueDnsChanges($model, $previousHostnames, $ctx);
                if ($oldDestination !== null && ($model->destination_type !== $oldDestination->getMorphClass() || (int) $model->destination_id !== (int) $oldDestination->id)) {
                    $this->moves[] = [$model, $oldDestination];
                    $changedKeys[$key] = true;
                }
            } elseif ($this->hasStaleRefs($model, $desired, $ctx)) {
                $previousHostnames = $this->hostnamesByModel($model);
                $adapter->update($model, $desired, $ctx);
                $this->queueDnsChanges($model, $previousHostnames, $ctx);
                $changedKeys[$key] = true;
            }
            $this->collectRefs($adapter, $model, $key, $ctx);
            if (isset($changedKeys[$key]) && $model instanceof Application) {
                $deploy[] = $model;
            } elseif (isset($changedKeys[$key])) {
                $this->restarts[] = [$model, $created];
            }
        }

        return $deploy;
    }

    /**
     * Creates every resource of a template plan as a normal resource: no key, and no variable that the file manages.
     * Nothing deploys or starts.
     *
     * @return list<Model>
     */
    public function createFromTemplate(ResolvedEnvironment $resolved, ApplyContext $ctx): array
    {
        return ManagedResources::whileApplying(fn () => DB::transaction(function () use ($resolved, $ctx): array {
            $created = [];
            foreach ($resolved->resources as $key => $desired) {
                $adapter = $this->registry->for($desired['type']);
                $model = $adapter->create($key, $desired, $ctx);
                $this->queueDnsChanges($model, [], $ctx);
                $this->collectRefs($adapter, $model, $key, $ctx);
                $created[] = $model;
            }
            foreach ($created as $model) {
                $this->setKey($model, null);
                $variables = EnvironmentVariable::query()
                    ->where('resourceable_type', $model->getMorphClass())
                    ->where('resourceable_id', $model->getKey())
                    ->whereNotNull('config_meta')
                    ->get();
                foreach ($variables as $variable) {
                    // A value that the file requires stays required in Coolify.
                    $variable->forceFill([
                        'is_required' => $variable->is_required || ($variable->config_meta['form'] ?? null) === 'required',
                        'config_meta' => null,
                    ])->saveQuietly();
                }
            }

            return $created;
        }));
    }

    /**
     * @return array<string, array<int, string>>
     */
    private function hostnamesByModel(Model $model): array
    {
        return $model instanceof Application || $model instanceof Service ? app(ResourceDnsRecords::class)->hostnamesByModel($model) : [];
    }

    /**
     * Automatic DNS records for added domains and the release of removed ones, as the UI and the API do.
     *
     * @param  array<string, array<int, string>>  $previousHostnames
     */
    private function queueDnsChanges(Model $model, array $previousHostnames, ApplyContext $ctx): void
    {
        if ($model instanceof Application || $model instanceof Service) {
            app(ResourceDnsRecords::class)->queueDomainChanges($model, $previousHostnames, $ctx->hasTeamWideAccess($model));
        }
    }

    private function collectRefs(ResourceAdapter $adapter, Model $model, string $key, ApplyContext $ctx): void
    {
        foreach (['internal_url', 'host', 'port'] as $property) {
            $value = $adapter->referenceValue($model, $property);
            if ($value !== null) {
                $ctx->resolvedRefs["resource.{$key}.{$property}"] = $value;
            }
        }
    }

    /**
     * Whether a stored `resource.<key>.*` variable differs from the value the reference resolves to now.
     */
    private function hasStaleRefs(Model $model, array $desired, ApplyContext $ctx): bool
    {
        foreach ($desired['env'] ?? [] as $name => $entry) {
            foreach ([[$entry, false], [$entry['preview'] ?? null, true]] as [$candidate, $isPreview]) {
                $ref = $candidate['ref'] ?? null;
                if (! is_string($ref) || ! isset($ctx->resolvedRefs[$ref])) {
                    continue;
                }
                $stored = EnvironmentVariable::query()
                    ->where('resourceable_type', $model->getMorphClass())
                    ->where('resourceable_id', $model->getKey())
                    ->where('key', $name)
                    ->where('is_preview', $isPreview)
                    ->first();
                if ($stored?->value !== $ctx->resolvedRefs[$ref]) {
                    return true;
                }
            }
        }

        return false;
    }

    /**
     * Tags, scheduled tasks, backups, storage backups, the name, and the description do not change the running containers.
     */
    private function affectsRuntime(string $path): bool
    {
        return ! in_array(explode('.', $path)[0], ['tags', 'scheduled_tasks', 'backups', 'storage_backups', 'name', 'description'], true);
    }

    private function setKey(?Model $model, ?string $key): void
    {
        if ($model === null) {
            return;
        }
        $model->forceFill(['config_key' => $key]);
        $model->saveQuietly();
    }

    private function findAny(Environment $environment, string $key): ?Model
    {
        foreach ($this->registry->all() as $adapter) {
            $model = $adapter->find($environment, $key);
            if ($model !== null) {
                return $model;
            }
        }

        return null;
    }

    private function importTarget(ResolvedEnvironment $resolved, Change $change, ApplyContext $ctx): ?Model
    {
        return $this->registry->for($resolved->resources[$change->key]['type'])->findByUuid($ctx->environment, (string) $change->to);
    }

    private function remove(Environment $environment, Change $change, EnvironmentConfigRevision $revision): void
    {
        $adapter = $this->registry->for((string) $change->from);
        $model = $adapter->find($environment, $change->key);
        if ($model === null) {
            return;
        }
        $this->setKey($model, null);
        // Soft delete first, like the Danger page: the resource leaves lists and deploys at once.
        $model->delete();
        $adapter->delete($model, in_array($change->key, $revision->delete_data ?? [], true));
    }

    private function replan(EnvironmentConfigRevision $revision): ?EnvironmentConfigRevision
    {
        $revision->update([
            'status' => ConfigRevisionStatus::Failed,
            'error' => 'The environment changed after this plan. Coolify planned again.',
        ]);
        $new = $this->revisions->record(
            $revision->link,
            (string) $revision->file_contents,
            'retry',
            $revision->commit_sha,
            $revision->creator,
            $revision->held_deployments ?? [],
        );

        if ($new->status === ConfigRevisionStatus::Failed) {
            $this->revisions->fail($new, (string) $new->error);
        }

        return $new->status === ConfigRevisionStatus::Planned ? $new : null;
    }
}
