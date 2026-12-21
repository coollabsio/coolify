<?php

namespace App\Services\ProjectConfig;

use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;

/**
 * What an adapter needs to read or write resources of one environment.
 */
final class ApplyContext
{
    /** @var array<string, string> `resource.<key>.<property>` => value, filled during an apply */
    public array $resolvedRefs = [];

    public function __construct(
        public readonly EnvironmentConfigLink $link,
        public readonly Environment $environment,
        public readonly int $teamId,
        public readonly ?User $actor = null,
        public readonly bool $template = false,
    ) {}

    /**
     * Whether the apply may use team credentials for the resource, such as the team's DNS integration tokens.
     * Only a user with write access on the whole team can link or change a coolify.json link, so its applies have
     * that access also without a logged-in user (a push webhook). A template import has only the access of its user.
     */
    public function hasTeamWideAccess(Model $resource): bool
    {
        if (! $this->template) {
            return true;
        }

        return $this->actor !== null && Gate::forUser($this->actor)->allows('useTeamCredentials', $resource);
    }

    public static function for(EnvironmentConfigLink $link, ?User $actor = null): self
    {
        $environment = $link->environment;

        return new self($link, $environment, (int) $environment->project->team_id, $actor);
    }

    /**
     * A one-time import: every resource of the file is new, and nothing stays managed.
     */
    public static function forTemplate(EnvironmentConfigLink $link, User $actor): self
    {
        $environment = $link->environment;

        return new self($link, $environment, (int) $environment->project->team_id, $actor, template: true);
    }
}
