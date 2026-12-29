<?php

namespace App\Actions\Development;

use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Process;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

class ConfigureDevelopmentQemuHost
{
    use AsAction;

    public function handle(): void
    {
        $this->ensureDevelopmentEnvironment();
        $this->ensureValidInstance();
        $this->installDependencies();
        $this->runOrFail('systemctl enable --now libvirtd');
        $this->configureLibvirtNetwork();
        $this->configureIpForwarding();
        $this->configureStorage();
        $this->configureDockerForwarding();
        $this->configureCoolifyPortForwarding();
    }

    private function installDependencies(): void
    {
        $binaries = ['curl', 'docker', 'iptables', 'qemu-img', 'virsh', 'virt-install', 'xorriso'];
        $check = collect($binaries)->map(fn (string $binary) => 'command -v '.escapeshellarg($binary))->implode(' && ');

        if (Process::run($check)->successful()) {
            return;
        }

        if (! File::exists('/usr/bin/apt-get')) {
            throw new RuntimeException('Missing QEMU dependencies. Automatic installation currently supports apt-based development hosts.');
        }

        $this->runOrFail('apt-get update');
        $this->runOrFail('DEBIAN_FRONTEND=noninteractive apt-get install -y curl iptables libvirt-clients libvirt-daemon-system qemu-utils qemu-system-x86 virtinst xorriso');
    }

    private function configureLibvirtNetwork(): void
    {
        $network = config('development-qemu.libvirt_network');
        $networkInfo = Process::run('virsh net-info '.escapeshellarg($network));

        if ($networkInfo->failed()) {
            $networkXml = config('development-qemu.storage_path')."/libvirt-network-{$network}.xml";
            File::ensureDirectoryExists(dirname($networkXml), 0777, true);
            File::put($networkXml, $this->libvirtNetworkXml($network));
            $this->runOrFail('virsh net-define '.escapeshellarg($networkXml));
            $networkInfo = Process::result(output: 'Active: no');
        }

        if (! preg_match('/^Active:\s+yes$/m', $networkInfo->output())) {
            $this->runOrFail('virsh net-start '.escapeshellarg($network));
        }

        $this->runOrFail('virsh net-autostart '.escapeshellarg($network));
    }

    private function configureIpForwarding(): void
    {
        $this->runOrFail("printf 'net.ipv4.ip_forward=1\\n' > /etc/sysctl.d/99-coolify-development-qemu.conf");
        $this->runOrFail('sysctl -w net.ipv4.ip_forward=1');
    }

    private function configureStorage(): void
    {
        $directory = config('development-qemu.storage_path');
        File::ensureDirectoryExists($directory, 0777, true);
        File::chmod($directory, 0777);
    }

    private function configureDockerForwarding(): void
    {
        $dockerNetwork = escapeshellarg(config('development-qemu.docker_network'));
        $subnetResult = Process::run("docker network inspect {$dockerNetwork} --format ".escapeshellarg('{{(index .IPAM.Config 0).Subnet}}'));
        $subnet = trim($subnetResult->output());

        if ($subnetResult->failed() || $subnet === '') {
            throw new RuntimeException('Unable to determine the Coolify Docker network subnet.');
        }

        $rule = sprintf(
            '-s %s -d %s -o %s -j ACCEPT',
            escapeshellarg($subnet),
            escapeshellarg(config('development-qemu.subnet')),
            escapeshellarg(config('development-qemu.bridge')),
        );

        Process::run("iptables -D LIBVIRT_FWI {$rule}");
        $this->runOrFail("iptables -I LIBVIRT_FWI 1 {$rule}");

        // Docker drops traffic to container IPs from outside their bridge. Backups on the VM upload to MinIO.
        $minioRule = sprintf(
            '-s %s -d %s -p tcp --dport 9000 -j ACCEPT',
            escapeshellarg(config('development-qemu.subnet')),
            escapeshellarg($subnet),
        );

        Process::run("iptables -t raw -D PREROUTING {$minioRule}");
        $this->runOrFail("iptables -t raw -I PREROUTING 1 {$minioRule}");
    }

    private function configureCoolifyPortForwarding(): void
    {
        $port = (int) config('development-qemu.coolify_host_port');
        if ($port < 1 || $port > 65535) {
            throw new RuntimeException('The development QEMU Coolify port is invalid.');
        }

        $bridge = config('development-qemu.bridge');
        $sysctlFile = $bridge === 'virbr0'
            ? '/etc/sysctl.d/99-coolify-development-qemu-loopback.conf'
            : "/etc/sysctl.d/99-coolify-development-qemu-loopback-{$bridge}.conf";

        $this->runOrFail("printf 'net.ipv4.conf.{$bridge}.route_localnet=1\\n' > {$sysctlFile}");
        $this->runOrFail("sysctl -w net.ipv4.conf.{$bridge}.route_localnet=1");

        $rule = "-i {$bridge} -p tcp --dport {$port} -j DNAT --to-destination 127.0.0.1:{$port}";
        Process::run("iptables -t nat -D PREROUTING {$rule}");
        $this->runOrFail("iptables -t nat -I PREROUTING 1 {$rule}");
    }

    private function libvirtNetworkXml(string $network): string
    {
        $bridge = config('development-qemu.bridge');
        $gateway = config('development-qemu.gateway');
        $prefix = (int) config('development-qemu.prefix');
        $networkAddress = ip2long(explode('/', config('development-qemu.subnet'))[0]);
        $netmask = long2ip((0xFFFFFFFF << (32 - $prefix)) & 0xFFFFFFFF);
        $rangeStart = long2ip($networkAddress + 2);
        $rangeEnd = long2ip($networkAddress + (2 ** (32 - $prefix)) - 2);

        return <<<XML
<network>
  <name>{$network}</name>
  <forward mode="nat"/>
  <bridge name="{$bridge}" stp="on" delay="0"/>
  <ip address="{$gateway}" netmask="{$netmask}">
    <dhcp>
      <range start="{$rangeStart}" end="{$rangeEnd}"/>
    </dhcp>
  </ip>
</network>
XML;
    }

    private function runOrFail(string $command): void
    {
        $result = Process::forever()->run($command);

        if ($result->failed()) {
            throw new RuntimeException(trim($result->errorOutput()) ?: "Command failed: {$command}");
        }
    }

    private function ensureDevelopmentEnvironment(): void
    {
        if (! in_array(config('app.env'), ['local', 'development', 'dev'], true)) {
            throw new RuntimeException('QEMU host configuration may only run in development environments.');
        }
    }

    /**
     * Instance names become part of libvirt domain names ("coolify-dev-{instance}--{profile}"),
     * so they must not contain repeated, leading, or trailing dashes that would blur that separator.
     */
    private function ensureValidInstance(): void
    {
        $instance = config('development-qemu.instance');

        if ($instance === null) {
            return;
        }

        if (! preg_match('/^[a-z0-9_]+(?:-[a-z0-9_]+)*$/', $instance)) {
            throw new RuntimeException("Invalid DEVELOPMENT_QEMU_INSTANCE: {$instance}. Use [a-z0-9_-] without leading, trailing, or repeated dashes.");
        }

        $slot = config('development-qemu.slot');

        if (! is_int($slot) || $slot < 1 || $slot > 254) {
            throw new RuntimeException('DEVELOPMENT_QEMU_SLOT must be an integer between 1 and 254 when DEVELOPMENT_QEMU_INSTANCE is set.');
        }
    }
}
