<?php

namespace App\Livewire\Forms;

use App\Actions\ApiToken\CreateTrustedPublisher;

/**
 * The fields of a new trusted publisher. The permissions and access fields are the ones of an API token.
 */
class TrustedPublisherForm extends ApiTokenForm
{
    public $expiresInDays = null;

    public array $permissions = ['deploy'];

    public string $issuerPreset = 'github';

    public ?string $customIssuer = null;

    public ?string $audience = null;

    public ?string $subject = null;

    /**
     * Extra claims that must match exactly, one `name=value` per line.
     */
    public ?string $claims = null;

    public int|string $tokenTtlMinutes = 15;

    /**
     * Validate the publisher fields. The caller validates the permissions and access like an API token.
     *
     * @return array{issuer: string, audience: string, subject: string, claims: array<string, string>|null, token_ttl_minutes: int}
     */
    public function publisherAttributes(): array
    {
        return CreateTrustedPublisher::attributesOf(
            $this->validate(CreateTrustedPublisher::rules(), CreateTrustedPublisher::messages()),
            'publisherForm.claims',
        );
    }
}
