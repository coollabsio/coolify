<?php

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\GotifyNotificationSettings;
use App\Models\NtfyNotificationSettings;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;
use App\Rules\SafeSmtpHost;
use App\Rules\SafeWebhookUrl;
use App\Rules\ValidHostname;
use App\Support\SmtpPresets;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use OpenApi\Attributes as OA;

class NotificationsController extends Controller
{
    /**
     * @return array{model: class-string<Model>, rules: array<string, mixed>}
     */
    private function channelConfig(string $channel): array
    {
        return match ($channel) {
            'email' => [
                'model' => EmailNotificationSettings::class,
                'rules' => [
                    'smtp_enabled' => 'sometimes|boolean',
                    'smtp_from_address' => 'sometimes|nullable|email',
                    'smtp_from_name' => 'sometimes|nullable|string|max:255',
                    'smtp_recipients' => 'sometimes|nullable|string|max:1000',
                    'smtp_host' => ['sometimes', 'nullable', 'string', 'max:255', new SafeSmtpHost],
                    'smtp_port' => 'sometimes|nullable|integer|min:1|max:65535',
                    'smtp_encryption' => 'sometimes|nullable|string|in:starttls,tls,none',
                    'smtp_username' => 'sometimes|nullable|string|max:255',
                    'smtp_password' => 'sometimes|nullable|string|max:255',
                    'smtp_timeout' => 'sometimes|nullable|integer|min:0',
                    'smtp_ehlo_domain' => ['sometimes', 'nullable', 'string', 'max:255', new ValidHostname],
                    'resend_enabled' => 'sometimes|boolean',
                    'resend_api_key' => 'sometimes|nullable|string|max:255',
                    'resend_from_address' => 'sometimes|nullable|email',
                    'resend_from_name' => 'sometimes|nullable|string|max:255',
                    'use_instance_email_settings' => 'sometimes|boolean',
                    'deployment_success_email_notifications' => 'sometimes|boolean',
                    'deployment_failure_email_notifications' => 'sometimes|boolean',
                    'deployment_commit_details_email_notifications' => 'sometimes|boolean',
                    'status_change_email_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_email_notifications' => 'sometimes|boolean',
                    'backup_success_email_notifications' => 'sometimes|boolean',
                    'backup_failure_email_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_email_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_email_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_email_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_email_notifications' => 'sometimes|boolean',
                    'server_disk_usage_email_notifications' => 'sometimes|boolean',
                    'server_reachable_email_notifications' => 'sometimes|boolean',
                    'server_unreachable_email_notifications' => 'sometimes|boolean',
                    'server_patch_email_notifications' => 'sometimes|boolean',
                    'server_auto_update_email_notifications' => 'sometimes|boolean',
                    'traefik_outdated_email_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_email_notifications' => 'sometimes|boolean',
                ],
            ],
            'discord' => [
                'model' => DiscordNotificationSettings::class,
                'rules' => [
                    'discord_enabled' => 'sometimes|boolean',
                    'discord_webhook_url' => ['sometimes', 'nullable', 'string', new SafeWebhookUrl],
                    'deployment_success_discord_notifications' => 'sometimes|boolean',
                    'deployment_failure_discord_notifications' => 'sometimes|boolean',
                    'status_change_discord_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_discord_notifications' => 'sometimes|boolean',
                    'backup_success_discord_notifications' => 'sometimes|boolean',
                    'backup_failure_discord_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_discord_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_discord_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_discord_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_discord_notifications' => 'sometimes|boolean',
                    'server_disk_usage_discord_notifications' => 'sometimes|boolean',
                    'server_reachable_discord_notifications' => 'sometimes|boolean',
                    'server_unreachable_discord_notifications' => 'sometimes|boolean',
                    'server_patch_discord_notifications' => 'sometimes|boolean',
                    'server_auto_update_discord_notifications' => 'sometimes|boolean',
                    'traefik_outdated_discord_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_discord_notifications' => 'sometimes|boolean',
                    'discord_ping_enabled' => 'sometimes|boolean',
                    'discord_ping_text' => 'sometimes|nullable|string|max:500',
                ],
            ],
            'slack' => [
                'model' => SlackNotificationSettings::class,
                'rules' => [
                    'slack_enabled' => 'sometimes|boolean',
                    'slack_webhook_url' => ['sometimes', 'nullable', 'string', new SafeWebhookUrl],
                    'deployment_success_slack_notifications' => 'sometimes|boolean',
                    'deployment_failure_slack_notifications' => 'sometimes|boolean',
                    'status_change_slack_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_slack_notifications' => 'sometimes|boolean',
                    'backup_success_slack_notifications' => 'sometimes|boolean',
                    'backup_failure_slack_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_slack_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_slack_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_slack_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_slack_notifications' => 'sometimes|boolean',
                    'server_disk_usage_slack_notifications' => 'sometimes|boolean',
                    'server_reachable_slack_notifications' => 'sometimes|boolean',
                    'server_unreachable_slack_notifications' => 'sometimes|boolean',
                    'server_patch_slack_notifications' => 'sometimes|boolean',
                    'server_auto_update_slack_notifications' => 'sometimes|boolean',
                    'traefik_outdated_slack_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_slack_notifications' => 'sometimes|boolean',
                ],
            ],
            'telegram' => [
                'model' => TelegramNotificationSettings::class,
                'rules' => [
                    'telegram_enabled' => 'sometimes|boolean',
                    'telegram_token' => 'sometimes|nullable|string|max:255',
                    'telegram_chat_id' => 'sometimes|nullable|string|max:255',
                    'deployment_success_telegram_notifications' => 'sometimes|boolean',
                    'deployment_failure_telegram_notifications' => 'sometimes|boolean',
                    'status_change_telegram_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_telegram_notifications' => 'sometimes|boolean',
                    'backup_success_telegram_notifications' => 'sometimes|boolean',
                    'backup_failure_telegram_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_telegram_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_telegram_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_telegram_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_telegram_notifications' => 'sometimes|boolean',
                    'server_disk_usage_telegram_notifications' => 'sometimes|boolean',
                    'server_reachable_telegram_notifications' => 'sometimes|boolean',
                    'server_unreachable_telegram_notifications' => 'sometimes|boolean',
                    'server_patch_telegram_notifications' => 'sometimes|boolean',
                    'server_auto_update_telegram_notifications' => 'sometimes|boolean',
                    'traefik_outdated_telegram_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_telegram_notifications' => 'sometimes|boolean',
                    'telegram_notifications_deployment_success_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_deployment_failure_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_status_change_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_restart_limit_reached_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_backup_success_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_backup_failure_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_scheduled_task_success_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_scheduled_task_failure_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_docker_cleanup_success_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_docker_cleanup_failure_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_server_disk_usage_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_server_reachable_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_server_unreachable_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_server_patch_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_server_auto_update_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_traefik_outdated_thread_id' => 'sometimes|nullable|string|max:255',
                    'telegram_notifications_image_vulnerabilities_thread_id' => 'sometimes|nullable|string|max:255',
                ],
            ],
            'pushover' => [
                'model' => PushoverNotificationSettings::class,
                'rules' => [
                    'pushover_enabled' => 'sometimes|boolean',
                    'pushover_user_key' => 'sometimes|nullable|string|max:255',
                    'pushover_api_token' => 'sometimes|nullable|string|max:255',
                    'deployment_success_pushover_notifications' => 'sometimes|boolean',
                    'deployment_failure_pushover_notifications' => 'sometimes|boolean',
                    'status_change_pushover_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_pushover_notifications' => 'sometimes|boolean',
                    'backup_success_pushover_notifications' => 'sometimes|boolean',
                    'backup_failure_pushover_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_pushover_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_pushover_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_pushover_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_pushover_notifications' => 'sometimes|boolean',
                    'server_disk_usage_pushover_notifications' => 'sometimes|boolean',
                    'server_reachable_pushover_notifications' => 'sometimes|boolean',
                    'server_unreachable_pushover_notifications' => 'sometimes|boolean',
                    'server_patch_pushover_notifications' => 'sometimes|boolean',
                    'server_auto_update_pushover_notifications' => 'sometimes|boolean',
                    'traefik_outdated_pushover_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_pushover_notifications' => 'sometimes|boolean',
                ],
            ],
            'ntfy' => [
                'model' => NtfyNotificationSettings::class,
                // Stored credentials must not follow a changed server URL to a new destination.
                'credentials_bound_to' => ['ntfy_url' => ['ntfy_token', 'ntfy_username', 'ntfy_password']],
                'rules' => [
                    'ntfy_enabled' => 'sometimes|boolean',
                    'ntfy_url' => ['sometimes', 'nullable', 'string', new SafeWebhookUrl],
                    'ntfy_topic' => ['sometimes', 'nullable', 'string', 'max:64', 'regex:/\A[a-zA-Z0-9_-]+\z/'],
                    'ntfy_auth_method' => 'sometimes|string|in:none,token,basic',
                    'ntfy_token' => ['sometimes', 'nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'],
                    'ntfy_username' => ['sometimes', 'nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'],
                    'ntfy_password' => ['sometimes', 'nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'],
                    'ntfy_priority_success_events' => 'sometimes|integer|between:1,5',
                    'ntfy_priority_info_events' => 'sometimes|integer|between:1,5',
                    'ntfy_priority_warning_events' => 'sometimes|integer|between:1,5',
                    'ntfy_priority_error_events' => 'sometimes|integer|between:1,5',
                    'deployment_success_ntfy_notifications' => 'sometimes|boolean',
                    'deployment_failure_ntfy_notifications' => 'sometimes|boolean',
                    'status_change_ntfy_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_ntfy_notifications' => 'sometimes|boolean',
                    'backup_success_ntfy_notifications' => 'sometimes|boolean',
                    'backup_failure_ntfy_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_ntfy_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_ntfy_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_ntfy_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_ntfy_notifications' => 'sometimes|boolean',
                    'server_disk_usage_ntfy_notifications' => 'sometimes|boolean',
                    'server_reachable_ntfy_notifications' => 'sometimes|boolean',
                    'server_unreachable_ntfy_notifications' => 'sometimes|boolean',
                    'server_patch_ntfy_notifications' => 'sometimes|boolean',
                    'server_auto_update_ntfy_notifications' => 'sometimes|boolean',
                    'traefik_outdated_ntfy_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_ntfy_notifications' => 'sometimes|boolean',
                ],
            ],
            'gotify' => [
                'model' => GotifyNotificationSettings::class,
                'credentials_bound_to' => ['gotify_url' => ['gotify_token']],
                'rules' => [
                    'gotify_enabled' => 'sometimes|boolean',
                    'gotify_url' => ['sometimes', 'nullable', 'string', new SafeWebhookUrl],
                    'gotify_token' => ['sometimes', 'nullable', 'string', 'max:255', 'not_regex:/[\x00-\x1F\x7F]/'],
                    'deployment_success_gotify_notifications' => 'sometimes|boolean',
                    'deployment_failure_gotify_notifications' => 'sometimes|boolean',
                    'status_change_gotify_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_gotify_notifications' => 'sometimes|boolean',
                    'backup_success_gotify_notifications' => 'sometimes|boolean',
                    'backup_failure_gotify_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_gotify_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_gotify_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_gotify_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_gotify_notifications' => 'sometimes|boolean',
                    'server_disk_usage_gotify_notifications' => 'sometimes|boolean',
                    'server_reachable_gotify_notifications' => 'sometimes|boolean',
                    'server_unreachable_gotify_notifications' => 'sometimes|boolean',
                    'server_patch_gotify_notifications' => 'sometimes|boolean',
                    'server_auto_update_gotify_notifications' => 'sometimes|boolean',
                    'traefik_outdated_gotify_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_gotify_notifications' => 'sometimes|boolean',
                ],
            ],
            'webhook' => [
                'model' => WebhookNotificationSettings::class,
                'rules' => [
                    'webhook_enabled' => 'sometimes|boolean',
                    'webhook_url' => ['sometimes', 'nullable', 'string', new SafeWebhookUrl],
                    'webhook_authorization_header' => ['sometimes', 'nullable', 'string', 'max:4096', 'not_regex:/[\r\n]/'],
                    'deployment_success_webhook_notifications' => 'sometimes|boolean',
                    'deployment_failure_webhook_notifications' => 'sometimes|boolean',
                    'status_change_webhook_notifications' => 'sometimes|boolean',
                    'restart_limit_reached_webhook_notifications' => 'sometimes|boolean',
                    'backup_success_webhook_notifications' => 'sometimes|boolean',
                    'backup_failure_webhook_notifications' => 'sometimes|boolean',
                    'scheduled_task_success_webhook_notifications' => 'sometimes|boolean',
                    'scheduled_task_failure_webhook_notifications' => 'sometimes|boolean',
                    'docker_cleanup_success_webhook_notifications' => 'sometimes|boolean',
                    'docker_cleanup_failure_webhook_notifications' => 'sometimes|boolean',
                    'server_disk_usage_webhook_notifications' => 'sometimes|boolean',
                    'server_reachable_webhook_notifications' => 'sometimes|boolean',
                    'server_unreachable_webhook_notifications' => 'sometimes|boolean',
                    'server_patch_webhook_notifications' => 'sometimes|boolean',
                    'server_auto_update_webhook_notifications' => 'sometimes|boolean',
                    'traefik_outdated_webhook_notifications' => 'sometimes|boolean',
                    'image_vulnerabilities_webhook_notifications' => 'sometimes|boolean',
                ],
            ],
            default => throw new \InvalidArgumentException("Unknown notification channel [{$channel}]."),
        };
    }

    /**
     * @return list<string>
     */
    private function allowedFields(string $channel): array
    {
        $config = $this->channelConfig($channel);
        /** @var Model $model */
        $model = new $config['model'];

        return array_values(array_filter(
            $model->getFillable(),
            fn (string $field): bool => $field !== 'team_id'
        ));
    }

    private function serializeSettings(Model $settings): array
    {
        exposeSensitiveFields($settings);

        $settings->makeHidden(['team']);

        return serializeApiResponse($settings)->toArray();
    }

    private function resolveSettings(string $channel, int $teamId): Model
    {
        $config = $this->channelConfig($channel);
        $modelClass = $config['model'];

        /** @var Model $settings */
        $settings = $modelClass::query()->firstOrCreate(['team_id' => $teamId]);
        if ($settings->wasRecentlyCreated) {
            $settings->refresh();
        }
        $settings->setRelation('team', Team::query()->findOrFail($teamId));

        return $settings;
    }

    private function showChannel(string $channel): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $settings = $this->resolveSettings($channel, $teamId);
        $this->authorize('view', $settings);

        return response()->json($this->serializeSettings($settings));
    }

    private function channelErrors(string $channel, Model $settings): array
    {
        if ($settings instanceof EmailNotificationSettings) {
            return $this->emailErrors($settings);
        }

        $enabled = $channel.'_enabled';
        if (! $settings->{$enabled}) {
            return [];
        }

        // Old incomplete channels can still change their event switches.
        $errors = [];
        foreach ([
            'discord_webhook_url' => 'Discord Webhook URL is required.',
            'telegram_token' => 'Telegram Token is required.',
            'telegram_chat_id' => 'Telegram Chat ID is required.',
            'slack_webhook_url' => 'Slack Webhook URL is required.',
            'pushover_user_key' => 'Pushover User Key is required.',
            'pushover_api_token' => 'Pushover API Token is required.',
            'ntfy_url' => 'Ntfy Server URL is required.',
            'ntfy_topic' => 'Ntfy Topic is required.',
            'gotify_url' => 'Gotify Server URL is required.',
            'gotify_token' => 'Gotify Application Token is required.',
            'webhook_url' => 'Webhook URL is required.',
        ] as $field => $message) {
            if ($settings->isFillable($field) && $settings->isDirty([$enabled, $field]) && blank($settings->{$field})) {
                $errors[$field][] = $message;
            }
        }

        return $errors;
    }

    private function emailErrors(EmailNotificationSettings $settings): array
    {
        $connection = array_filter($settings->getFillable(), fn ($field) => str_starts_with($field, 'smtp_')
            || str_starts_with($field, 'resend_') || $field === 'use_instance_email_settings');
        if ($settings->use_instance_email_settings || ! $settings->isDirty($connection)) {
            return [];
        }

        $rules = [];
        if ($settings->smtp_enabled) {
            $login = Rule::requiredIf(SmtpPresets::requiresLogin($settings->smtp_host));
            $rules = [
                'smtp_from_address' => 'required|email',
                'smtp_from_name' => 'required|string',
                'smtp_host' => 'required|string',
                'smtp_port' => 'required|numeric',
                'smtp_encryption' => 'required|string|in:starttls,tls,none',
                'smtp_username' => [$login, 'nullable', 'string'],
                'smtp_password' => [$login, 'nullable', 'required_with:smtp_username', 'string'],
                'smtp_timeout' => 'nullable|numeric',
                'smtp_ehlo_domain' => ['nullable', 'string', new ValidHostname],
            ];
        }
        if ($settings->resend_enabled) {
            $rules += [
                'resend_api_key' => 'required|string',
                'resend_from_address' => 'required|email',
                'resend_from_name' => 'required|string',
            ];
        }

        return Validator::make($settings->only(array_keys($rules)), $rules, [
            'smtp_from_address.required' => 'From Address is required.',
            'smtp_from_address.email' => 'Please enter a valid email address.',
            'smtp_from_name.required' => 'From Name is required.',
            'smtp_host.required' => 'SMTP Host is required.',
            'smtp_port.required' => 'SMTP Port is required.',
            'smtp_port.numeric' => 'SMTP Port must be a number.',
            'smtp_username.required' => 'This provider needs a username.',
            'smtp_password.required' => 'This provider needs a password.',
            'smtp_password.required_with' => 'Enter the password for this username.',
            'smtp_encryption.required' => 'Encryption type is required.',
            'resend_api_key.required' => 'Resend API Key is required.',
            'resend_from_address.required' => 'From Address is required.',
            'resend_from_address.email' => 'Please enter a valid email address.',
            'resend_from_name.required' => 'From Name is required.',
        ])->errors()->toArray();
    }

    private function updateChannel(Request $request, string $channel): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $allowedFields = $this->allowedFields($channel);
        $body = $request->json()->all();
        $config = $this->channelConfig($channel);

        $validator = Validator::make($body, $config['rules']);

        $extraFields = array_diff(array_keys($body), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $settings = $this->resolveSettings($channel, $teamId);
        $this->authorize('update', $settings);

        $settings->fill(array_intersect_key($body, array_flip($allowedFields)));
        foreach ($config['credentials_bound_to'] ?? [] as $destinationField => $credentialFields) {
            if (! $settings->isDirty($destinationField)) {
                continue;
            }
            foreach (array_diff($credentialFields, array_keys($body)) as $credentialField) {
                $settings->{$credentialField} = null;
            }
        }
        if ($settings instanceof NtfyNotificationSettings) {
            $settings->clearUnusedCredentials();
        }
        $errors = $this->channelErrors($channel, $settings);
        if ($errors !== []) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
        }
        $settings->save();

        auditLog("api.notifications.{$channel}.updated", [
            'team_id' => $teamId,
            'changed_fields' => array_values(array_intersect($allowedFields, array_keys($body))),
        ]);

        $settings->refresh();
        $settings->setRelation('team', Team::query()->findOrFail($teamId));

        return response()->json($this->serializeSettings($settings));
    }

    #[OA\Get(
        summary: 'Get email notification settings',
        description: 'Get the current team email notification settings, including `smtp_ehlo_domain`, the hostname sent with SMTP EHLO. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/email',
        operationId: 'get-current-team-email-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Email notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function email(Request $request): JsonResponse
    {
        return $this->showChannel('email');
    }

    #[OA\Patch(
        summary: 'Update email notification settings',
        description: 'Update the current team email notification settings. Set `smtp_ehlo_domain` to a valid hostname to control the SMTP EHLO domain, or `null` to use the system default.',
        path: '/notifications/email',
        operationId: 'update-current-team-email-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated email notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_email(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'email');
    }

    #[OA\Get(
        summary: 'Get Discord notification settings',
        description: 'Get the current team Discord notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/discord',
        operationId: 'get-current-team-discord-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Discord notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function discord(Request $request): JsonResponse
    {
        return $this->showChannel('discord');
    }

    #[OA\Patch(
        summary: 'Update Discord notification settings',
        description: 'Update the current team Discord notification settings.',
        path: '/notifications/discord',
        operationId: 'update-current-team-discord-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Discord notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_discord(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'discord');
    }

    #[OA\Get(
        summary: 'Get Slack notification settings',
        description: 'Get the current team Slack notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/slack',
        operationId: 'get-current-team-slack-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Slack notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function slack(Request $request): JsonResponse
    {
        return $this->showChannel('slack');
    }

    #[OA\Patch(
        summary: 'Update Slack notification settings',
        description: 'Update the current team Slack notification settings.',
        path: '/notifications/slack',
        operationId: 'update-current-team-slack-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Slack notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_slack(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'slack');
    }

    #[OA\Get(
        summary: 'Get Telegram notification settings',
        description: 'Get the current team Telegram notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/telegram',
        operationId: 'get-current-team-telegram-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Telegram notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function telegram(Request $request): JsonResponse
    {
        return $this->showChannel('telegram');
    }

    #[OA\Patch(
        summary: 'Update Telegram notification settings',
        description: 'Update the current team Telegram notification settings.',
        path: '/notifications/telegram',
        operationId: 'update-current-team-telegram-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Telegram notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_telegram(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'telegram');
    }

    #[OA\Get(
        summary: 'Get Pushover notification settings',
        description: 'Get the current team Pushover notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/pushover',
        operationId: 'get-current-team-pushover-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Pushover notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function pushover(Request $request): JsonResponse
    {
        return $this->showChannel('pushover');
    }

    #[OA\Patch(
        summary: 'Update Pushover notification settings',
        description: 'Update the current team Pushover notification settings.',
        path: '/notifications/pushover',
        operationId: 'update-current-team-pushover-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Pushover notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_pushover(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'pushover');
    }

    #[OA\Get(
        summary: 'Get Ntfy notification settings',
        description: 'Get the current team Ntfy notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/ntfy',
        operationId: 'get-current-team-ntfy-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Ntfy notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function ntfy(Request $request): JsonResponse
    {
        return $this->showChannel('ntfy');
    }

    #[OA\Patch(
        summary: 'Update Ntfy notification settings',
        description: 'Update the current team Ntfy notification settings.',
        path: '/notifications/ntfy',
        operationId: 'update-current-team-ntfy-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Ntfy notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_ntfy(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'ntfy');
    }

    #[OA\Get(
        summary: 'Get Gotify notification settings',
        description: 'Get the current team Gotify notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/gotify',
        operationId: 'get-current-team-gotify-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Gotify notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function gotify(Request $request): JsonResponse
    {
        return $this->showChannel('gotify');
    }

    #[OA\Patch(
        summary: 'Update Gotify notification settings',
        description: 'Update the current team Gotify notification settings.',
        path: '/notifications/gotify',
        operationId: 'update-current-team-gotify-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated Gotify notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_gotify(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'gotify');
    }

    #[OA\Get(
        summary: 'Get webhook notification settings',
        description: 'Get the current team webhook notification settings. Encrypted secrets are only returned when the token has `read:sensitive` (or `root`) and the user is a team admin/owner.',
        path: '/notifications/webhook',
        operationId: 'get-current-team-webhook-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Webhook notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
        ]
    )]
    public function webhook(Request $request): JsonResponse
    {
        return $this->showChannel('webhook');
    }

    #[OA\Patch(
        summary: 'Update webhook notification settings',
        description: 'Update the current team webhook notification settings.',
        path: '/notifications/webhook',
        operationId: 'update-current-team-webhook-notifications',
        security: [['bearerAuth' => []]],
        tags: ['Notifications'],
        responses: [
            new OA\Response(response: 200, description: 'Updated webhook notification settings.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 403, description: 'Forbidden.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function update_webhook(Request $request): JsonResponse
    {
        return $this->updateChannel($request, 'webhook');
    }
}
