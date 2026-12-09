<?php

namespace App\Notifications\Channels;

use Illuminate\Notifications\Notification;

interface SendsEmail
{
    /**
     * The email addresses that get the notification.
     *
     * @return list<string>
     */
    public function getRecipients(?Notification $notification = null): array;
}
