<?php

namespace App\Http\Controllers\Web\Notifications;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Inertia\Inertia;

/**
 * The parts that the Svelte notification pages share: the frame of components/notification/settings-layout.blade.php
 * and the event groups of components/notification/event-grid.blade.php.
 */
final class NotificationPage
{
    /**
     * The event properties of the Livewire pages (TogglesNotificationEvents::NOTIFICATION_EVENT_KEYS), grouped and
     * labeled like event-grid.blade.php.
     */
    public const EVENT_GROUPS = [
        'Deployments' => [
            'deploymentSuccess' => 'Deployment success',
            'deploymentFailure' => 'Deployment failure',
        ],
        'Resources' => [
            'statusChange' => 'Resource status changes',
            'restartLimitReached' => 'Restart limit reached',
            'imageVulnerabilities' => 'Image vulnerabilities',
        ],
        'Backups' => [
            'backupSuccess' => 'Backup success',
            'backupFailure' => 'Backup failure',
        ],
        'Scheduled tasks' => [
            'scheduledTaskSuccess' => 'Scheduled task success',
            'scheduledTaskFailure' => 'Scheduled task failure',
        ],
        'Servers' => [
            'dockerCleanupSuccess' => 'Docker cleanup success',
            'dockerCleanupFailure' => 'Docker cleanup failure',
            'serverDiskUsage' => 'Disk usage warning',
            'serverReachable' => 'Server reachable',
            'serverUnreachable' => 'Server unreachable',
            'serverPatch' => 'Server patching',
            'serverAutoUpdate' => 'Automatic security updates',
            'traefikOutdated' => 'Traefik proxy outdated',
        ],
    ];

    /**
     * The items of the "This page" scope of the command palette (data-settings-search-items of settings-layout.blade.php).
     *
     * @return list<array<string, mixed>>
     */
    public static function searchItems(): array
    {
        return settingsSearchItems(['Notifications' => [
            ['label' => 'Email', 'route' => 'notifications.email'],
            ['label' => 'Discord', 'route' => 'notifications.discord'],
            ['label' => 'Telegram', 'route' => 'notifications.telegram'],
            ['label' => 'Slack', 'route' => 'notifications.slack'],
            ['label' => 'Pushover', 'route' => 'notifications.pushover'],
            ['label' => 'Ntfy', 'route' => 'notifications.ntfy'],
            ['label' => 'Gotify', 'route' => 'notifications.gotify'],
            ['label' => 'Webhook', 'route' => 'notifications.webhook'],
        ]], []);
    }

    /**
     * The Livewire property of an event, for example deploymentSuccessDiscordNotifications.
     */
    public static function eventProperty(string $event, string $channel): string
    {
        return $event.Str::studly($channel).'Notifications';
    }

    /**
     * The property of every event of a channel.
     *
     * @return list<string>
     */
    public static function eventProperties(string $channel): array
    {
        $properties = [];
        foreach (self::EVENT_GROUPS as $events) {
            foreach (array_keys($events) as $event) {
                $properties[] = self::eventProperty($event, $channel);
            }
        }

        return $properties;
    }

    /**
     * The saved value of each event of a channel, by property (the grid reads the settings model, not the form).
     *
     * @return array<string, bool>
     */
    public static function savedEvents(Model $settings, string $channel): array
    {
        $values = [];
        foreach (self::eventProperties($channel) as $property) {
            $values[$property] = (bool) $settings->getAttribute(Str::snake($property));
        }

        return $values;
    }

    /**
     * The groups of event-grid.blade.php with the saved state of each event.
     *
     * @return list<array{id: string, label: string, events: list<array{key: string, property: string, label: string, enabled: bool}>}>
     */
    public static function eventGroups(Model $settings, string $channel): array
    {
        $groups = [];
        foreach (self::EVENT_GROUPS as $group => $events) {
            $items = [];
            foreach ($events as $event => $label) {
                $property = self::eventProperty($event, $channel);
                $items[] = [
                    'key' => $event,
                    'property' => $property,
                    'label' => $label,
                    'enabled' => (bool) $settings->getAttribute(Str::snake($property)),
                ];
            }
            $groups[] = ['id' => Str::slug($channel.'-'.$group.'-events'), 'label' => $group, 'events' => $items];
        }

        return $groups;
    }

    /**
     * The toast of a Livewire dispatch($event, ...$messages) (the Livewire.on listeners of layouts/base.blade.php):
     * one message is the description under the type title; two are the title and the description. The description
     * is HTML, so a caller escapes dynamic text.
     *
     * @param  'success'|'error'  $event
     * @param  list<string>  $messages
     */
    public static function flashToast(string $event, array $messages): void
    {
        [$title, $description] = count($messages) === 2 ? $messages : [ucfirst($event), $messages[0] ?? ''];
        Inertia::flash('toast', ['type' => $event, 'title' => $title, 'description' => $description]);
    }

    /**
     * Answer a mutation with the page itself at the URL of the page that sent it, with its query (for example ?ui=svelte).
     */
    public static function resolveUrl(Request $request, string $routeName): void
    {
        Inertia::resolveUrlUsing(function () use ($request, $routeName): string {
            $referer = (string) $request->headers->get('referer');
            $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

            return route($routeName, absolute: false).($query ? '?'.$query : '');
        });
    }
}
