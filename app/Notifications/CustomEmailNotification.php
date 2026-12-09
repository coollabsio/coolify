<?php

namespace App\Notifications;

use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Notifications\Notification;

class CustomEmailNotification extends Notification implements ShouldQueue
{
    use Queueable;

    public $backoff = [10, 20, 30, 40, 50];

    public $tries = 5;

    public $maxExceptions = 5;

    /**
     * The record the email is about. Team::getRecipients() sends the email only to the members who may see it:
     * the members whose policy allows mailAbility() on a resource, and the members with access to the whole
     * team for the team itself or a server (like the team-level pages). Null sends it to every member.
     */
    public function mailResource(object $notifiable): ?Model
    {
        return null;
    }

    /**
     * The policy ability a member needs on mailResource(): `viewSensitive` or `update` when the email
     * contains output that the UI shows only to those members.
     */
    public function mailAbility(): string
    {
        return 'view';
    }

    /**
     * The email for the members who may `view` mailResource() but lack mailAbility(): the same email without
     * the output. Null sends them nothing.
     */
    public function toMailWithoutOutput(object $notifiable): ?MailMessage
    {
        return null;
    }
}
