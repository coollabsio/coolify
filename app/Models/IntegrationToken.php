<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\BelongsToMany;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Validation\ValidationException;

class IntegrationToken extends BaseModel
{
    use HasFactory;

    public const SECRET_MANAGER_PROVIDERS = ['doppler', 'infisical', 'vault'];

    public const DNS_PROVIDERS = ['cloudflare', 'hetzner', 'digitalocean'];

    public const PROVIDER_NAMES = [
        'cloudflare' => 'Cloudflare',
        'hetzner' => 'Hetzner DNS',
        'digitalocean' => 'DigitalOcean DNS',
        'doppler' => 'Doppler',
        'infisical' => 'Infisical',
        'vault' => 'HashiCorp Vault',
    ];

    protected $fillable = [
        'team_id',
        'provider',
        'name',
        'token',
        'capabilities',
        'restrict_to_environments',
        'metadata',
    ];

    protected $hidden = [
        'token',
    ];

    protected function casts(): array
    {
        return [
            'token' => 'encrypted',
            'capabilities' => 'array',
            'restrict_to_environments' => 'boolean',
            'metadata' => 'array',
        ];
    }

    public function environments(): BelongsToMany
    {
        return $this->belongsToMany(Environment::class);
    }

    public function scopeAllowedInEnvironment(Builder $query, ?int $environmentId): void
    {
        $query->where(function (Builder $tokens) use ($environmentId) {
            $tokens->where('restrict_to_environments', false);
            if ($environmentId !== null) {
                $tokens->orWhereRelation('environments', 'environments.id', $environmentId);
            }
        });
    }

    public function allowsEnvironment(?int $teamId, ?int $environmentId): bool
    {
        return $teamId !== null && self::query()->whereKey($this->id)
            ->where('team_id', $teamId)->allowedInEnvironment($environmentId)->exists();
    }

    /**
     * The environments that can use the token, in the format of syncEnvironmentAccess(). Null means all team environments.
     *
     * @return list<string>|null
     */
    public function environmentAccess(): ?array
    {
        return $this->restrict_to_environments ? $this->environments->pluck('uuid')->sort()->values()->all() : null;
    }

    /**
     * The access that a form changes, empty when the user did not change it. UpdateIntegrationToken calls it on the locked token.
     * Another admin can change the access, and environments can be deleted, while the form is open.
     *
     * @param  list<string>|null  $loaded  the access when the form was opened
     * @param  list<string>|null  $selected
     * @return array{environment_uuids?: list<string>|null}
     *
     * @throws ValidationException when the access changed after the form was opened
     */
    public function changedEnvironmentAccess(?array $loaded, ?array $selected): array
    {
        $sorted = fn (?array $uuids): ?array => $uuids === null ? null : collect($uuids)->sort()->values()->all();
        $existing = fn (?array $uuids): ?array => $uuids === null ? null : Environment::existingUuidsOfTeam($this->team_id, $uuids);
        if (! $this->isSecretManager() || $sorted($selected) === $sorted($loaded)) {
            return [];
        }
        if ($existing($loaded) !== $this->environmentAccess()) {
            throw ValidationException::withMessages(['environment_uuids' => 'The environment access of this token changed after you opened this page. The current access is shown now. Make your changes again.']);
        }

        return ['environment_uuids' => $existing($selected)];
    }

    /**
     * The resources that use the token as a secret manager source and have access to it, for the warning of the form.
     *
     * @return list<array{environmentUuid: string, label: string}>
     */
    public function resourcesWithAccess(): array
    {
        $access = $this->environmentAccess();

        return $this->secretManagerLinks()->with('resourceable.environment.project')->get()
            ->pluck('resourceable')
            ->filter(fn ($resource) => $resource?->environment?->project?->team_id === $this->team_id
                && ($access === null || in_array($resource->environment->uuid, $access, true)))
            ->unique(fn ($resource) => $resource->getMorphClass().':'.$resource->id)
            ->map(fn ($resource): array => [
                'environmentUuid' => $resource->environment->uuid,
                'label' => $resource->environment->project->name.' / '.$resource->environment->name.' / '.$resource->name,
            ])
            ->sortBy('label')->values()->all();
    }

    /** Null grants team-wide access. An empty list revokes every grant. Called inside the token transaction. */
    public function syncEnvironmentAccess(?array $uuids): void
    {
        $ids = Environment::ownedByCurrentTeamAPI($this->team_id)->whereIn('uuid', $uuids ?? [])->pluck('id');
        if (! $this->isSecretManager() || $ids->count() !== count($uuids ?? [])) {
            throw ValidationException::withMessages(['environment_uuids' => 'Select distinct environments belonging to this team.']);
        }

        $this->update(['restrict_to_environments' => $uuids !== null]);
        $this->environments()->sync($ids);
        $this->unsetRelation('environments');
    }

    public function team(): BelongsTo
    {
        return $this->belongsTo(Team::class);
    }

    public function secretManagerLinks(): HasMany
    {
        return $this->hasMany(SecretManagerLink::class);
    }

    public function dnsZones(): HasMany
    {
        return $this->hasMany(DnsProviderZone::class);
    }

    public function managedDnsRecords(): HasMany
    {
        return $this->hasMany(ManagedDnsRecord::class);
    }

    /**
     * Why the token cannot be deleted yet, or null when it can.
     */
    public function deletionBlocker(): ?string
    {
        if ($this->secretManagerLinks()->exists()) {
            return 'This token is used by one or more resources as a secret manager source. Remove those links first.';
        }

        if ($this->managedDnsRecords()->exists()) {
            return 'This token manages DNS records. Remove those domains or records first.';
        }

        return null;
    }

    public function isSecretManager(): bool
    {
        return in_array($this->provider, self::SECRET_MANAGER_PROVIDERS, true);
    }

    public function isDnsProvider(): bool
    {
        return in_array($this->provider, self::DNS_PROVIDERS, true);
    }

    public function providerName(): string
    {
        return self::PROVIDER_NAMES[$this->provider] ?? ucfirst($this->provider);
    }

    /**
     * Capabilities a token of the provider can have. Cloudflare Tunnel setup also writes DNS records, so `tunnel` needs `dns`.
     *
     * @return array<int, string>
     */
    public static function allowedCapabilities(string $provider): array
    {
        return match (true) {
            $provider === 'cloudflare' => ['dns', 'tunnel'],
            in_array($provider, self::DNS_PROVIDERS, true) => ['dns'],
            default => ['secrets'],
        };
    }

    /**
     * Cloudflare dashboard link that pre-fills a user API token with the permissions the capabilities need.
     *
     * @param  array<int, string>  $capabilities
     */
    public static function cloudflareTokenTemplateUrl(array $capabilities): string
    {
        $permissions = [
            ['key' => 'dns', 'type' => 'edit'],
            ['key' => 'zone', 'type' => 'read'],
        ];
        if (in_array('tunnel', $capabilities, true)) {
            // `argotunnel` is Cloudflare's internal key for the "Cloudflare Tunnel" permission group.
            $permissions[] = ['key' => 'argotunnel', 'type' => 'edit'];
        }

        return 'https://dash.cloudflare.com/profile/api-tokens?'.http_build_query([
            'permissionGroupKeys' => json_encode($permissions),
            'accountId' => '*',
            'zoneId' => 'all',
            'name' => in_array('tunnel', $capabilities, true) ? 'Coolify DNS and Tunnel Management' : 'Coolify DNS Management',
            'ref' => 'coolify.io',
        ], '', '&', PHP_QUERY_RFC3986);
    }

    public function hasCapability(string $capability): bool
    {
        return in_array($capability, $this->capabilities ?? [], true);
    }

    public function automaticDnsEnabled(): bool
    {
        return $this->isDnsProvider() && data_get($this->metadata, 'automatic_dns', true) !== false;
    }

    /** New Cloudflare records are created proxied (orange cloud) when enabled, so the server IP is not exposed. */
    public function proxiedDnsEnabled(): bool
    {
        return $this->provider === 'cloudflare' && data_get($this->metadata, 'proxied_dns') === true;
    }

    /**
     * Optional request timeout in seconds for self-hosted secret managers.
     *
     * @param  array<string, mixed>  $metadata
     */
    public static function requestTimeout(array $metadata): ?int
    {
        return filled($metadata['timeout'] ?? null) ? (int) $metadata['timeout'] : null;
    }

    public function dopplerTokenType(): ?string
    {
        if ($this->provider !== 'doppler') {
            return null;
        }

        return match (true) {
            str_starts_with($this->token, 'dp.st.') => 'service',
            str_starts_with($this->token, 'dp.sa.') => 'service_account',
            default => null,
        };
    }

    public static function ownedByCurrentTeam()
    {
        return self::query()->where('team_id', currentTeam()->id);
    }
}
