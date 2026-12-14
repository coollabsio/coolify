<?php

namespace App\Models;

use App\Support\ValidationPatterns;
use App\Traits\Auditable;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Casts\Attribute;
use Illuminate\Database\Eloquent\Model;

class SharedEnvironmentVariable extends Model
{
    use Auditable;

    /**
     * Flags that a "# coolify:" line of the developer view can set, with their defaults.
     * Shared variables have no buildtime or runtime flags.
     *
     * @var array<string, bool>
     */
    public const DEV_VIEW_FLAG_DEFAULTS = ['literal' => false];

    protected $fillable = [
        // Core identification
        'key',
        'value',
        'comment',

        // Type and relationships
        'type',
        'team_id',
        'project_id',
        'environment_id',
        'server_id',

        // Boolean flags
        'is_multiline',
        'is_literal',
        'is_shown_once',

        // Metadata
        'version',
    ];

    protected $hidden = [
        'value',
    ];

    protected $casts = [
        'is_multiline' => 'boolean',
        'is_shown_once' => 'boolean',
        'key' => 'string',
        'value' => 'encrypted',
        'is_literal' => 'boolean',
    ];

    protected static function booted(): void
    {
        // A lock is permanent: no UI, API, or MCP path can unlock a variable and show its value again.
        static::saving(function (SharedEnvironmentVariable $sharedVariable) {
            if ($sharedVariable->exists && $sharedVariable->getOriginal('is_shown_once')) {
                $sharedVariable->is_shown_once = true;
            }
            if ($sharedVariable->isDirty('value')) {
                ValidationPatterns::rejectNulByteInEnvironmentVariableValue($sharedVariable->value);
            }
        });
        static::updated(function (SharedEnvironmentVariable $sharedVariable) {
            if ($sharedVariable->is_shown_once && $sharedVariable->wasChanged(['key', 'value', 'is_shown_once'])) {
                $sharedVariable->forgetGeneratedComposeInScope();
            }
        });
        static::deleted(function (SharedEnvironmentVariable $sharedVariable) {
            if ($sharedVariable->is_shown_once) {
                $sharedVariable->forgetGeneratedComposeInScope();
            }
        });
    }

    /**
     * The generated Compose files of the applications and services in the scope of this variable hold its previous
     * value, which the display redaction no longer knows. They are cleared, and the next parse writes them again.
     */
    public function forgetGeneratedComposeInScope(): void
    {
        if ($this->type === 'server') {
            $destinations = fn (Builder $query) => $query
                ->where(fn (Builder $query) => $query->where('destination_type', (new StandaloneDocker)->getMorphClass())
                    ->whereIn('destination_id', StandaloneDocker::query()->where('server_id', $this->server_id)->select('id')))
                ->orWhere(fn (Builder $query) => $query->where('destination_type', (new SwarmDocker)->getMorphClass())
                    ->whereIn('destination_id', SwarmDocker::query()->where('server_id', $this->server_id)->select('id')));
            Application::query()->where($destinations)->whereNotNull('docker_compose')->update(['docker_compose' => null]);
            Service::forgetGeneratedCompose(Service::query()->where('server_id', $this->server_id));

            return;
        }

        $environmentIds = match ($this->type) {
            'team' => Environment::query()->whereIn('project_id', Project::query()->where('team_id', $this->team_id)->select('id'))->select('id'),
            'project' => Environment::query()->where('project_id', $this->project_id)->select('id'),
            'environment' => [$this->environment_id],
            default => null,
        };
        if ($environmentIds === null) {
            return;
        }
        Application::query()->whereIn('environment_id', $environmentIds)->whereNotNull('docker_compose')->update(['docker_compose' => null]);
        Service::forgetGeneratedCompose(Service::query()->whereIn('environment_id', $environmentIds));
    }

    /**
     * Scope shared environment variables to a team (API token team_id).
     */
    public static function ownedByCurrentTeamAPI(int $teamId)
    {
        return static::where('team_id', $teamId);
    }

    protected function key(): Attribute
    {
        return Attribute::make(
            set: fn (string $value) => ValidationPatterns::validatedEnvironmentVariableKey($value),
        );
    }

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function project()
    {
        return $this->belongsTo(Project::class);
    }

    public function environment()
    {
        return $this->belongsTo(Environment::class);
    }

    public function server()
    {
        return $this->belongsTo(Server::class);
    }
}
