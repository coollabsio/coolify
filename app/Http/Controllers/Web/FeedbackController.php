<?php

namespace App\Http\Controllers\Web;

use App\Actions\Help\SendFeedback;
use App\Http\Controllers\Controller;
use App\Livewire\Help;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The feedback form ("How can we help?") of the account menu of the Svelte page shell
 * (components/shell/Feedback/FeedbackForm.svelte). Livewire: App\Livewire\Help::submit().
 */
class FeedbackController extends Controller
{
    private const MAX_ATTEMPTS = 3;

    private const DECAY_SECONDS = 30;

    /**
     * Same order as Livewire: validate, rate limit (the same bucket as the Livewire form), send. The response
     * carries the toast that Livewire dispatches.
     */
    public function store(Request $request): JsonResponse
    {
        $validator = Validator::make($request->only(['subject', 'description']), [
            'description' => ['required', 'string', 'min:10', 'max:1000'],
            'subject' => ['required', 'string', 'min:3', 'max:600'],
        ]);
        if ($validator->fails()) {
            return $this->toast('error', 'Error', (new ValidationException($validator))->getMessage(), 422);
        }

        // WithRateLimiting::rateLimit(3, 30) of Livewire\Help::submit().
        $key = 'livewire-rate-limiter:'.sha1(Help::class.'|submit|'.$request->ip());
        if (RateLimiter::tooManyAttempts($key, self::MAX_ATTEMPTS)) {
            return $this->toast('error', 'Error', 'Too many requests. Please try again in '.RateLimiter::availableIn($key).' seconds.', 429);
        }
        RateLimiter::hit($key, self::DECAY_SECONDS);

        $validated = $validator->validated();
        try {
            if (! SendFeedback::run($request->user(), $validated['subject'], $validated['description'])) {
                return $this->toast('error', 'Feedback could not be sent.', 'Please try again later or contact us on Discord.', 502);
            }
        } catch (\Throwable $e) {
            return $this->toast('error', 'Error', $e->getMessage(), 500);
        }

        return $this->toast('success', 'Feedback sent.', 'We will get in touch with you as soon as possible.');
    }

    private function toast(string $type, string $title, string $description, int $status = 200): JsonResponse
    {
        return response()->json(['toast' => ['type' => $type, 'title' => e($title), 'description' => e($description)]], $status);
    }
}
