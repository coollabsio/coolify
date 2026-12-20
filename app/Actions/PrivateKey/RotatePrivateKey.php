<?php

namespace App\Actions\PrivateKey;

use App\Jobs\RotatePrivateKeyJob;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Rotate key" of the private key editor: moves the servers of the key to a new key in RotatePrivateKeyJob, and the
 * state of the dialog. Livewire\Security\PrivateKey\Rotate and Web\Security\PrivateKeyController authorize `update`
 * first.
 */
class RotatePrivateKey
{
    use AsAction;

    public const KEY_TYPES = PrivateKey::GENERATABLE_TYPES;

    /**
     * Starts a rotation.
     *
     * @return string|null the text of the error toast, or null when the rotation started
     */
    public function handle(PrivateKey $privateKey, string $keyType, ?int $userId): ?string
    {
        if (! self::servers($privateKey)->exists()) {
            return 'No server uses this key.';
        }

        $state = Cache::get(RotatePrivateKeyJob::cacheKey($privateKey), []);
        if (data_get($state, 'status') === 'running' && now()->subHour()->lt(data_get($state, 'started_at'))) {
            return 'A rotation of this key is already running.';
        }

        // A second run reuses the new key of the previous run, so servers that already moved stay on it.
        $newKey = PrivateKey::where('team_id', $privateKey->team_id)->find(data_get($state, 'new_private_key_id'))
            ?? self::createNewKey($privateKey, $keyType);

        Cache::put(RotatePrivateKeyJob::cacheKey($privateKey), [
            'status' => 'running',
            'started_at' => now()->toIso8601String(),
            'new_private_key_id' => $newKey->id,
            'servers' => [],
        ], RotatePrivateKeyJob::RESULT_TTL_SECONDS);
        RotatePrivateKeyJob::dispatch($privateKey->id, $newKey->id, $userId);

        auditLog('ui.private_key.rotation_started', [
            'team_id' => $privateKey->team_id,
            'private_key_uuid' => $privateKey->uuid,
            'private_key_name' => $privateKey->name,
            'new_private_key_uuid' => $newKey->uuid,
        ]);

        return null;
    }

    /**
     * The state of the rotate dialog: one row per server (the servers that still use the key, and the servers of the
     * last rotation), and the last rotation.
     *
     * @return array{rows: Collection<string, array<string, mixed>>, hasServers: bool, usedByOthers: bool, state: array<string, mixed>|null, newKey: PrivateKey|null, isRunning: bool}
     */
    public static function status(PrivateKey $privateKey): array
    {
        $state = Cache::get(RotatePrivateKeyJob::cacheKey($privateKey));
        $newKey = $state ? PrivateKey::where('team_id', $privateKey->team_id)->find(data_get($state, 'new_private_key_id')) : null;
        $servers = self::servers($privateKey)->with('settings')->get();

        $rows = collect(data_get($state, 'servers', []))
            ->map(fn (array $result) => [...$result, 'reachable' => true]);
        foreach ($servers as $server) {
            $rows[$server->uuid] ??= [
                'name' => $server->name,
                'status' => null,
                'reachable' => (bool) data_get($server, 'settings.is_reachable'),
                'transferred' => $server->isTransferredAway(),
            ];
        }

        return [
            'rows' => $rows,
            'hasServers' => $servers->isNotEmpty(),
            'usedByOthers' => $privateKey->applications()->exists() || $privateKey->githubApps()->exists()
                || $privateKey->gitlabApps()->exists() || $privateKey->giteaApps()->exists(),
            'state' => $state,
            'newKey' => $newKey,
            'isRunning' => data_get($state, 'status') === 'running',
        ];
    }

    /**
     * @return Builder<Server>
     */
    private static function servers(PrivateKey $privateKey): Builder
    {
        return Server::where('team_id', $privateKey->team_id)->where('private_key_id', $privateKey->id);
    }

    private static function createNewKey(PrivateKey $privateKey, string $keyType): PrivateKey
    {
        $keyPair = $keyType === 'rsa'
            ? PrivateKey::generateNewKeyPair('rsa', 4096)
            : PrivateKey::generateNewKeyPair($keyType);
        $baseName = preg_replace('/( \(rotated \d{4}-\d{2}-\d{2}\))+$/', '', $privateKey->name);

        return PrivateKey::createAndStore([
            'name' => Str::limit($baseName, 200, '').' (rotated '.now()->format('Y-m-d').')',
            'description' => $privateKey->description,
            'private_key' => $keyPair['private_key'],
            'team_id' => $privateKey->team_id,
        ]);
    }
}
