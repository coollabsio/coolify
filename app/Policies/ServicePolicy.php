<?php

namespace App\Policies;

use App\Enums\AccessLevel;
use App\Models\Environment;
use App\Models\Service;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Auth\Access\Response;

class ServicePolicy
{
    /**
     * Determine whether the user can view any models.
     */
    public function viewAny(User $user): bool
    {
        return true;
    }

    /**
     * Determine whether the user can view the model.
     */
    public function view(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Read, $service);
    }

    /**
     * Determine whether the user can create models, in the environment when one is given.
     */
    public function create(User $user, ?Environment $environment = null): bool
    {
        return app(ResourceCreatePolicy::class)->createAny($user, $environment);
    }

    /**
     * Determine whether the user can update the model.
     */
    public function update(User $user, Service $service): Response
    {
        if (ManagedResources::isManaged($service)) {
            return Response::deny(ManagedResources::denyReason($service, $user));
        }

        return $user->canAccess(AccessLevel::Write, $service) ? Response::allow() : Response::deny();
    }

    /**
     * Determine whether the user can delete the model.
     */
    public function delete(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Delete, $service);
    }

    /**
     * Determine whether the user can restore the model.
     */
    public function restore(User $user, Service $service): bool
    {
        return false;
    }

    /**
     * Determine whether the user can permanently delete the model.
     */
    public function forceDelete(User $user, Service $service): bool
    {
        return false;
    }

    /**
     * Determine whether the user can stop the service.
     */
    public function stop(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Deploy, $service);
    }

    /**
     * Determine whether the user can read secret values, such as environment variable values.
     */
    public function viewSensitive(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::ReadSensitive, $service);
    }

    /**
     * Determine whether the user can manage environment variables.
     */
    public function manageEnvironment(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Write, $service);
    }

    /**
     * Determine whether the user can schedule, run, and download storage and database backups. The read-only lock of
     * coolify.json does not apply. When the file has `storage_backups`, its next apply replaces the schedules edited in the dashboard.
     */
    public function manageBackups(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Write, $service);
    }

    /**
     * Determine whether the user can upload a backup archive for a database within this service.
     */
    public function uploadBackup(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Write, $service);
    }

    /**
     * Determine whether the user can deploy the service.
     */
    public function deploy(User $user, Service $service): bool
    {
        return $user->canAccess(AccessLevel::Deploy, $service);
    }
}
