<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\SaveApplicationCertificateResolver;
use App\Actions\Application\SaveApplicationIngressOptions;
use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\Application;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Arr;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

/**
 * Settings of the proxy that apply to all domains of an application: basic auth, the IP allowlist,
 * compression, path prefixes, and the Traefik certificate resolver. They change the generated proxy labels.
 */
class IngressOptions extends Component
{
    use AuthorizesRequests;

    public Application $application;

    public bool $isHttpBasicAuthEnabled = false;

    public ?string $httpBasicAuthUsername = null;

    public ?string $httpBasicAuthPassword = null;

    public string $httpBasicAuthHashAlgorithm = HttpBasicAuthHashAlgorithm::BCRYPT->value;

    public int $httpBasicAuthBcryptCost = 10;

    public int $httpBasicAuthArgon2idMemoryCost = 65536;

    public int $httpBasicAuthArgon2idTimeCost = 4;

    public ?string $ipAllowlist = null;

    public bool $isGzipEnabled = true;

    public bool $isStripprefixEnabled = true;

    /** One of "server" (use the server setting), "none" (no resolver), or "custom". */
    public string $certificateResolverMode = 'server';

    public ?string $certificateResolverName = null;

    public function mount(): void
    {
        $this->syncFromModel();
    }

    /**
     * @param  list<string>|null  $fields  Null for all fields.
     */
    private function syncFromModel(?array $fields = null): void
    {
        $values = SaveApplicationIngressOptions::fields($this->application, auth()->user());
        $this->fill($fields === null ? $values : Arr::only($values, $fields));
    }

    /**
     * Saves the method, the credentials, and the password hashing of HTTP basic auth.
     */
    public function saveBasicAuth()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validateFields(SaveApplicationIngressOptions::BASIC_AUTH_FIELDS);
            app(SaveApplicationIngressOptions::class)->saveBasicAuth($this->application, $this->only(SaveApplicationIngressOptions::BASIC_AUTH_FIELDS));
            $this->syncFromModel();

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Saves the IP allowlist. The model stores the entries normalized and separated by commas.
     */
    public function saveIpAllowlist()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validateFields(['ipAllowlist']);
            app(SaveApplicationIngressOptions::class)->saveIpAllowlist($this->application, $this->ipAllowlist);
            $this->syncFromModel(['ipAllowlist']);

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Saves compression and path prefix stripping.
     */
    public function saveProxyOptions()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validateFields(['isGzipEnabled', 'isStripprefixEnabled']);
            app(SaveApplicationIngressOptions::class)->saveProxyOptions($this->application, $this->isGzipEnabled, $this->isStripprefixEnabled);

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * @param  list<string>  $fields
     */
    private function validateFields(array $fields): void
    {
        $this->validate(SaveApplicationIngressOptions::rules($this->application, $fields), SaveApplicationIngressOptions::messages());
    }

    /**
     * Listbox change: "custom" waits for a resolver name before it saves.
     */
    public function saveCertificateResolverMode()
    {
        if ($this->certificateResolverMode === 'custom' && blank($this->certificateResolverName)) {
            $this->resetErrorBag('certificateResolverName');

            return;
        }

        return $this->saveCertificateResolver();
    }

    public function saveCertificateResolver()
    {
        try {
            $this->authorize('update', $this->application);

            $this->validate(
                SaveApplicationCertificateResolver::rules(),
                SaveApplicationCertificateResolver::messages(),
                SaveApplicationCertificateResolver::attributes(),
            );

            SaveApplicationCertificateResolver::run($this->application, $this->certificateResolverMode, $this->certificateResolverName);
            $this->syncFromModel(['certificateResolverMode', 'certificateResolverName']);

            $this->dispatch('success', 'Certificate resolver saved.');
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        return view('livewire.project.application.ingress-options', SaveApplicationIngressOptions::viewData($this->application));
    }
}
