<?php

namespace App\Actions\Storage;

use App\Enums\BackupStorageType;
use App\Models\S3Storage;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Validate connection" of a backup storage: tests the values of the form (not saved), and saves only the result
 * (is_usable) and, for the same SFTP server, the host key. The Livewire storage form (Livewire\Storage\Form) and its
 * Svelte version (Web\Storage\StorageShowController) use this action. The caller authorizes `validateConnection`.
 */
class TestS3StorageConnection
{
    use AsAction;

    /**
     * `secret` is a new secret or '' to use the saved one.
     *
     * @param  array{name: string|null, description: string|null, endpoint: string, bucket: string|null, region: string, usePathStyleEndpoint: bool, skipTlsVerification: bool, key: string, secret: string, privateKeyId: int|null}  $values
     * @return array{ok: bool, isUsable: bool|null, usePathStyleEndpoint: bool|null, description: string} `usePathStyleEndpoint` is the style that worked (null after a failure)
     */
    public function handle(S3Storage $storage, array $values): array
    {
        $testedStorage = new S3Storage;
        try {
            $testedStorage->type = $storage->type;
            $testedStorage->uuid = $storage->uuid;
            $testedStorage->team_id = $storage->team_id;
            $testedStorage->unusable_email_sent = $storage->unusable_email_sent;
            $testedStorage->name = $values['name'];
            $testedStorage->description = $values['description'];
            // The saved host key applies while the host and the port stay the same; the endpoint setter removes it otherwise.
            $testedStorage->endpoint = $storage->endpoint;
            $testedStorage->sftp_host_key = $storage->sftp_host_key;
            $testedStorage->endpoint = $values['endpoint'];
            $testedStorage->bucket = $values['bucket'];
            $testedStorage->region = $values['region'];
            $testedStorage->use_path_style_endpoint = $values['usePathStyleEndpoint'];
            $testedStorage->skip_tls_verification = $testedStorage->isS3() && $values['skipTlsVerification'];
            $testedStorage->key = $values['key'];
            $testedStorage->private_key_id = $testedStorage->type === BackupStorageType::Sftp ? $values['privateKeyId'] : null;
            $testedStorage->secret = $testedStorage->private_key_id ? '' : (filled($values['secret']) ? $values['secret'] : (string) $storage->secret);

            $testedStorage->testConnection(acceptNewHostKey: true);
            $switchedToVirtualHostedStyle = $values['usePathStyleEndpoint'] && ! $testedStorage->usesPathStyleEndpoint();

            $storage->is_usable = $testedStorage->is_usable;
            $storage->unusable_email_sent = $testedStorage->unusable_email_sent;
            if ($testedStorage->endpoint === $storage->endpoint) {
                $storage->sftp_host_key = $testedStorage->sftp_host_key;
            }
            $storage->save();

            return [
                'ok' => true,
                'isUsable' => $testedStorage->is_usable,
                'usePathStyleEndpoint' => $testedStorage->usesPathStyleEndpoint(),
                'description' => match (true) {
                    $switchedToVirtualHostedStyle => 'The provider rejects path-style URLs, so "Use path-style URLs" is now off. Save to keep it.',
                    $testedStorage->isS3() => 'Tested with "ListObjectsV2" action.',
                    default => 'Tested by listing the backup directory.',
                },
            ];
        } catch (\Throwable $e) {
            $storage->is_usable = $testedStorage->is_usable;
            $storage->unusable_email_sent = $testedStorage->unusable_email_sent;
            $storage->save();

            return ['ok' => false, 'isUsable' => $testedStorage->is_usable, 'usePathStyleEndpoint' => null, 'description' => $e->getMessage()];
        }
    }
}
