<?php

namespace App\Livewire\Source;

use Illuminate\Contracts\View\View;
use Livewire\Component;

/**
 * The Sources page (/sources). The sources are loaded in render() so that the models stay out of the snapshot.
 */
class Index extends Component
{
    public function render(): View
    {
        return view('source.all', [
            'sources' => currentTeam()->sources(),
        ]);
    }
}
