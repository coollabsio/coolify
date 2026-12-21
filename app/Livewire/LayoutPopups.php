<?php

namespace App\Livewire;

use App\Models\UserChangelogRead;
use App\Traits\ListensToTeamChannel;
use Livewire\Component;

class LayoutPopups extends Component
{
    use ListensToTeamChannel;

    public function getListeners()
    {
        return $this->teamChannelListeners([
            'TestEvent' => 'testEvent',
        ]);
    }

    public function testEvent()
    {
        $this->dispatch('success', 'Realtime events configured!');
    }

    public function render()
    {
        $announcement = UserChangelogRead::currentAnnouncement();

        if ($announcement && auth()->check() && UserChangelogRead::isReadByUser(auth()->id(), $announcement['identifier'])) {
            $announcement = null;
        }

        return view('livewire.layout-popups', compact('announcement'));
    }
}
