<?php

namespace App\Livewire\Profile;

use App\Support\UiStack;
use Illuminate\View\View;
use Livewire\Component;

class Appearance extends Component
{
    /** The interface that this browser uses (UiStack::COOKIE): "livewire" (Classic) or "svelte" (New, alpha). */
    public string $interface = UiStack::LIVEWIRE;

    public function mount(): void
    {
        $this->interface = UiStack::preferred(request()) ?? UiStack::LIVEWIRE;
    }

    public function render(): View
    {
        return view('livewire.profile.appearance');
    }
}
