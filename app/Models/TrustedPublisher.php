<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Str;

/**
 * A CI workflow that can exchange its OIDC ID token for a short-lived API token.
 * The issued token belongs to the user who created the publisher, in the team of the publisher.
 */
class TrustedPublisher extends BaseModel
{
    public const GITHUB_ISSUER = 'https://token.actions.githubusercontent.com';

    public const GITLAB_ISSUER = 'https://gitlab.com';

    /**
     * Abilities that an issued token can have. Root and terminal access always need a token that a person holds.
     */
    public const ABILITIES = ['read', 'read:sensitive', 'write', 'write:sensitive', 'deploy', 'delete'];

    public const MAX_TOKEN_TTL_MINUTES = 60;

    protected $fillable = [
        'user_id',
        'team_id',
        'name',
        'issuer',
        'audience',
        'subject',
        'claims',
        'abilities',
        'scopes',
        'token_ttl_minutes',
    ];

    protected function casts(): array
    {
        return [
            'claims' => 'array',
            'abilities' => 'array',
            'scopes' => 'array',
            'token_ttl_minutes' => 'integer',
            'last_used_at' => 'datetime',
        ];
    }

    public function user(): BelongsTo
    {
        return $this->belongsTo(User::class);
    }

    public function team(): BelongsTo
    {
        return $this->belongsTo(Team::class);
    }

    public function tokens(): HasMany
    {
        return $this->hasMany(PersonalAccessToken::class);
    }

    /**
     * The verified claims match when the subject matches the pattern (`*` matches any text)
     * and each extra claim has exactly the configured value.
     *
     * @param  array<string, mixed>  $claims
     */
    public function matches(array $claims): bool
    {
        if (! is_string($claims['sub'] ?? null) || ! Str::is($this->subject, $claims['sub'])) {
            return false;
        }

        foreach ($this->claims ?? [] as $name => $expected) {
            $actual = $claims[$name] ?? null;
            if (is_bool($actual)) {
                $actual = $actual ? 'true' : 'false';
            }
            if (! is_scalar($actual) || (string) $actual !== (string) $expected) {
                return false;
            }
        }

        return true;
    }
}
