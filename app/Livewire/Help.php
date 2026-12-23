<?php

namespace App\Livewire;

use App\Actions\Help\SendFeedback;
use App\Support\FormRateLimit;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Help extends Component
{
    #[Validate(['required', 'min:10', 'max:1000'])]
    public string $description;

    #[Validate(['required', 'min:3', 'max:600'])]
    public string $subject;

    public function submit()
    {
        try {
            $this->validate();
            if ($error = FormRateLimit::feedback()) {
                $this->dispatch('error', $error);

                return;
            }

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
