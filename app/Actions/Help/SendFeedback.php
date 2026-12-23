<?php

namespace App\Actions\Help;

use App\Models\User;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Sends the feedback form ("How can we help?") to the Coolify team: by email when the instance has transactional
 * email, otherwise through the Cloud API. Livewire\Help and Web\FeedbackController validate and rate limit first.
 */
class SendFeedback
{
    use AsAction;

    /**
     * @return bool False when the Cloud API did not accept the message.
     */
    public function handle(User $user, string $subject, string $description): bool
    {
        $settings = instanceSettings();
        $mail = new MailMessage;
        $mail->view(
            'emails.help',
            [
                'description' => $description,
            ]
        );
        $mail->subject("[HELP]: {$subject}");
        $type = set_transanctional_email_settings($settings);

        // Sending feedback through Cloud API
        if (blank($type)) {
            $url = 'https://app.coolify.io/api/feedback';
            try {
                $response = Http::timeout(10)->post($url, [
                    'content' => 'User: `'.$user->email.'` with subject: `'.$subject.'` has the following problem: `'.$description.'`',
                ]);
            } catch (ConnectionException) {
                $response = null;
            }

            return (bool) $response?->successful();
        }

        send_user_an_email($mail, $user->email, 'feedback@coollabs.io');

        return true;
    }
}
