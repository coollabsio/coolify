<?php

namespace App\Models;

use App\Actions\Server\AuthorizedKeys;
use App\Helpers\SshMultiplexingHelper;
use App\Traits\Auditable;
use App\Traits\HasSafeStringAttribute;
use DanHarrin\LivewireRateLimiting\WithRateLimiting;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use OpenApi\Attributes as OA;
use phpseclib3\Common\Functions\Strings;
use phpseclib3\Crypt\DSA;
use phpseclib3\Crypt\EC;
use phpseclib3\Crypt\PublicKeyLoader;
use phpseclib3\Crypt\RSA;

#[OA\Schema(
    description: 'Private Key model',
    type: 'object',
    properties: [
        'id' => ['type' => 'integer'],
        'uuid' => ['type' => 'string'],
        'name' => ['type' => 'string'],
        'description' => ['type' => 'string'],
        'private_key' => ['type' => 'string', 'format' => 'private-key'],
        'public_key' => ['type' => 'string', 'description' => 'The public key of the private key.'],
        'fingerprint' => ['type' => 'string', 'description' => 'The fingerprint of the private key.'],
        'key_type' => ['type' => 'string', 'nullable' => true, 'enum' => ['ed25519', 'ecdsa', 'rsa', 'dsa', 'mldsa44-ed25519'], 'description' => 'The type of the key. Null when the key cannot be loaded.'],
        'key_bits' => ['type' => 'integer', 'nullable' => true, 'description' => 'The size of the key in bits. Null when the key cannot be loaded, and for mldsa44-ed25519 keys.'],
        'is_weak' => ['type' => 'boolean', 'description' => 'True for RSA keys with fewer than 3072 bits and for DSA keys. Rotate these keys.'],
        'is_git_related' => ['type' => 'boolean'],
        'team_id' => ['type' => 'integer'],
        'created_at' => ['type' => 'string'],
        'updated_at' => ['type' => 'string'],
    ],
)]
class PrivateKey extends BaseModel
{
    use Auditable, HasFactory, HasSafeStringAttribute, WithRateLimiting;

    protected $fillable = [
        'name',
        'description',
        'private_key',
        'is_git_related',
        'team_id',
        'fingerprint',
    ];

    protected $hidden = [
        'private_key',
    ];

    protected $casts = [
        'private_key' => 'encrypted',
        'is_git_related' => 'boolean',
    ];

    /**
     * Accept any key that can be loaded. A server transfer sets it, because the key already works on the source.
     */
    public bool $allowLegacyKey = false;

    protected $appends = ['public_key'];

    public const GENERATABLE_TYPES = ['ed25519', 'rsa', 'mldsa44-ed25519'];

    protected static function booted()
    {
        static::saving(function ($key) {
            $storedPrivateKey = $key->exists ? $key->getOriginal('private_key') : null;
            $key->private_key = formatPrivateKey($key->private_key);

            // Check only new or changed keys, so older keys can still be renamed.
            $normalize = fn (string $privateKey): string => str_replace("\r\n", "\n", formatPrivateKey($privateKey));
            $isChanged = $storedPrivateKey === null || $normalize($key->private_key) !== $normalize($storedPrivateKey);
            $error = $isChanged ? self::validationError($key->private_key, ! $key->allowLegacyKey) : null;
            if ($error) {
                throw ValidationException::withMessages([
                    'private_key' => [$error],
                ]);
            }

            $key->fingerprint = self::generateFingerprint($key->private_key);
            if (self::fingerprintExists($key->fingerprint, $key->id, $key->team_id)) {
                throw ValidationException::withMessages([
                    'private_key' => ['This private key already exists.'],
                ]);
            }
        });

        static::saved(function ($key) {
            Cache::forget(self::weakKeysCacheKey($key->team_id));
            if ($key->wasChanged('private_key')) {
                try {
                    $key->storeInFileSystem();
                    refresh_server_connection($key);
                } catch (\Exception $e) {
                    Log::error('Failed to resync SSH key after update', [
                        'key_uuid' => $key->uuid,
                        'error' => $e->getMessage(),
                    ]);
                }
            }
        });

        static::deleted(function ($key) {
            Cache::forget(self::weakKeysCacheKey($key->team_id));
            self::deleteFromStorage($key);
        });
    }

    public function getPublicKeyAttribute()
    {
        return self::extractPublicKeyFromPrivate($this->private_key) ?? 'Error loading private key';
    }

    /**
     * RSA keys below this size give less than 128-bit security.
     */
    public const MIN_STRONG_RSA_BITS = 3072;

    /** The relations that isOnlyGithubAppKey() checks. */
    public const GITHUB_APP_KEY_RELATIONS = ['githubApps', 'servers', 'applications', 'gitlabApps', 'giteaApps', 's3Storages'];

    /**
     * @return array{type: 'ed25519'|'ecdsa'|'rsa'|'dsa'|'mldsa44-ed25519', bits: ?int}|null
     */
    public function keyInfo(): ?array
    {
        try {
            // Inside the try: a key that cannot be decrypted (for example after an APP_KEY change) must not
            // break every page, because the sidebars check the keys of the team for weak ones.
            if ($this->isPostQuantum()) {
                return ['type' => 'mldsa44-ed25519', 'bits' => null];
            }
            self::rejectEncryptedKey($this->private_key);
            $key = PublicKeyLoader::loadPrivateKey((string) $this->private_key);
        } catch (\Throwable) {
            return null;
        }

        return match (true) {
            $key instanceof RSA => ['type' => 'rsa', 'bits' => $key->getLength()],
            $key instanceof DSA => ['type' => 'dsa', 'bits' => $key->getLength()['L']],
            $key instanceof EC => $key->getCurve() === 'Ed25519'
                ? ['type' => 'ed25519', 'bits' => 256]
                : ['type' => 'ecdsa', 'bits' => $key->getLength()],
            default => null,
        };
    }

    /**
     * Whether the key is too weak for current attacks and should be rotated.
     */
    public function isWeak(?array $keyInfo = null): bool
    {
        $keyInfo ??= $this->keyInfo();

        return match (data_get($keyInfo, 'type')) {
            'dsa' => true,
            'rsa' => $keyInfo['bits'] < self::MIN_STRONG_RSA_BITS,
            default => false,
        };
    }

    /**
     * Whether only GitHub Apps use this key. GitHub makes App keys as RSA 2048 and has no other key type.
     * Coolify signs API tokens with them, not SSH connections, so the sidebars do not warn about them.
     * A list loads the answer for all its keys in one query with `withExists(PrivateKey::GITHUB_APP_KEY_RELATIONS)`.
     */
    public function isOnlyGithubAppKey(): bool
    {
        $exists = fn (string $relation): bool => array_key_exists(Str::snake($relation).'_exists', $this->getAttributes())
            ? (bool) $this->getAttribute(Str::snake($relation).'_exists')
            : $this->{$relation}()->exists();

        return $exists('githubApps')
            && ! $exists('servers')
            && ! $exists('applications')
            && ! $exists('gitlabApps')
            && ! $exists('giteaApps')
            && ! $exists('s3Storages');
    }

    /**
     * Whether the team has a weak key that the user can rotate. The sidebars show a warning for it on every page, so the result is cached.
     */
    public static function teamHasWeakKeys(int $teamId): bool
    {
        return Cache::remember(self::weakKeysCacheKey($teamId), now()->addHour(),
            fn (): bool => self::where('team_id', $teamId)->get()->contains(fn (self $key): bool => $key->isWeak() && ! $key->isOnlyGithubAppKey()));
    }

    public static function forgetTeamHasWeakKeys(?int $teamId): void
    {
        Cache::forget(self::weakKeysCacheKey($teamId));
    }

    private static function weakKeysCacheKey(?int $teamId): string
    {
        return "team:{$teamId}:has-weak-private-keys";
    }

    public function getPublicKey()
    {
        return self::extractPublicKeyFromPrivate($this->private_key) ?? 'Error loading private key';
    }

    /**
     * Get query builder for private keys owned by current team.
     * If you need all private keys without further query chaining, use ownedByCurrentTeamCached() instead.
     */
    public static function ownedByCurrentTeam(array $select = ['*'])
    {
        $teamId = currentTeam()->id;
        $selectArray = collect($select)->concat(['id']);

        return self::whereTeamId($teamId)->select($selectArray->all());
    }

    /**
     * Get all private keys owned by current team (cached for request duration).
     */
    public static function ownedByCurrentTeamCached()
    {
        return once(function () {
            return PrivateKey::ownedByCurrentTeam()->get();
        });
    }

    public static function ownedAndOnlySShKeys(array $select = ['*'])
    {
        $teamId = currentTeam()->id;
        $selectArray = collect($select)->concat(['id']);

        return self::whereTeamId($teamId)
            ->where('is_git_related', false)
            ->select($selectArray->all());
    }

    /**
     * Returns why a private key cannot be used, or null when it is valid.
     * Without $strict, only checks that the key can be loaded.
     */
    public static function validationError(?string $privateKey, bool $strict = true): ?string
    {
        if (self::mldsaPublicKey($privateKey)) {
            return null;
        }

        try {
            self::rejectEncryptedKey($privateKey);
            $key = PublicKeyLoader::loadPrivateKey((string) $privateKey);
        } catch (\Throwable $e) {
            return 'The private key is invalid. Paste an unencrypted private key, not a public key or a certificate.';
        }

        if (! $strict) {
            return null;
        }

        if (! str_starts_with(trim((string) $privateKey), '-----BEGIN ')) {
            return 'PuTTY and other key formats are not supported. Paste the key in OpenSSH or PEM format. It starts with "-----BEGIN".';
        }

        if ($key instanceof DSA) {
            return 'DSA keys are not supported. Use an Ed25519 or RSA key.';
        }

        if ($key instanceof RSA && $key->getLength() < 2048) {
            return 'RSA keys must have at least 2048 bits.';
        }

        try {
            $key->getPublicKey()->toString('OpenSSH');
        } catch (\Throwable $e) {
            return 'This key type is not supported. Use an Ed25519, ECDSA (nistp256, nistp384, or nistp521), or RSA key.';
        }

        return null;
    }

    /**
     * Throws for an encrypted PuTTY or OpenSSH key. phpseclib derives the decryption key of these formats with the
     * memory and CPU cost that the key text names, also without a password, so they must not reach PublicKeyLoader.
     */
    private static function rejectEncryptedKey(mixed $privateKey): void
    {
        if (! is_string($privateKey)) {
            return;
        }

        // phpseclib joins the lines of an SSH2 public key block and reads them as an OpenSSH key, so the OpenSSH
        // check below would not see the text that is parsed. Such a block is never a private key.
        if (str_contains($privateKey, 'BEGIN SSH2 PUBLIC KEY')) {
            throw new \UnexpectedValueException('SSH2 public key blocks are not supported.');
        }

        // Both checks read the cipher name the same way as the phpseclib loaders.
        $lines = preg_split('#\r\n|\r|\n#', trim($privateKey));
        $isEncrypted = str_starts_with($lines[0], 'PuTTY-User-Key-File-')
            && trim(preg_replace('#Encryption: (.+)#', '$1', $lines[1] ?? '')) !== 'none';

        if (str_contains($privateKey, 'BEGIN OPENSSH PRIVATE KEY')) {
            $decoded = Strings::base64_decode(preg_replace('#(?:^-.*?-[\r\n]*$)|\s#ms', '', $privateKey));
            $isEncrypted = $isEncrypted || ! str_starts_with($decoded, "openssh-key-v1\0".pack('N', 4).'none');
        }

        if ($isEncrypted) {
            throw new \UnexpectedValueException('Encrypted private keys are not supported.');
        }
    }

    public static function createAndStore(array $data)
    {
        return DB::transaction(function () use ($data) {
            $privateKey = new self($data);
            $privateKey->save();

            try {
                $privateKey->storeInFileSystem();
            } catch (\Exception $e) {
                throw new \Exception('Failed to store SSH key: '.$e->getMessage());
            }

            return $privateKey;
        });
    }

    /**
     * @param  int|null  $rsaKeyLength  The RSA key length in bits; null keeps the default of generateSSHKey().
     */
    public static function generateNewKeyPair($type = 'ed25519', ?int $rsaKeyLength = null)
    {
        try {
            $instance = new self;
            $instance->rateLimit(10);
            $name = generate_random_name();
            $description = 'Created by Coolify';
            if ($type === 'rsa' && $rsaKeyLength !== null) {
                $key = RSA::createKey($rsaKeyLength);
                $keyPair = [
                    'private' => $key->toString('PKCS1'),
                    'public' => $key->getPublicKey()->toString('OpenSSH', ['comment' => 'coolify-generated-ssh-key']),
                ];
            } else {
                $keyPair = generateSSHKey(in_array($type, self::GENERATABLE_TYPES, true) ? $type : 'ed25519');
            }

            return [
                'name' => $name,
                'description' => $description,
                'private_key' => $keyPair['private'],
                'public_key' => $keyPair['public'],
            ];
        } catch (\Throwable $e) {
            throw new \Exception("Failed to generate new {$type} key: ".$e->getMessage());
        }
    }

    public static function extractPublicKeyFromPrivate($privateKey)
    {
        if ($publicKey = self::mldsaPublicKey($privateKey)) {
            return $publicKey;
        }

        try {
            self::rejectEncryptedKey($privateKey);
            $key = PublicKeyLoader::load($privateKey);

            return $key->getPublicKey()->toString('OpenSSH', ['comment' => '']);
        } catch (\Throwable $e) {
            return null;
        }
    }

    /**
     * The key type and key data, without a comment. Lines in authorized_keys are found by this value.
     */
    public function publicKeyBody(): string
    {
        $publicKey = self::extractPublicKeyFromPrivate($this->private_key);
        if (is_null($publicKey)) {
            throw new \RuntimeException('The private key is invalid.');
        }

        return implode(' ', array_slice(preg_split('/\s+/', trim($publicKey)), 0, 2));
    }

    /**
     * The authorized_keys line that Coolify adds. The comment names the instance and the key,
     * and does not contain the word "coolify", which old install scripts remove.
     */
    public function authorizedKeysLine(): string
    {
        $instance = substr(hash('sha256', (string) (config('app.id') ?: config('app.url'))), 0, 12);

        return "{$this->publicKeyBody()} cpk:{$instance}:{$this->uuid}";
    }

    public function storeInFileSystem()
    {
        $filename = "ssh_key@{$this->uuid}";
        $disk = Storage::disk('ssh-keys');
        $keyLocation = $this->getKeyLocation();
        $lockFile = $keyLocation.'.lock';

        // Ensure the storage directory exists and is writable
        $this->ensureStorageDirectoryExists();

        // Use file locking to prevent concurrent writes from corrupting the key
        $lockHandle = fopen($lockFile, 'c');
        if ($lockHandle === false) {
            throw new \Exception("Failed to open lock file for SSH key: {$lockFile}");
        }

        try {
            if (! flock($lockHandle, LOCK_EX)) {
                throw new \Exception("Failed to acquire lock for SSH key: {$keyLocation}");
            }

            // Attempt to store the private key
            $success = $disk->put($filename, $this->private_key);

            if (! $success) {
                throw new \Exception("Failed to write SSH key to filesystem. Check disk space and permissions for: {$keyLocation}");
            }

            // Verify the file was actually created and has content
            if (! $disk->exists($filename)) {
                throw new \Exception("SSH key file was not created: {$keyLocation}");
            }

            $storedContent = $disk->get($filename);
            if (empty($storedContent) || $storedContent !== $this->private_key) {
                $disk->delete($filename); // Clean up the bad file
                throw new \Exception("SSH key file content verification failed: {$keyLocation}");
            }

            // Ensure correct permissions for SSH (0600 required)
            if (file_exists($keyLocation) && ! chmod($keyLocation, 0600)) {
                Log::warning('Failed to set SSH key file permissions to 0600', [
                    'key_uuid' => $this->uuid,
                    'path' => $keyLocation,
                ]);
            }
            SshMultiplexingHelper::giveToSshDirectoryOwner($keyLocation, $lockFile);

            return $keyLocation;
        } finally {
            flock($lockHandle, LOCK_UN);
            fclose($lockHandle);
        }
    }

    public static function deleteFromStorage(self $privateKey)
    {
        $filename = "ssh_key@{$privateKey->uuid}";
        $disk = Storage::disk('ssh-keys');

        if ($disk->exists($filename)) {
            $disk->delete($filename);
        }
    }

    protected function ensureStorageDirectoryExists()
    {
        $disk = Storage::disk('ssh-keys');
        $directoryPath = '';

        if (! $disk->exists($directoryPath)) {
            $success = $disk->makeDirectory($directoryPath);
            if (! $success) {
                throw new \Exception('Failed to create SSH keys storage directory');
            }
        }

        // Check if directory is writable by attempting a test file. uniqid() repeats across processes,
        // so a random name keeps one process from deleting the test file of another.
        $testFilename = '.test_write_'.bin2hex(random_bytes(16));
        $testSuccess = $disk->put($testFilename, 'test');

        if (! $testSuccess) {
            throw new \Exception('SSH keys storage directory is not writable. Run on the host: sudo chown -R 9999 /data/coolify/ssh && sudo chmod -R 700 /data/coolify/ssh && docker restart coolify');
        }

        // Clean up test file
        $disk->delete($testFilename);
    }

    public function getKeyLocation()
    {
        return Storage::disk('ssh-keys')->path("ssh_key@{$this->uuid}");
    }

    public function servers()
    {
        return $this->hasMany(Server::class);
    }

    public function applications()
    {
        return $this->hasMany(Application::class);
    }

    public function nodeWorkloads()
    {
        return $this->hasMany(NodeWorkload::class);
    }

    public function nodes(): HasMany
    {
        return $this->hasMany(Node::class);
    }

    public function githubApps()
    {
        return $this->hasMany(GithubApp::class);
    }

    public function gitlabApps()
    {
        return $this->hasMany(GitlabApp::class);
    }

    public function giteaApps()
    {
        return $this->hasMany(GiteaApp::class);
    }

    public function s3Storages(): HasMany
    {
        return $this->hasMany(S3Storage::class);
    }

    public function isInUse()
    {
        return $this->servers()->exists()
            || $this->s3Storages()->exists()
            || $this->applications()->exists()
            || $this->nodeWorkloads()->exists()
            || $this->nodes()->exists()
            || $this->githubApps()->exists()
            || $this->gitlabApps()->exists()
            || $this->giteaApps()->exists();
    }

    public function safeDelete()
    {
        if (! $this->isInUse()) {
            $this->delete();

            return true;
        }

        return false;
    }

    public function isPostQuantum(): bool
    {
        return self::mldsaPublicKey($this->private_key) !== null;
    }

    private static function mldsaPublicKey(?string $privateKey): ?string
    {
        $data = (string) base64_decode(preg_replace('/-----[^-]+-----|\s+/', '', (string) $privateKey));
        if (strlen($data) < 43 || ! str_starts_with($data, "openssh-key-v1\0\0\0\0\4none\0\0\0\4none\0\0\0\0\0\0\0\1")) {
            return null;
        }
        $publicKey = substr($data, 43, unpack('N', $data, 39)[1]);

        return str_starts_with($publicKey, "\0\0\0\x13ssh-mldsa44-ed25519") ? 'ssh-mldsa44-ed25519 '.base64_encode($publicKey) : null;
    }

    public static function generateFingerprint($privateKey)
    {
        if ($publicKey = self::mldsaPublicKey($privateKey)) {
            return AuthorizedKeys::fingerprint($publicKey);
        }

        try {
            self::rejectEncryptedKey($privateKey);
            $key = PublicKeyLoader::load($privateKey);

            return $key->getPublicKey()->getFingerprint('sha256');
        } catch (\Throwable $e) {
            return null;
        }
    }

    public static function generateMd5Fingerprint($privateKey)
    {
        try {
            self::rejectEncryptedKey($privateKey);
            $key = PublicKeyLoader::load($privateKey);

            return $key->getPublicKey()->getFingerprint('md5');
        } catch (\Throwable $e) {
            return null;
        }
    }

    /**
     * Whether another key with this fingerprint exists in the given team.
     *
     * The check is always limited to $teamId, never to the signed in user's
     * team or to all teams. Without a team id nothing can match, because every
     * key belongs to a team.
     */
    public static function fingerprintExists(?string $fingerprint, ?int $excludeId = null, ?int $teamId = null): bool
    {
        if (is_null($fingerprint) || is_null($teamId)) {
            return false;
        }

        return self::query()
            ->where('team_id', $teamId)
            ->where('fingerprint', $fingerprint)
            ->when(! is_null($excludeId), fn ($query) => $query->whereKeyNot($excludeId))
            ->exists();
    }

    public static function cleanupUnusedKeys()
    {
        self::ownedByCurrentTeam()->each(function ($privateKey) {
            $privateKey->safeDelete();
        });
    }
}
