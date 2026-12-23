<?php

namespace App\Actions\ApiToken;

use App\Models\TrustedPublisher;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates a trusted publisher with the audit log entry. Livewire\Security\ApiTokens and
 * Web\Security\ApiTokenController authorize, validate with rules(), and run ResolveApiTokenAccess first.
 */
class CreateTrustedPublisher
{
    use AsAction;

    public const ISSUERS = [
        'github' => TrustedPublisher::GITHUB_ISSUER,
        'gitlab' => TrustedPublisher::GITLAB_ISSUER,
    ];

    /**
     * The rules of the publisher fields (issuerPreset, customIssuer, audience, subject, claims, tokenTtlMinutes).
     *
     * @return array<string, list<mixed>>
     */
    public static function rules(): array
    {
        return [
            'issuerPreset' => ['required', Rule::in(['github', 'gitlab', 'custom'])],
            'customIssuer' => ['exclude_unless:issuerPreset,custom', 'required', 'string', 'max:255', 'starts_with:https://', new SafeWebhookUrl],
            'audience' => ['required', 'string', 'max:255'],
            'subject' => ['required', 'string', 'max:255', 'not_regex:/^\*+$/'],
            'claims' => ['nullable', 'string', 'max:2000'],
            'tokenTtlMinutes' => ['required', 'integer', 'min:1', 'max:'.TrustedPublisher::MAX_TOKEN_TTL_MINUTES],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return ['subject.not_regex' => 'The subject must not match every workflow.'];
    }

    /**
     * The model attributes of validated publisher fields.
     *
     * @param  array<string, mixed>  $validated
     * @return array{issuer: string, audience: string, subject: string, claims: array<string, string>|null, token_ttl_minutes: int}
     *
     * @throws ValidationException on $claimsField when a claim line is not `name=value`
     */
    public static function attributesOf(array $validated, string $claimsField = 'claims'): array
    {
        return [
            'issuer' => $validated['issuerPreset'] === 'custom' ? $validated['customIssuer'] : self::ISSUERS[$validated['issuerPreset']],
            'audience' => $validated['audience'],
            'subject' => $validated['subject'],
            'claims' => self::parseClaims($validated['claims'] ?? null, $claimsField),
            'token_ttl_minutes' => (int) $validated['tokenTtlMinutes'],
        ];
    }

    /**
     * Extra claims that must match exactly, one `name=value` per line.
     *
     * @return array<string, string>|null
     */
    private static function parseClaims(?string $text, string $claimsField): ?array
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
                    $claimsField => 'Write each claim as name=value on its own line. Set the subject in the Subject field.',
                ]);
            }
            $claims[$name] = $value;
        }

        return $claims === [] ? null : $claims;
    }

    /**
     * @param  array{issuer: string, audience: string, subject: string, claims: array<string, string>|null, token_ttl_minutes: int}  $attributes
     * @param  list<string>  $permissions
     * @param  list<array{scope: string, uuid: string}>|null  $scopes
     *
     * @throws \Exception with the message for the user when the permissions include root or terminal
     */
    public function handle(User $user, int $teamId, string $name, array $attributes, array $permissions, ?array $scopes): TrustedPublisher
    {
        if (array_diff($permissions, TrustedPublisher::ABILITIES) !== []) {
            throw new \Exception('A trusted publisher cannot issue tokens with root or terminal permissions.');
        }

        $publisher = TrustedPublisher::create([
            ...$attributes,
            'user_id' => $user->id,
            'team_id' => $teamId,
            'name' => $name,
            'abilities' => $permissions,
            'scopes' => $scopes,
        ]);
        auditLog('ui.trusted_publisher.created', [
            'team_id' => $teamId,
            'trusted_publisher_uuid' => $publisher->uuid,
            'trusted_publisher_name' => $publisher->name,
            'issuer' => $publisher->issuer,
            'subject' => $publisher->subject,
            'claims' => $publisher->claims,
            'abilities' => $permissions,
            'scopes' => $scopes,
        ]);

        return $publisher;
    }

    /**
     * Deletes a publisher of the user in the team. Its issued tokens stop working at once.
     *
     * @throws ModelNotFoundException for a publisher of another user or team
     */
    public static function delete(User $user, int $teamId, int $id): void
    {
        $publisher = self::ownPublishers($user, $teamId)->findOrFail($id);
        $publisher->tokens()->delete();
        $publisher->delete();
        auditLog('ui.trusted_publisher.deleted', [
            'team_id' => $teamId,
            'trusted_publisher_uuid' => $publisher->uuid,
            'trusted_publisher_name' => $publisher->name,
        ]);
    }

    /**
     * The publishers of the user in the team, newest first, with the count of their unexpired tokens.
     *
     * @return Builder<TrustedPublisher>
     */
    public static function ownPublishers(User $user, int $teamId): Builder
    {
        return TrustedPublisher::query()
            ->where('user_id', $user->id)
            ->where('team_id', $teamId)
            ->withCount(['tokens as active_tokens_count' => fn ($query) => $query->where('expires_at', '>', now())])
            ->latest()
            ->orderByDesc('id');
    }
}
