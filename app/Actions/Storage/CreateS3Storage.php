<?php

namespace App\Actions\Storage;

use App\Enums\BackupStorageType;
use App\Models\S3Storage;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Uri;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates, tests, and saves a new backup storage. The Livewire "New storage" form (Livewire\Storage\Create) and
 * its Svelte version (Web\StorageController::store()) use this action. The caller authorizes the user and makes
 * sure that the team is the team that the form was opened for.
 */
class CreateS3Storage
{
    use AsAction;

    /**
     * `endpoint` is used for S3 and WebDAV (it is normalized here), `serverParts` for SFTP and FTPS.
     *
     * @param  array{type?: string, name?: string|null, description?: string|null, region?: string|null, key?: string|null, secret?: string|null, bucket?: string|null, endpoint?: string|null, serverParts?: array{host?: string, port?: string|int|null, path?: string}, sftpAuth?: string|null, privateKeyId?: int|string|null, usePathStyleEndpoint?: mixed, skipTlsVerification?: mixed}  $input
     *
     * @throws ValidationException with the field keys of the forms (for example `privateKeyId`)
     * @throws \Throwable when the connection test fails
     */
    public function handle(array $input, int $teamId): S3Storage
    {
        $type = BackupStorageType::tryFrom((string) ($input['type'] ?? '')) ?? BackupStorageType::S3;
        $isS3 = $type === BackupStorageType::S3;
        $usesKey = $type === BackupStorageType::Sftp && ($input['sftpAuth'] ?? null) === 'key';

        if ($type === BackupStorageType::Sftp || $type === BackupStorageType::Ftps) {
            $parts = (array) ($input['serverParts'] ?? []);
            $input['endpoint'] = S3Storage::serverEndpoint($type, (string) ($parts['host'] ?? ''), (string) ($parts['port'] ?? ''), (string) ($parts['path'] ?? ''));
        } else {
            $input['endpoint'] = $this->normalizeEndpoint((string) ($input['endpoint'] ?? ''));
        }

        Validator::make($input, [
            'type' => ['required', Rule::enum(BackupStorageType::class)],
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            ...self::sftpLoginRules(S3Storage::connectionRules($type, teamId: $teamId), $usesKey),
            'usePathStyleEndpoint' => 'boolean',
            'skipTlsVerification' => 'boolean',
        ], $this->messages($type), $this->attributes($isS3))->validate();

        $storage = new S3Storage;
        $storage->type = $type;
        $storage->name = $input['name'];
        $storage->description = $input['description'] ?? null;
        $storage->region = $isS3 ? $input['region'] : 'us-east-1';
        $storage->key = $input['key'];
        $storage->private_key_id = $usesKey ? (int) $input['privateKeyId'] : null;
        $storage->secret = $storage->private_key_id ? '' : ($input['secret'] ?? '');
        $storage->bucket = $isS3 ? $input['bucket'] : '';
        $storage->use_path_style_endpoint = filter_var($input['usePathStyleEndpoint'] ?? false, FILTER_VALIDATE_BOOLEAN);
        $storage->skip_tls_verification = $isS3 && filter_var($input['skipTlsVerification'] ?? false, FILTER_VALIDATE_BOOLEAN);
        $storage->endpoint = $input['endpoint'] ?: "https://s3.{$storage->region}.amazonaws.com";
        $storage->team_id = $teamId;
        $storage->testConnection(acceptNewHostKey: true);
        $storage->save();

        return $storage;
    }

    /**
     * Replaces the `secret` and `private_key_id` rules of S3Storage::connectionRules() with rules for the SFTP login
     * method: `sftpAuth` ("password" or "key"), `privateKeyId`, and `secret`.
     *
     * @param  array<string, mixed>  $rules
     * @return array<string, mixed>
     */
    public static function sftpLoginRules(array $rules, bool $usesKey): array
    {
        if (! array_key_exists('private_key_id', $rules)) {
            return $rules;
        }

        $keyRules = $rules['private_key_id'];
        unset($rules['private_key_id']);
        $rules['sftpAuth'] = ['required', 'in:password,key'];
        $rules['privateKeyId'] = [$usesKey ? 'required' : 'nullable', ...array_slice($keyRules, 1)];
        $rules['secret'] = [$usesKey ? 'nullable' : 'required', 'string', 'max:255'];

        return $rules;
    }

    /**
     * The escaped error text for the "Failed to create storage." toast. A link to the instance settings in the
     * message becomes a clickable link.
     */
    public static function errorDescription(\Throwable $exception): string
    {
        $settingsUrl = route('settings.advanced').'#endpoint-section';
        $description = e($exception->getMessage());

        if (! str_contains($exception->getMessage(), $settingsUrl)) {
            return $description;
        }

        $link = '<a class="font-medium underline" href="'.e($settingsUrl).'">Set them here.</a>';

        return str_replace(e($settingsUrl), $link, $description);
    }

    /**
     * @return array<string, string>
     */
    private function messages(BackupStorageType $type): array
    {
        if ($type !== BackupStorageType::S3) {
            return array_merge(ValidationPatterns::combinedMessages(), [
                'key.regex' => 'The Username must not contain line breaks or quotes.',
                'privateKeyId.required' => 'Select the private key to log in with.',
            ]);
        }

        return array_merge(ValidationPatterns::combinedMessages(), [
            'region.required' => 'The Region field is required.',
            'region.max' => 'The Region may not be greater than 255 characters.',
            'key.required' => 'The Access Key field is required.',
            'key.max' => 'The Access Key may not be greater than 255 characters.',
            'secret.required' => 'The Secret Key field is required.',
            'secret.max' => 'The Secret Key may not be greater than 255 characters.',
            'bucket.required' => 'The Bucket field is required.',
            'endpoint.required' => 'The Endpoint field is required.',
            'endpoint.max' => 'The Endpoint may not be greater than 255 characters.',
        ]);
    }

    /**
     * @return array<string, string>
     */
    private function attributes(bool $isS3): array
    {
        return [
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

    private function normalizeEndpoint(string $endpoint): string
    {
        $endpoint = trim($endpoint);

        if (preg_match('/^(?:https?:|[a-z][a-z0-9+.-]*:\/\/)/i', $endpoint) !== 1) {
            $endpoint = 'https://'.$endpoint;
        }

        if (str($endpoint)->contains('digitaloceanspaces.com')) {
            $host = Uri::of($endpoint)->host();

            if (preg_match('/^(.+)\.([^.]+\.digitaloceanspaces\.com)$/', $host, $matches)) {
                return "https://{$matches[2]}";
            }
        }

        return $endpoint;
    }
}
