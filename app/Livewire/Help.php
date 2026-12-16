<?php

namespace App\Livewire;

use App\Actions\Help\SendFeedback;
use DanHarrin\LivewireRateLimiting\WithRateLimiting;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Help extends Component
{
    use WithRateLimiting;

    #[Validate(['required', 'min:10', 'max:1000'])]
    public string $description;

    #[Validate(['required', 'min:3', 'max:600'])]
    public string $subject;

    public function submit()
    {
        try {
            $this->validate();
            $this->rateLimit(3, 30);

            if (! SendFeedback::run(auth()->user(), $this->subject, $this->description)) {
                $this->dispatch('error', 'Feedback could not be sent.', 'Please try again later or contact us on Discord.');

                return;
            }
            $this->dispatch('success', 'Feedback sent.', 'We will get in touch with you as soon as possible.');
            $this->reset('description', 'subject');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.help')->layout('layouts.app');
    }
}
