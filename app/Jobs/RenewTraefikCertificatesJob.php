<?php

namespace App\Jobs;

use App\Actions\Proxy\GetProxyConfiguration;
use App\Actions\Proxy\GetTraefikCertificates;
use App\Actions\Proxy\SaveProxyConfiguration;
use App\Actions\Proxy\SaveTraefikAcmeFile;
use App\Models\Server;
use App\Services\TraefikAcmeService;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Collection;
use Illuminate\Support\Sleep;

/** Traefik keeps the key when it renews, so the certificates are deleted, and restored when no new one comes. */
class RenewTraefikCertificatesJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public $tries = 1;

    public $timeout = 600;

    /** @param array<int, string> $certificateIds */
    public function __construct(public Server $server, public array $certificateIds) {}

    public function middleware(): array
    {
        return [(new WithoutOverlapping('renew-traefik-certificates-'.$this->server->uuid))->expireAfter($this->timeout + 60)->dontRelease()];
    }

    public function handle(GetTraefikCertificates $getCertificates, TraefikAcmeService $acme): void
    {
        $original = (string) $getCertificates->contents($this->server);
        $renewing = collect($acme->certificates($original))->whereIn('id', $this->certificateIds);

        SaveProxyConfiguration::run($this->server, withP384Certificates($this->server, GetProxyConfiguration::run($this->server)));
        SaveTraefikAcmeFile::run($this->server, $acme->deleteCertificates($original, $renewing->pluck('id')->all()));
        RestartProxyJob::dispatchSync($this->server);

        for ($attempt = 0; $attempt < 60 && $renewing->isNotEmpty(); $attempt++) {
            Sleep::for(5)->seconds();
            $current = $getCertificates->contents($this->server);
            $renewing = $current === null ? $renewing : $this->notRenewed($renewing, $acme->certificates($current));
        }

        if ($renewing->isNotEmpty()) {
            $current = $getCertificates->contents($this->server);
            SaveTraefikAcmeFile::run($this->server, $current === null ? $original : $acme->restoreCertificates($current, $original, $renewing->pluck('id')->all()));
            RestartProxyJob::dispatchSync($this->server);
        }
    }

    private function notRenewed(Collection $renewing, array $current): Collection
    {
        return $renewing->reject(fn (array $old) => collect($current)
            ->contains(fn (array $new) => $new['main_domain'] === $old['main_domain'] && $new['id'] !== $old['id']));
    }
}
