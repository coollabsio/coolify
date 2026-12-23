<?php

namespace App\Actions\Storage;

use App\Enums\BackupStorageType;
use App\Models\S3Storage;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings of a backup storage and tests the connection with them; a failed test rolls the save back.
 * The Livewire storage form (Livewire\Storage\Form) and its Svelte version (Web\Storage\StorageShowController) use
 * this action. The caller authorizes `update` and validates the values with rules(), messages(), and attributes().
 */
class UpdateS3Storage
{
    use AsAction;

    /**
     * `secret` is a new secret or '' to keep the saved one; `privateKeyId` is the key of an SFTP key login, else null.
     *
     * @param  array{name: string|null, description: string|null, endpoint: string, bucket: string|null, region: string, usePathStyleEndpoint: bool, skipTlsVerification: bool, key: string, secret: string, privateKeyId: int|null, isUsable: bool|null}  $values
     *
     * @throws \Throwable when the connection test fails (nothing is saved)
     */
    public function handle(S3Storage $storage, array $values): void
    {
        DB::transaction(function () use ($storage, $values) {
            $storage->name = $values['name'];
            $storage->description = $values['description'];
            $storage->endpoint = $values['endpoint'];
            $storage->bucket = $values['bucket'];
            $storage->region = $values['region'];
            $storage->use_path_style_endpoint = $values['usePathStyleEndpoint'];
            $storage->skip_tls_verification = $storage->isS3() && $values['skipTlsVerification'];
            $storage->key = $values['key'];
            $storage->private_key_id = $storage->type === BackupStorageType::Sftp ? $values['privateKeyId'] : null;
            $storage->secret = $storage->private_key_id ? '' : (filled($values['secret']) ? $values['secret'] : (string) $storage->secret);
            $storage->is_usable = $values['isUsable'];
            $storage->save();

            // Test the connection with the new values. If this fails, the transaction rolls back.
            $storage->testConnection(shouldSave: false, acceptNewHostKey: true);

            $storage->is_usable = true;
            $storage->unusable_email_sent = false;
            $storage->save();
        });
    }

    /**
     * The endpoint from the form fields of the storage type: the server parts for SFTP and FTPS, the URL parts for
     * S3 and WebDAV when the user changed them, else the endpoint as it is.
     *
     * @param  array{scheme: string, host: string, port: string|int|null, path: string}|null  $endpointParts  null when unchanged
     * @param  array{host: string, port: string|int|null, path: string}  $serverParts
     */
    public static function composeEndpoint(S3Storage $storage, string $endpoint, ?array $endpointParts, array $serverParts): string
    {
        $type = $storage->type;
        if ($type === BackupStorageType::Sftp || $type === BackupStorageType::Ftps) {
            return S3Storage::serverEndpoint($type, ...$serverParts);
        }
        if ($endpointParts !== null) {
            return DomainUrlParts::compose(...$endpointParts);
        }

        return $endpoint;
    }

    /**
     * @return array<string, mixed>
     */
    public static function rules(S3Storage $storage, bool $hasSavedSecret, bool $usesKey): array
    {
        $connectionRules = CreateS3Storage::sftpLoginRules(S3Storage::connectionRules($storage->type, trustedInternalHosts: $storage->trustedInternalHosts(), teamId: $storage->team_id, savedEndpoint: $storage->getOriginal('endpoint')), $usesKey);
        if ($hasSavedSecret) {
            $connectionRules['secret'] = ['nullable', 'string', 'max:255'];
        }

        return [
            'isUsable' => 'nullable|boolean',
            'name' => ValidationPatterns::nameRules(required: false),
            'description' => ValidationPatterns::descriptionRules(),
            ...$connectionRules,
            'usePathStyleEndpoint' => 'boolean',
            'skipTlsVerification' => 'boolean',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(S3Storage $storage): array
    {
        if (! $storage->isS3()) {
            return array_merge(ValidationPatterns::combinedMessages(), [
                'key.regex' => 'The Username must not contain line breaks or quotes.',
                'privateKeyId.required' => 'Select the private key to log in with.',
            ]);
        }

        return array_merge(
            ValidationPatterns::combinedMessages(),
            [
                'region.required' => 'The Region field is required.',
                'region.max' => 'The Region may not be greater than 255 characters.',
                'key.required' => 'The Access Key field is required.',
                'key.max' => 'The Access Key may not be greater than 255 characters.',
                'secret.required' => 'The Secret Key field is required.',
                'secret.max' => 'The Secret Key may not be greater than 255 characters.',
                'bucket.required' => 'The Bucket field is required.',
                'endpoint.required' => 'The Endpoint field is required.',
                'endpoint.max' => 'The Endpoint may not be greater than 255 characters.',
            ]
        );
    }

    /**
     * @return array<string, string>
     */
    public static function attributes(S3Storage $storage): array
    {
        $isS3 = $storage->isS3();

        return [
            'isUsable' => 'Is Usable',
            'name' => 'Name',
            'description' => 'Description',
            'region' => 'Region',
            'key' => $isS3 ? 'Key' : 'Username',
            'secret' => $isS3 ? 'Secret' : 'Password',
            'bucket' => 'Bucket',
            'endpoint' => $isS3 ? 'Endpoint' : 'Server',
            'usePathStyleEndpoint' => 'Use path-style URLs',
            'skipTlsVerification' => 'Skip TLS certificate verification',
            'privateKeyId' => 'Private key',
        ];
    }
}
