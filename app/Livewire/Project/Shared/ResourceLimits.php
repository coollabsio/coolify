<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\SaveResourceLimits;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class ResourceLimits extends Component
{
    use AuthorizesRequests;

    public $resource;

    // Explicit properties
    public ?string $limitsCpus = null;

    public ?string $limitsCpuset = null;

    public mixed $limitsCpuShares = null;

    public string $limitsMemory;

    public string $limitsMemorySwap;

    public mixed $limitsMemorySwappiness = 0;

    public string $limitsMemoryReservation;

    protected function rules(): array
    {
        return SaveResourceLimits::RULES;
    }

    protected function messages(): array
    {
        return SaveResourceLimits::MESSAGES;
    }

    protected function validationAttributes(): array
    {
        return SaveResourceLimits::ATTRIBUTES;
    }

    public function mount()
    {
        foreach (SaveResourceLimits::fields($this->resource) as $property => $value) {
            $this->{$property} = $value;
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);

            $fields = SaveResourceLimits::withDefaults(
                collect(SaveResourceLimits::RULES)->keys()->mapWithKeys(fn (string $property) => [$property => $this->{$property}])->all()
            );
            foreach ($fields as $property => $value) {
                $this->{$property} = $value;
            }

            $this->validate();

            SaveResourceLimits::run($this->resource, $fields);
            $this->dispatch('success', 'Resource limits updated.');
        } catch (ValidationException $e) {
            foreach ($e->validator->errors()->all() as $message) {
                $this->dispatch('error', $message);
            }

            return;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
