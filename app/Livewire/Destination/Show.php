<?php

namespace App\Livewire\Destination;

use App\Actions\Destination\DeleteDestination;
use App\Actions\Destination\UpdateDestination;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public $destination;

    #[Validate(UpdateDestination::NAME_RULES)]
    public string $name;

    #[Locked]
    public string $network;

    #[Locked]
    public string $serverIp;

    public function mount(string $destination_uuid)
    {
        try {
            $destination = find_destination_for_current_team($destination_uuid);
            if (! $destination) {
                return redirect()->route('destination.index');
            }
            $this->authorize('view', $destination);

            $this->destination = $destination;
            $this->syncData();
        } catch (AuthorizationException) {
            abort(403);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            UpdateDestination::run($this->destination, $this->name);
            $this->dispatch('name-changed', uuid: $this->destination->uuid, name: $this->destination->name);
        } else {
            $this->name = $this->destination->name;
            $this->network = $this->destination->network;
            $this->serverIp = $this->destination->server->ip;
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->destination);

            $this->syncData(true);
            $this->dispatch('success', 'Destination saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->destination);

            $error = DeleteDestination::run($this->destination);
            if ($error !== null) {
                return $this->dispatch('error', $error);
            }

            return redirectRoute($this, 'destination.index');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.destination.show');
    }
}
