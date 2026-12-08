<?php

namespace App\Livewire\Forms;

use App\Models\TrustedPublisher;
use App\Rules\SafeWebhookUrl;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;

/**
 * The fields of a new trusted publisher. The permissions and access fields are the ones of an API token.
 */
class TrustedPublisherForm extends ApiTokenForm
{
    public const ISSUERS = [
        'github' => TrustedPublisher::GITHUB_ISSUER,
        'gitlab' => TrustedPublisher::GITLAB_ISSUER,
    ];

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
        $validated = $this->validate([
            'issuerPreset' => ['required', Rule::in(['github', 'gitlab', 'custom'])],
            'customIssuer' => ['exclude_unless:issuerPreset,custom', 'required', 'string', 'max:255', 'starts_with:https://', SafeWebhookUrl::forGitSource()],
            'audience' => ['required', 'string', 'max:255'],
            'subject' => ['required', 'string', 'max:255', 'not_regex:/^\*+$/'],
            'claims' => ['nullable', 'string', 'max:2000'],
            'tokenTtlMinutes' => ['required', 'integer', 'min:1', 'max:'.TrustedPublisher::MAX_TOKEN_TTL_MINUTES],
        ], [
            'subject.not_regex' => 'The subject must not match every workflow.',
        ]);

        return [
            'issuer' => $validated['issuerPreset'] === 'custom' ? rtrim($validated['customIssuer'], '/') : self::ISSUERS[$validated['issuerPreset']],
            'audience' => $validated['audience'],
            'subject' => $validated['subject'],
            'claims' => $this->parseClaims($validated['claims'] ?? null),
            'token_ttl_minutes' => (int) $validated['tokenTtlMinutes'],
        ];
    }

    /**
     * @return array<string, string>|null
     */
    private function parseClaims(?string $text): ?array
    {
        $claims = [];
        foreach (preg_split('/\R/', (string) $text) as $line) {
            $line = trim($line);
            if ($line === '') {
                continue;
            }
            [$name, $value] = array_map('trim', explode('=', $line, 2)) + [1 => ''];
            if (preg_match('/^[A-Za-z0-9_.:-]+$/', $name) !== 1 || $value === '' || $name === 'sub') {
                throw ValidationException::withMessages([
                    'publisherForm.claims' => 'Write each claim as name=value on its own line. Set the subject in the Subject field.',
                ]);
            }
            $claims[$name] = $value;
        }

        return $claims === [] ? null : $claims;
    }
}
